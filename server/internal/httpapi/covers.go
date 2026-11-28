package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

const maxCoverBytes = 8 << 20 // 8 MiB

var coverExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true,
}

// uploadCover 接收 multipart 里的 "file" 字段，存到数据目录的 covers/ 下。
func (s *Server) uploadCover(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if _, err := s.catalog.GetWork(r.Context(), workID); errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}

	r.Body = http.MaxBytesReader(baseResponseWriter(w), r.Body, maxCoverBytes)
	if err := r.ParseMultipartForm(maxCoverBytes); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "expected multipart/form-data with a file field")
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "missing file field")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	if !coverExts[ext] {
		writeError(w, http.StatusBadRequest, "unsupported_image", "only jpg/png/webp/gif are accepted")
		return
	}

	dir := filepath.Join(s.dataDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not prepare cover directory")
		return
	}

	name := fmt.Sprintf("%d%s", workID, ext)
	dest := filepath.Join(dir, name)

	out, err := os.Create(dest)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not write cover")
		return
	}
	defer out.Close()

	if _, err := io.Copy(out, file); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not write cover")
		return
	}

	rel := "covers/" + name
	work, err := s.catalog.UpdateWork(r.Context(), workID, catalog.WorkPatch{CoverPath: &rel})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not save cover path")
		return
	}
	writeJSON(w, http.StatusOK, viewWork(work))
}

func (s *Server) serveCover(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())
	if !s.canAccessWork(r.Context(), p, workID) {
		writeError(w, http.StatusNotFound, "not_found", "cover does not exist")
		return
	}
	work, err := s.catalog.GetWork(r.Context(), workID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "cover does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load work")
		return
	}

	if work.CoverPath == nil {
		writeError(w, http.StatusNotFound, "not_found", "cover does not exist")
		return
	}

	s.serveStoredCover(w, r, *work.CoverPath)
}

func (s *Server) serveStoredCover(w http.ResponseWriter, r *http.Request, path string) {
	full := filepath.Join(s.dataDir, filepath.Clean(path))
	if !strings.HasPrefix(full, filepath.Join(s.dataDir, "covers")+string(os.PathSeparator)) {
		writeError(w, http.StatusNotFound, "not_found", "cover does not exist")
		return
	}

	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, full)
}
