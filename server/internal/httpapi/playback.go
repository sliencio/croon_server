package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/events"
)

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

	track, err := s.catalog.GetTrack(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "track does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load track")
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
