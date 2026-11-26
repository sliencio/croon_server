package httpapi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/dav"
	"croon/server/internal/events"
)

// remotePrefix 与 scanner 里的约定一致：dav: 开头的 file_path 表示远程文件。
const remotePrefix = "dav:"

var audioMIME = map[string]string{
	".mp3":  "audio/mpeg",
	".m4a":  "audio/mp4",
	".m4b":  "audio/mp4",
	".mp4":  "audio/mp4",
	".wav":  "audio/wav",
	".flac": "audio/flac",
	".ogg":  "audio/ogg",
	".opus": "audio/ogg",
	".aac":  "audio/aac",
	".wma":  "audio/x-ms-wma",
	".ape":  "audio/x-ape",
	".aiff": "audio/aiff",
}

// streamTrack 直接吐文件，由 http.ServeContent 处理 Range / If-Range / 206。
// 不做服务端转码——M1 先保证能听，转码放 M4。
func (s *Server) streamTrack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	track, source, err := s.catalog.GetTrackWithSource(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "track does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load track")
		return
	}

	if strings.HasPrefix(track.FilePath, remotePrefix) {
		s.streamRemote(w, r, track, source)
		return
	}

	f, err := os.Open(track.FilePath)
	if err != nil {
		// 文件被移走 / 权限变更：报 404 而不是 500，客户端才不会盲目重试。
		writeError(w, http.StatusNotFound, "file_missing", "audio file is not readable")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeError(w, http.StatusNotFound, "file_missing", "audio file is not readable")
		return
	}

	if mime, ok := audioMIME[strings.ToLower(filepath.Ext(track.FilePath))]; ok {
		w.Header().Set("Content-Type", mime)
	}
	w.Header().Set("Accept-Ranges", "bytes")

	http.ServeContent(w, r, filepath.Base(track.FilePath), info.ModTime(), f)
}

// streamRemote 把客户端的 Range 原样转发给远端，再把响应流式回吐。
// 这样既支持拖动进度，也不会把整个文件缓存在服务端。
func (s *Server) streamRemote(w http.ResponseWriter, r *http.Request, track catalog.Track, source catalog.Source) {
	if len(s.vaultKey) == 0 {
		writeError(w, http.StatusInternalServerError, "vault_unavailable", "server cannot decrypt remote credentials")
		return
	}

	cfg, password, err := dav.LoadConfig(source.Config, s.vaultKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "remote_config", "invalid remote source configuration")
		return
	}
	client, err := dav.New(cfg, password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "remote_config", "could not build webdav client")
		return
	}

	rel := strings.TrimPrefix(track.FilePath, remotePrefix)
	resp, err := client.Get(r.Context(), rel, r.Header.Get("Range"))
	if err != nil {
		writeError(w, http.StatusBadGateway, "remote_error", "could not reach the remote source")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		// 远端把状态码原样转出去，客户端才知道是 404 还是 401。
		w.WriteHeader(resp.StatusCode)
		return
	}

	for _, header := range []string{
		"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag",
	} {
		if v := resp.Header.Get(header); v != "" {
			w.Header().Set(header, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		if mime, ok := audioMIME[strings.ToLower(filepath.Ext(rel))]; ok {
			w.Header().Set("Content-Type", mime)
		}
	}
	if w.Header().Get("Accept-Ranges") == "" {
		w.Header().Set("Accept-Ranges", "bytes")
	}

	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

type positionView struct {
	TrackID   *int64 `json:"track_id"`
	OffsetMS  int64  `json:"offset_ms"`
	Revision  int64  `json:"revision"`
	Finished  bool   `json:"finished"`
	TouchedAt string `json:"touched_at,omitempty"`
}

func viewPosition(p catalog.Position) positionView {
	return positionView{
		TrackID: p.TrackID, OffsetMS: p.OffsetMS,
		Revision: p.Revision, Finished: p.Finished, TouchedAt: p.TouchedAt,
	}
}

func (s *Server) getPosition(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	p, _ := auth.FromContext(r.Context())
	pos, found, err := s.catalog.GetPosition(r.Context(), p.MemberID, workID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load position")
		return
	}
	if !found {
		// 没听过也返回 200 + 零值，省掉客户端一条分支。
		writeJSON(w, http.StatusOK, positionView{})
		return
	}
	writeJSON(w, http.StatusOK, viewPosition(pos))
}

func (s *Server) putPosition(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		TrackID  *int64 `json:"track_id"`
		OffsetMS int64  `json:"offset_ms"`
		Revision int64  `json:"revision"`
		Finished bool   `json:"finished"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.OffsetMS < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "offset_ms must not be negative")
		return
	}
	if _, err := s.catalog.GetWork(r.Context(), workID); errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}

	p, _ := auth.FromContext(r.Context())
	pos, err := s.catalog.SavePosition(
		r.Context(), p.MemberID, workID,
		body.TrackID, body.OffsetMS, body.Revision, body.Finished,
	)

	if errors.Is(err, catalog.ErrStale) {
		current, _, readErr := s.catalog.GetPosition(r.Context(), p.MemberID, workID)
		if readErr != nil {
			writeError(w, http.StatusConflict, "stale_revision", "position was updated by another device")
			return
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{
				"code":    "stale_revision",
				"message": "another device has a newer position; refresh and retry",
			},
			"current": viewPosition(current),
		})
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not save position")
		return
	}

	// 推给该成员的其他设备（同一账号多端同时在线时用得上）。
	s.events.Publish(p.MemberID, events.Event{
		Type: "position",
		Data: map[string]any{"work_id": workID, "position": viewPosition(pos)},
	})

	writeJSON(w, http.StatusOK, viewPosition(pos))
}
