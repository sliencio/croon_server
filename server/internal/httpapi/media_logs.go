package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"croon/server/internal/catalog"
)

type mediaResponse struct {
	http.ResponseWriter
	status     int
	bytes      int64
	code       string
	sourceID   int64
	sourceKind string
}

func (w *mediaResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func recordMediaSource(w http.ResponseWriter, source catalog.Source) {
	if response, ok := baseResponseWriter(w).(*mediaResponse); ok {
		response.sourceID = source.ID
		response.sourceKind = source.Kind
		if source.Media == "strm" {
			response.sourceKind = "strm"
		}
	}
}

func (w *mediaResponse) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *mediaResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *mediaResponse) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := io.Copy(w.ResponseWriter, r)
	w.bytes += n
	return n, err
}

func (s *Server) observeMedia(operation string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		response := &mediaResponse{ResponseWriter: baseResponseWriter(w)}
		if localized, ok := w.(*localizedResponse); ok {
			w = &localizedResponse{ResponseWriter: response, language: localized.language}
		} else {
			w = response
		}
		start := time.Now()
		next(w, r)
		elapsed := time.Since(start)
		status := response.status
		if status == 0 {
			status = http.StatusOK
		}
		trackID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		rangeHeader := r.Header.Get("Range")
		level := slog.LevelInfo
		switch {
		case status >= 400:
			level = slog.LevelWarn
		case operation == "direct" && rangeHeader != "" && !strings.HasPrefix(rangeHeader, "bytes=0-") && elapsed < 2*time.Second:
			level = slog.LevelDebug
		}
		attrs := []any{
			"operation", operation, "track_id", trackID, "status", status,
			"range", rangeHeader != "", "bytes", response.bytes, "elapsed_ms", elapsed.Milliseconds(),
		}
		if response.code != "" {
			attrs = append(attrs, "error_code", response.code)
		}
		if response.sourceID != 0 {
			attrs = append(attrs, "source_id", response.sourceID, "source_kind", response.sourceKind)
		}
		if r.Context().Err() != nil {
			attrs = append(attrs, "client_canceled", true)
		}
		s.logger.Log(r.Context(), level, "media request", attrs...)
	}
}
