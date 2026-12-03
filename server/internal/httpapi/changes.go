package httpapi

import (
	"net/http"
	"strconv"

	"croon/server/internal/auth"
)

// listChanges 供客户端增量同步：since 之后的新增、修改和删除。
// reset=true 说明记录已经被清理，客户端应当清空本地缓存全量重来。
func (s *Server) listChanges(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())

	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if since < 0 {
		since = 0
	}
	limit := clamp(queryInt(r, "limit", 500), 1, 1000)

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	var filter []int64
	if restricted {
		filter = ids
	}

	changes, next, reset, err := s.catalog.ChangesSince(r.Context(), since, filter, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load changes")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"changes":  changes,
		"next_seq": next,
		"reset":    reset,
	})
}
