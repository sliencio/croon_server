package httpapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/logbuf"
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

	limit := clamp(queryInt(r, "limit", 200), 1, 2000)
	level := parseLogLevel(r.URL.Query().Get("level"))
	w.Header().Set("Cache-Control", "no-store")

	entries := filterLogCategory(s.logs.Snapshot(level, 0), r.URL.Query().Get("category"))
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) clearLogs(w http.ResponseWriter, r *http.Request) {
	if s.logs == nil {
		writeError(w, http.StatusNotImplemented, "logs_unavailable", "log buffer is not enabled")
		return
	}
	var match func(logbuf.Entry) bool
	switch category := r.URL.Query().Get("category"); category {
	case "system", "plugin":
		match = func(entry logbuf.Entry) bool { return matchesLogCategory(entry, category) }
	case "":
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "invalid log category")
		return
	}
	s.logs.Clear(match)
	w.WriteHeader(http.StatusNoContent)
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
		attrs := e.Attrs
		failures, isScrapeSummary := attrs["failed_items"].([]catalog.ScrapeFailure)
		if isScrapeSummary {
			attrs = maps.Clone(attrs)
			delete(attrs, "failed_items")
		}
		fmt.Fprintf(w, "%s %-5s %s %v\n", e.Time, e.Level, e.Message, attrs)
		for _, failure := range failures {
			row, _ := json.Marshal(failure)
			fmt.Fprintf(w, "  %s\n", row)
		}
	}
}

func filterLogCategory(entries []logbuf.Entry, category string) []logbuf.Entry {
	if category != "system" && category != "plugin" {
		return entries
	}
	out := make([]logbuf.Entry, 0, len(entries))
	for _, entry := range entries {
		if matchesLogCategory(entry, category) {
			out = append(out, entry)
		}
	}
	return out
}

func matchesLogCategory(entry logbuf.Entry, category string) bool {
	return (category == "plugin") == (entry.Attrs["category"] == "plugin")
}
