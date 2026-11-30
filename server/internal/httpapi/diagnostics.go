package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"croon/server/internal/hls"
	"croon/server/internal/toolbin"
)

type diagnosticResult struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

func checked(detail string, err error) diagnosticResult {
	if err != nil {
		return diagnosticResult{Detail: err.Error()}
	}
	return diagnosticResult{OK: true, Detail: detail}
}

func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	db := checked("", s.db.PingContext(ctx))
	data := checked("", checkDataDirectory(s.dataDir))
	ffmpeg := checked(s.hls.FFmpegVersion(ctx))
	if !ffmpeg.OK && s.hls != nil {
		// 把「找过哪些地方」告诉排查的人，别只回一句 unavailable。
		if hint := s.hls.FFmpegHint(); hint != "" {
			ffmpeg.Detail = hint
		}
	}
	ffprobe := diagnosticResult{Detail: "ffprobe not found"}
	if path, ok := toolbin.Resolve("CROON_FFPROBE", "ffprobe"); ok {
		ffprobe = checked(toolbin.Version(ctx, path))
	}
	writeJSON(w, http.StatusOK, map[string]diagnosticResult{
		"database": db, "data_dir": data, "ffmpeg": ffmpeg, "ffprobe": ffprobe,
	})
}

func checkDataDirectory(dir string) error {
	if dir == "" {
		return errors.New("data directory is not configured")
	}
	f, err := os.CreateTemp(dir, "croon-write-test-")
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString("croon")
	return errors.Join(writeErr, f.Close(), os.Remove(f.Name()))
}

func (s *Server) testTranscode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.transcodeTest.TryLock() {
		writeError(w, http.StatusConflict, "test_in_progress", "transcode test is already running")
		return
	}
	defer s.transcodeTest.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	start := time.Now()
	sample, err := s.hls.TestTranscode(ctx)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		s.logger.WarnContext(ctx, "transcode test failed", "elapsed_ms", elapsed, "err", err)
		switch {
		case errors.Is(err, hls.ErrFFmpegUnavailable):
			writeError(w, http.StatusNotImplemented, "transcode_unavailable", ffmpegUnavailable)
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			writeError(w, http.StatusGatewayTimeout, "transcode_timeout", "transcode test timed out")
		default:
			writeError(w, http.StatusUnprocessableEntity, "transcode_failed", err.Error())
		}
		return
	}
	s.logger.InfoContext(ctx, "transcode test passed", "elapsed_ms", elapsed, "bytes", len(sample))
	writeJSON(w, http.StatusOK, map[string]any{
		"elapsed_ms": elapsed, "bytes": len(sample), "sample": sample,
	})
}
