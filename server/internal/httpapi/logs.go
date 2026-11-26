package httpapi

import (
	"log/slog"
	"net/http"
	"strings"
)

func parseLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// listLogs 返回最近的运行日志，供管理页查看。
func (s *Server) listLogs(w http.ResponseWriter, r *http.Request) {
	if s.logs == nil {
		writeError(w, http.StatusNotImplemented, "logs_unavailable", "log buffer is not enabled")
		return
	}

	limit := clamp(queryInt(r, "limit", 200), 1, 1000)
	level := parseLogLevel(r.URL.Query().Get("level"))

	writeJSON(w, http.StatusOK, map[string]any{
		"entries": s.logs.Snapshot(level, limit),
	})
}
