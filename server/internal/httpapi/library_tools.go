package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/scanner"
)

func (s *Server) continueSeries(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	ids, _, err := s.allowedSourceIDs(r.Context(), p)
	if err == nil {
		var works []catalog.Work
		works, err = s.catalog.ContinueSeries(r.Context(), p.MemberID, ids)
		if err == nil {
			views := make([]workView, 0, len(works))
			for _, work := range works {
				views = append(views, s.viewWork(work))
			}
			writeJSON(w, http.StatusOK, map[string]any{"works": views})
			return
		}
	}
	writeError(w, 500, "internal_error", "could not load series")
}

func (s *Server) setSeriesOrder(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	work, err := s.catalog.GetWork(r.Context(), id)
	if err != nil || work.ContentType != catalog.ContentAudiobook || work.CollectionID == nil {
		writeError(w, 404, "not_found", "series book does not exist")
		return
	}
	var body struct {
		Order *float64 `json:"series_order"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Order != nil && (*body.Order < 0 || *body.Order > 1e6) {
		writeError(w, 400, "bad_request", "series order must be between 0 and 1000000")
		return
	}
	if err := s.catalog.SetSeriesOrder(r.Context(), id, body.Order); err != nil {
		writeError(w, 500, "internal_error", "could not save series order")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) trackChapters(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())
	track, source, err := s.catalog.GetTrackWithSource(r.Context(), id)
	if err != nil || !s.canAccessSource(r.Context(), p, source.ID) {
		writeError(w, 404, "not_found", "track does not exist")
		return
	}
	chapters := []scanner.EmbeddedChapter{}
	rel := relativeFile(source.RootPath, track.FilePath)
	if source.Kind == "local" && source.ContentType == catalog.ContentAudiobook && strings.EqualFold(filepath.Ext(rel), ".m4b") && filepath.IsLocal(rel) {
		if root, err := os.OpenRoot(source.RootPath); err == nil {
			defer root.Close()
			if info, err := root.Lstat(rel); err == nil && info.Mode().IsRegular() {
				if items, err := scanner.EmbeddedChapters(r.Context(), track.FilePath); err == nil {
					chapters = items
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{"chapters": chapters})
}

func relativeFile(root, file string) string {
	if !filepath.IsAbs(file) {
		return ""
	}
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return ""
	}
	return rel
}
