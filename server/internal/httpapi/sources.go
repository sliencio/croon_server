package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"croon/server/internal/catalog"
)

type sourceView struct {
	ID        int64   `json:"id"`
	Title     string  `json:"title"`
	Kind      string  `json:"kind"`
	RootPath  string  `json:"root_path"`
	Enabled   bool    `json:"enabled"`
	ScannedAt *string `json:"scanned_at"`
}

func viewSource(s catalog.Source) sourceView {
	return sourceView{
		ID: s.ID, Title: s.Title, Kind: s.Kind,
		RootPath: s.RootPath, Enabled: s.Enabled, ScannedAt: s.ScannedAt,
	}
}

func (s *Server) listSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.catalog.ListSources(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list sources")
		return
	}

	views := make([]sourceView, 0, len(sources))
	for _, src := range sources {
		views = append(views, viewSource(src))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": views})
}

func (s *Server) createSource(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title    string `json:"title"`
		Kind     string `json:"kind"`
		RootPath string `json:"root_path"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	body.Title = strings.TrimSpace(body.Title)
	body.RootPath = strings.TrimSpace(body.RootPath)
	if body.Kind == "" {
		body.Kind = "local"
	}
	if body.Title == "" || body.RootPath == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "title and root_path are required")
		return
	}
	if body.Kind != "local" {
		// WebDAV 计划在 M4；现在明确拒绝，别让客户端以为能用。
		writeError(w, http.StatusNotImplemented, "kind_not_supported", "only local sources are supported for now")
		return
	}

	abs, err := filepath.Abs(body.RootPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_root", "could not resolve root_path")
		return
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		writeError(w, http.StatusBadRequest, "invalid_root", "root_path must be an existing directory")
		return
	}

	src, err := s.catalog.CreateSource(r.Context(), body.Title, body.Kind, abs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not create source")
		return
	}
	writeJSON(w, http.StatusCreated, viewSource(src))
}

func (s *Server) deleteSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	err := s.catalog.DeleteSource(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "source does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete source")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) scanSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	result, err := s.scanner.ScanSource(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "source does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "scan_failed", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]int{
		"works":  result.Works,
		"tracks": result.Tracks,
	})
}
