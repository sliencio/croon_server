package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/dav"
	"croon/server/internal/events"
	"croon/server/internal/strm"
)

// remotePrefix 与 scanner 里的约定一致：dav: 开头的 file_path 表示远程文件。
const remotePrefix = "dav:"

// strmPrefix 表示 file_path 指向一个 .strm 指针文件，播放时才解析。
const strmPrefix = "strm:"

// streamClient 不设总超时（播放可能很久），只限制等响应头的时间。
var streamClient = &http.Client{
	Transport: &http.Transport{
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   4,
	},
}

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

// trackAudioFormat returns a format hint without exposing a local path or the
// signed URL inside a STRM file. Untyped STRM files are probed by the player.
func trackAudioFormat(filePath string) string {
	name := strings.ToLower(filePath)
	if strings.HasSuffix(name, ".strm") {
		name = strings.TrimSuffix(name, ".strm")
		if suffix := musicFormatSuffix.FindStringSubmatch(name); suffix != nil {
			return suffix[1]
		}
	}
	ext := filepath.Ext(name)
	if _, ok := audioMIME[ext]; ok {
		return strings.TrimPrefix(ext, ".")
	}
	return ""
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

	p, _ := auth.FromContext(r.Context())
	if !s.canAccessSource(r.Context(), p, source.ID) {
		writeError(w, http.StatusNotFound, "not_found", "track does not exist")
		return
	}

	recordMediaSource(w, source)
	switch {
	case strings.HasPrefix(track.FilePath, remotePrefix):
		s.streamRemote(w, r, track, source)
		return
	case strings.HasPrefix(track.FilePath, strmPrefix):
		s.streamSTRM(w, r, track)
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

func (s *Server) strmTarget(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	track, source, err := s.catalog.GetTrackWithSource(ctx, id)
	p, _ := auth.FromContext(ctx)
	path, isSTRM := strings.CutPrefix(track.FilePath, strmPrefix)
	if err != nil || !isSTRM || !s.canAccessSource(ctx, p, source.ID) {
		writeError(w, http.StatusNotFound, "not_found", "stream target is not available")
		return
	}
	target, err := strm.Resolve(path)
	if err != nil || !target.Remote {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"url": target.Path})
}

// streamSTRM 每次播放都重新读 .strm 文件，所以链接过期后改文件即可生效。
func (s *Server) streamSTRM(w http.ResponseWriter, r *http.Request, track catalog.Track) {
	strmPath := strings.TrimPrefix(track.FilePath, strmPrefix)

	target, err := strm.Resolve(strmPath)
	if err != nil {
		writeError(w, http.StatusBadGateway, "strm_invalid", err.Error())
		return
	}

	if target.Remote {
		s.relayURL(w, r, target.Path)
		return
	}

	f, err := os.Open(target.Path)
	if err != nil {
		writeError(w, http.StatusNotFound, "strm_target_missing", "the file referenced by this .strm is not readable")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeError(w, http.StatusNotFound, "strm_target_missing", "the file referenced by this .strm is not readable")
		return
	}

	if mime, ok := audioMIME[strings.ToLower(filepath.Ext(target.Path))]; ok {
		w.Header().Set("Content-Type", mime)
	}
	w.Header().Set("Accept-Ranges", "bytes")

	http.ServeContent(w, r, filepath.Base(target.Path), info.ModTime(), f)
}

// relayURL 把客户端请求（含 Range）转发给外部地址，再把响应流式回吐。
func (s *Server) relayURL(w http.ResponseWriter, r *http.Request, target string) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "strm_invalid", "invalid stream url")
		return
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	req.Header.Set("User-Agent", "croon-server/1")

	resp, err := streamClient.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "remote_error", "could not reach the stream")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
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
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch mediaType {
	case "", "application/octet-stream", "binary/octet-stream", "audio/vorbis", "audio/x-flac":
		if resolved, err := url.Parse(target); err == nil {
			if audioType := audioMIME[strings.ToLower(filepath.Ext(resolved.Path))]; audioType != "" {
				w.Header().Set("Content-Type", audioType)
			}
		}
	}
	if resp.StatusCode == http.StatusPartialContent {
		w.Header().Set("Accept-Ranges", "bytes")
	}

	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}

// transcodableInput 返回可以喂给 ffmpeg 的输入。
// WebDAV 源需要额外凭据，暂时不支持转码；.strm 解析出来的地址可以直接交给 ffmpeg。
func (s *Server) transcodableInput(track catalog.Track) (string, bool) {
	switch {
	case strings.HasPrefix(track.FilePath, remotePrefix):
		return "", false

	case strings.HasPrefix(track.FilePath, strmPrefix):
		target, err := strm.Resolve(strings.TrimPrefix(track.FilePath, strmPrefix))
		if err != nil {
			return "", false
		}
		return target.Path, true

	default:
		return track.FilePath, true
	}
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
	TrackID    *int64 `json:"track_id"`
	OffsetMS   int64  `json:"offset_ms"`
	Revision   int64  `json:"revision"`
	Finished   bool   `json:"finished"`
	TouchedAt  string `json:"touched_at,omitempty"`
	Platform   string `json:"platform,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
	ClientType string `json:"client_type,omitempty"`
}

func viewPosition(p catalog.Position) positionView {
	return positionView{
		TrackID: p.TrackID, OffsetMS: p.OffsetMS,
		Revision: p.Revision, Finished: p.Finished, TouchedAt: p.TouchedAt,
		Platform: p.Device.Platform, DeviceName: p.Device.Name, ClientType: p.Device.ClientType,
	}
}

func (s *Server) getPosition(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	p, _ := auth.FromContext(r.Context())
	if !s.canAccessWork(r.Context(), p, workID) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}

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
		TrackID    *int64 `json:"track_id"`
		OffsetMS   int64  `json:"offset_ms"`
		Revision   int64  `json:"revision"`
		Finished   bool   `json:"finished"`
		Platform   string `json:"platform"`
		DeviceName string `json:"device_name"`
		ClientType string `json:"client_type"`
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
	if !s.canAccessWork(r.Context(), p, workID) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}

	pos, err := s.catalog.SavePositionWithDevice(
		r.Context(), p.MemberID, workID,
		body.TrackID, body.OffsetMS, body.Revision, body.Finished,
		playbackDevice(body.Platform, body.DeviceName, body.ClientType, r.UserAgent()),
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
				"message": localizedMessage(w, "another device has a newer position; refresh and retry"),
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
