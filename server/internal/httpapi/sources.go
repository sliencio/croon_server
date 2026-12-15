package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"croon/server/internal/catalog"
	"croon/server/internal/dav"
)

type sourceView struct {
	ID          int64   `json:"id"`
	Title       string  `json:"title"`
	Kind        string  `json:"kind"`
	Media       string  `json:"media"`
	ContentType string  `json:"content_type"`
	Layout      string  `json:"layout"`
	RootPath    string  `json:"root_path"`
	Enabled     bool    `json:"enabled"`
	ScannedAt   *string `json:"scanned_at"`
}

func viewSource(s catalog.Source) sourceView {
	kind := s.Kind
	if s.Media == "strm" {
		kind = "strm" // 对外统一显示成 strm，内部仍是 local
	}
	contentType := s.ContentType
	if contentType == "" {
		contentType = catalog.ContentAudiobook
	}
	return sourceView{
		ID: s.ID, Title: s.Title, Kind: kind, Media: s.Media,
		ContentType: contentType, Layout: s.Layout,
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
		Title       string `json:"title"`
		Kind        string `json:"kind"`
		ContentType string `json:"content_type"`
		Layout      string `json:"layout"`
		RootPath    string `json:"root_path"`
		URL         string `json:"url"`
		Username    string `json:"username"`
		Password    string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	body.Title = strings.TrimSpace(body.Title)
	body.RootPath = strings.TrimSpace(body.RootPath)
	body.URL = strings.TrimSpace(body.URL)
	if body.Kind == "" {
		body.Kind = "local"
	}
	if body.Title == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "title is required")
		return
	}

	contentType := catalog.ContentAudiobook
	if strings.TrimSpace(body.ContentType) != "" {
		parsed, ok := catalog.ParseContentType(body.ContentType)
		if !ok {
			writeError(w, http.StatusBadRequest, "bad_request", "content_type must be audiobook or music")
			return
		}
		contentType = parsed
	}
	if contentType == catalog.ContentMusic && body.Layout != "" && body.Layout != "dir" {
		writeError(w, http.StatusBadRequest, "bad_request", "music sources require layout dir")
		return
	}

	switch body.Kind {
	case "local", "strm":
		if body.RootPath == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "root_path is required")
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
		// 飞牛上只有被授权的目录可读写，提前拦住，免得存进去之后扫描全是权限错误。
		if roots := fnosRoots(); !withinAuthorizedRoots(abs, roots) {
			writeError(w, http.StatusBadRequest, "root_not_authorized",
				"directory is outside the folders this app is authorized to access")
			return
		}

		src, err := s.catalog.CreateSource(r.Context(), catalog.SourceSpec{
			Title:       body.Title,
			Kind:        body.Kind,
			RootPath:    abs,
			Layout:      body.Layout,
			ContentType: contentType,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not create source")
			return
		}
		writeJSON(w, http.StatusCreated, viewSource(src))

	case "webdav":
		if body.URL == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "url is required for webdav sources")
			return
		}
		if len(s.vaultKey) == 0 {
			writeError(w, http.StatusInternalServerError, "vault_unavailable", "server cannot encrypt credentials")
			return
		}

		configJSON, err := dav.StoreConfig(body.URL, body.Username, body.Password, s.vaultKey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not store credentials")
			return
		}

		src, err := s.catalog.CreateSource(r.Context(), catalog.SourceSpec{
			Title:       body.Title,
			Kind:        "webdav",
			RootPath:    body.URL,
			Config:      configJSON,
			Layout:      body.Layout,
			ContentType: contentType,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not create source")
			return
		}
		writeJSON(w, http.StatusCreated, viewSource(src))

	default:
		writeError(w, http.StatusBadRequest, "kind_not_supported", "kind must be local, strm or webdav")
	}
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

	scan := s.scanner.ScanSource
	switch r.URL.Query().Get("mode") {
	case "", "incremental":
	case "full":
		scan = s.scanner.FullScanSource
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "无效的扫描模式")
		return
	}
	result, err := scan(r.Context(), id)
	if scanConflict(w, err) {
		return
	}
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "source does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "scan_failed", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]int{
		"works":   result.Works,
		"tracks":  result.Tracks,
		"skipped": result.Skipped,
	})

	s.emit(r.Context(), "library.scanned", map[string]any{
		"source_id": id,
		"works":     result.Works,
		"tracks":    result.Tracks,
	})
	// 开了自动增量刮削的源，手动扫描完也顺手把队列消费掉。
	if s.autoScrapeEnabled(r.Context(), id) {
		s.startPendingScrape(id)
	}
}

// scanStatus 给界面轮询用：返回索引进度和后台补时长的进度。
func (s *Server) scanStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.scanner.Status(id))
}
