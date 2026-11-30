package httpapi

import (
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/hls"
)

// ffmpegUnavailable 在找不到 ffmpeg 时回给客户端，附带修复方向。
// 客户端（VS Code 插件）按 error.code 分流，改这句话不影响它的分支判断。
const ffmpegUnavailable = "ffmpeg is not available on this server; install ffmpeg or set CROON_FFMPEG"

// maxTranscodeStart 限制 ?start= 的取值，避免客户端让它去定位到一个荒谬的位置。
const maxTranscodeStart = 24 * 60 * 60

// transcodeTrack 把音轨整段转码后提供。
// 这是给客户端原生播不了的格式准备的兜底路径。
//
// ?format=aac（默认）给浏览器；?format=mp3 给解码器不全的客户端，
// 例如 VS Code 插件自带的 ffmpeg 就没有 AAC。
//
// ?stream=1 边转边发，不阻塞到整段转完——远程音源（.strm 指向的网盘地址）
// 首次要先把整集下载下来，整段转码会让客户端干等很久。
// ?start=秒 指定流的起点，用于断点续听；只在流式模式下有意义。
func (s *Server) transcodeTrack(w http.ResponseWriter, r *http.Request) {
	if s.hls == nil {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable", "transcoding is disabled on this server")
		return
	}

	query := r.URL.Query()
	format, ok := hls.ParseFormat(query.Get("format"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_format", "format must be aac or mp3")
		return
	}
	start, ok := parseStart(query.Get("start"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_start", "start must be a number of seconds between 0 and 86400")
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

	if query.Get("stream") == "1" {
		s.streamTranscode(w, r, trackID, track, input, format, start)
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
	s.serveTranscodedFile(w, r, track, format, path)
}

// parseStart 解析起点秒数；空值表示从头开始。
func parseStart(raw string) (float64, bool) {
	if raw == "" {
		return 0, true
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) ||
		value < 0 || value > maxTranscodeStart {
		return 0, false
	}
	return value, true
}

// streamTranscode 边转边发。
//
// 响应是分块传输、没有 Content-Length，也不支持 Range——转码没结束前
// 文件长度是未知的，给不出准确的 Content-Range。客户端拿到的是一个
// 不可拖动的流，转到一半断开也不影响后续：从头转的会同时落盘成缓存，
// 下次打开就走完整的可拖动文件。
func (s *Server) streamTranscode(
	w http.ResponseWriter, r *http.Request, trackID int64,
	track catalog.Track, input string, format hls.Format, start float64,
) {
	// 已经有完整缓存就直接走文件，可拖动也比现转更快。
	if start == 0 {
		if path, ok := s.hls.CachedPath(trackID, format); ok {
			s.serveTranscodedFile(w, r, track, format, path)
			return
		}
	}

	out, err := s.hls.OpenStream(r.Context(), trackID, input, format, start)
	if errors.Is(err, hls.ErrFFmpegUnavailable) {
		writeError(w, http.StatusNotImplemented, "transcode_unavailable", ffmpegUnavailable)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "transcode_failed", err.Error())
		return
	}
	defer out.Close()

	// 从头的流顺便落盘，第二次播放就是完整的可拖动文件。
	var cache *hls.CacheWriter
	if start == 0 {
		if writer, err := s.hls.CacheWriter(trackID, format); err == nil {
			cache = writer
		} else {
			s.logger.Warn("transcode cache unavailable", "track_id", trackID, "err", err)
		}
	}

	w.Header().Set("Content-Type", format.ContentType())
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	var dst io.Writer = w
	if cache != nil {
		dst = io.MultiWriter(w, cache)
	}
	if _, err := io.Copy(dst, out); err != nil {
		if cache != nil {
			cache.Abort()
		}
		// 客户端提前断开是常态（切集、拖动），不当成服务端错误。
		return
	}
	if cache != nil {
		if err := cache.Commit(); err != nil {
			s.logger.Warn("transcode cache commit failed", "track_id", trackID, "err", err)
		}
	}
}

// serveTranscodedFile 用一个完整的转码结果回应，支持 Range / 拖动。
func (s *Server) serveTranscodedFile(
	w http.ResponseWriter, r *http.Request, track catalog.Track, format hls.Format, path string,
) {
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
