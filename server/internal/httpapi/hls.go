package httpapi

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/hls"
)

// hlsPlaylist 按需为某个音轨启动转码，然后返回 m3u8。
// 适合浏览器原生放不了的格式（WMA、某些 OGG 等）。
func (s *Server) hlsPlaylist(w http.ResponseWriter, r *http.Request) {
	if s.hls == nil {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable", "transcoding is not enabled on this server")
		return
	}

	trackID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	track, source, err := s.catalog.GetTrackWithSource(r.Context(), trackID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "track does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load track")
		return
	}

	if p, ok := auth.FromContext(r.Context()); ok && !s.canAccessSource(r.Context(), p, source.ID) {
		writeError(w, http.StatusNotFound, "not_found", "track does not exist")
		return
	}
	recordMediaSource(w, source)
	if strings.HasPrefix(track.FilePath, remotePrefix) {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable",
			"transcoding is only supported for local sources and .strm targets")
		return
	}

	input, ok := s.transcodableInput(track)
	if !ok {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable",
			"transcoding is only supported for local sources and .strm targets")
		return
	}

	dir, err := s.hls.Ensure(r.Context(), trackID, input)
	if errors.Is(err, hls.ErrFFmpegUnavailable) {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable", "transcoding is not enabled on this server")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "transcode_failed", err.Error())
		return
	}

	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(dir, "index.m3u8"))
}

func (s *Server) hlsSegment(w http.ResponseWriter, r *http.Request) {
	if s.hls == nil {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable", "transcoding is not enabled on this server")
		return
	}

	trackID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	name := r.PathValue("segment")
	full, ok := s.hls.SegmentPath(trackID, name)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "segment does not exist")
		return
	}

	w.Header().Set("Content-Type", "video/mp2t")
	http.ServeFile(w, r, full)
}
