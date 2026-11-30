package httpapi

import (
	"errors"
	"net/http"
	"os"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/hls"
)

// ffmpegUnavailable 在找不到 ffmpeg 时回给客户端，附带修复方向。
// 客户端（VS Code 插件）按 error.code 分流，改这句话不影响它的分支判断。
const ffmpegUnavailable = "ffmpeg is not available on this server; install ffmpeg or set CROON_FFMPEG"

// transcodeTrack 把音轨整段转码后用 Range 提供。
// 这是给客户端原生播不了的格式准备的兜底路径。
//
// ?format=aac（默认）给浏览器；?format=mp3 给解码器不全的客户端，
// 例如 VS Code 插件自带的 ffmpeg 就没有 AAC。
func (s *Server) transcodeTrack(w http.ResponseWriter, r *http.Request) {
	if s.hls == nil {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable", "transcoding is disabled on this server")
		return
	}

	format, ok := hls.ParseFormat(r.URL.Query().Get("format"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_format", "format must be aac or mp3")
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
	input, ok := s.transcodableInput(track)
	if !ok {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable",
			"transcoding is only supported for local sources and .strm targets")
		return
	}

	path, err := s.hls.EnsureFile(r.Context(), trackID, input, format)
	if errors.Is(err, hls.ErrFFmpegUnavailable) {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable", ffmpegUnavailable)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "transcode_failed", err.Error())
		return
	}

	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not open transcoded file")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not stat transcoded file")
		return
	}

	w.Header().Set("Content-Type", format.ContentType())
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "public, max-age=86400")

	http.ServeContent(w, r, track.Title+"."+string(format), info.ModTime(), f)
}
