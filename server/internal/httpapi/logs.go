package httpapi

import (
	"croon/server/internal/logbuf"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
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

	entries := filterLogCategory(s.logs.Snapshot(level, 0), r.URL.Query().Get("category"))
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// downloadLogs 把当前缓冲里的日志直接下成一个文本文件，
// 出问题的时候比让用户从页面上手抄方便。
func (s *Server) downloadLogs(w http.ResponseWriter, r *http.Request) {
	if s.logs == nil {
		writeError(w, http.StatusNotImplemented, "logs_unavailable", "log buffer is not enabled")
		return
	}

	limit := clamp(queryInt(r, "limit", 1000), 1, 5000)
	level := parseLogLevel(r.URL.Query().Get("level"))
	entries := filterLogCategory(s.logs.Snapshot(level, 0), r.URL.Query().Get("category"))
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}

	name := "croon-" + time.Now().UTC().Format("20060102-150405") + ".log"
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")

	for _, e := range entries {
		fmt.Fprintf(w, "%s %-5s %s %v\n", e.Time, e.Level, e.Message, e.Attrs)
	}
}

func filterLogCategory(entries []logbuf.Entry, category string) []logbuf.Entry {
	if category != "system" && category != "plugin" {
		return entries
	}
	out := make([]logbuf.Entry, 0, len(entries))
	for _, entry := range entries {
		isPlugin := entry.Attrs["category"] == "plugin"
		if (category == "plugin") == isPlugin {
			out = append(out, entry)
		}
	}
	return out
}
