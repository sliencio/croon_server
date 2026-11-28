package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

type pluginView struct {
	ID            int64           `json:"id"`
	Name          string          `json:"name"`
	Kind          string          `json:"kind"`
	BaseURL       string          `json:"base_url"`
	Config        json.RawMessage `json:"config"`
	Capabilities  []string        `json:"capabilities"`
	Enabled       bool            `json:"enabled"`
	ContentType   string          `json:"content_type"`
	ScrapeDefault bool            `json:"scrape_default"`
	WasmSize      int64           `json:"wasm_size"`
	LastSeen      *string         `json:"last_seen"`
}

func viewPlugin(p catalog.Plugin) pluginView {
	cfg := json.RawMessage(p.Config)
	if len(cfg) == 0 || !json.Valid(cfg) {
		cfg = json.RawMessage("{}")
	}
	kind := p.Kind
	if kind == "" {
		kind = catalog.PluginKindHTTP
	}
	return pluginView{
		ID: p.ID, Name: p.Name, Kind: kind, BaseURL: p.BaseURL,
		Config: cfg, Capabilities: p.Capabilities, Enabled: p.Enabled,
		WasmSize: p.WasmSize, LastSeen: p.LastSeen, ContentType: p.ContentType, ScrapeDefault: p.ScrapeDefault,
	}
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	list, err := s.catalog.ListPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list plugins")
		return
	}
	views := make([]pluginView, 0, len(list))
	for _, p := range list {
		views = append(views, viewPlugin(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": views})
}

// createPlugin 注册 HTTP 插件：插件是独立服务，服务端 POST {base_url}/scrape。
func (s *Server) createPlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name         string   `json:"name"`
		BaseURL      string   `json:"base_url"`
		Token        string   `json:"token"`
		Capabilities []string `json:"capabilities"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	p, err := s.catalog.CreatePlugin(r.Context(), body.Name, body.BaseURL, body.Token, body.Capabilities)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "plugin name and base_url are required")
		return
	}
	writeJSON(w, http.StatusCreated, viewPlugin(p))
}

// createWasmPlugin 上传一个 WASM 插件：multipart/form-data，
// 字段 name、config（可选，JSON 字符串）、file（.wasm 二进制）。
func (s *Server) createWasmPlugin(w http.ResponseWriter, r *http.Request) {
	// 留 1MB 给表单其它字段，二进制本身由下面的 LimitReader 再卡一次。
	r.Body = http.MaxBytesReader(baseResponseWriter(w), r.Body, catalog.MaxPluginWasm+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request",
			"expected multipart/form-data with a name and a file field")
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	config := strings.TrimSpace(r.FormValue("config"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "file is required")
		return
	}
	defer file.Close()

	binary, err := io.ReadAll(io.LimitReader(file, catalog.MaxPluginWasm+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "could not read the uploaded file")
		return
	}
	if len(binary) > catalog.MaxPluginWasm {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "wasm module is too large")
		return
	}
	if err := s.plugins.ValidateWasm(r.Context(), binary); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_wasm", err.Error())
		return
	}

	p, err := s.catalog.CreateWasmPlugin(r.Context(), name, binary, config)
	if err != nil {
		switch {
		case errors.Is(err, catalog.ErrInvalidWasm):
			writeError(w, http.StatusBadRequest, "invalid_wasm", "file is not a wasm module")
		case strings.Contains(err.Error(), "UNIQUE"):
			writeError(w, http.StatusConflict, "name_taken", "a plugin with this name already exists")
		default:
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, viewPlugin(p))
}

// replacePluginWasm 直接传二进制替换已有插件（升级插件时用）。
func (s *Server) replacePluginWasm(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(baseResponseWriter(w), r.Body, catalog.MaxPluginWasm+1)
	binary, err := io.ReadAll(io.LimitReader(r.Body, catalog.MaxPluginWasm+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "could not read the request body")
		return
	}
	if len(binary) > catalog.MaxPluginWasm {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "wasm module is too large")
		return
	}
	if err := s.plugins.ValidateWasm(r.Context(), binary); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_wasm", err.Error())
		return
	}

	err = s.catalog.ReplacePluginWasm(r.Context(), id, binary)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin does not exist")
		return
	}
	if err != nil {
		if errors.Is(err, catalog.ErrInvalidWasm) {
			writeError(w, http.StatusBadRequest, "invalid_wasm", "file is not a wasm module")
			return
		}
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "wasm_size": len(binary)})
}

// patchPlugin 改启用状态或配置。配置是插件自定义的 JSON，服务端不解释。
func (s *Server) patchPlugin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		Enabled       *bool           `json:"enabled"`
		Config        json.RawMessage `json:"config"`
		ContentType   *string         `json:"content_type"`
		ScrapeDefault *bool           `json:"scrape_default"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	patch := catalog.PluginPatch{Enabled: body.Enabled, ContentType: body.ContentType, ScrapeDefault: body.ScrapeDefault}
	if len(body.Config) > 0 {
		cfg := string(body.Config)
		patch.Config = &cfg
	}

	p, err := s.catalog.UpdatePlugin(r.Context(), id, patch)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, viewPlugin(p))
}

func (s *Server) deletePlugin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	err := s.catalog.DeletePlugin(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete plugin")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// scrapeWork 向所有启用的插件询问这本书的元数据候选。
func (s *Server) scrapeWork(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	work, err := s.catalog.GetWork(r.Context(), workID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load work")
		return
	}

	plugins, err := s.catalog.EnabledPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load plugins")
		return
	}

	var request struct {
		PluginID *int64 `json:"plugin_id"`
		Fallback bool   `json:"fallback"`
	}
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, &request) {
			return
		}
	}
	slog.Info("开始刮削", "category", "plugin", "work_id", work.ID, "title", work.Title)
	failures := []string{}
	sources := make([]plugin.Source, 0, len(plugins))
	for _, p := range plugins {
		if p.ContentType != work.ContentType || (request.PluginID != nil && !request.Fallback && p.ID != *request.PluginID) {
			continue
		}
		src := plugin.Source{Plugin: p}
		if p.Kind == catalog.PluginKindWasm {
			bin, err := s.catalog.PluginWasm(r.Context(), p.ID)
			if err != nil {
				// 记录在库里但没有二进制：跳过它，别影响其它插件。
				failures = append(failures, p.Name+": wasm binary is missing")
				continue
			}
			src.Wasm = bin
		}
		sources = append(sources, src)
	}

	if len(sources) == 0 {
		slog.Warn("刮削失败：没有适用的已启用插件", "category", "plugin", "work_id", work.ID, "title", work.Title)
		writeJSON(w, http.StatusOK, map[string]any{
			"candidates": []any{},
			"failures":   append(failures, "no scrape plugins are enabled"),
		})
		return
	}

	// 先用选中的插件；失败或没有匹配时才尝试其他适用插件。
	if request.PluginID != nil && request.Fallback {
		for i := range sources {
			if sources[i].Plugin.ID == *request.PluginID {
				sources[0], sources[i] = sources[i], sources[0]
				break
			}
		}
	}
	candidates := []plugin.Candidate{}
	for _, src := range sources {
		queries := []string{work.Title}
		if key := scrapeTitleKey(work.Title); key != "" && !strings.EqualFold(key, strings.TrimSpace(work.Title)) {
			queries = append(queries, key)
		}
		var matched []plugin.Candidate
		for _, title := range queries {
			items, err := s.plugins.ScrapeSource(r.Context(), src, plugin.Query{Title: title, Author: work.Author})
			if err != nil {
				failures = append(failures, src.Plugin.Name+": "+err.Error())
				break
			}
			for _, item := range items {
				if sameScrapeTitle(work.Title, item.Title) {
					matched = append(matched, item)
				}
			}
			if len(matched) > 0 {
				break
			}
		}
		s.catalog.TouchPlugin(r.Context(), src.Plugin.ID)
		if len(matched) == 0 {
			slog.Info("插件未找到匹配结果", "category", "plugin", "work_id", work.ID, "title", work.Title, "plugin", src.Plugin.Name)
		}
		candidates = append(candidates, matched...)
		if request.PluginID != nil && request.Fallback && len(matched) > 0 {
			break
		}
	}
	for _, failure := range failures {
		slog.Warn("插件刮削失败", "category", "plugin", "work_id", work.ID, "title", work.Title, "error", failure)
	}
	if len(candidates) == 0 {
		slog.Info("刮削完成：没有同名结果", "category", "plugin", "work_id", work.ID, "title", work.Title)
	} else {
		slog.Info("刮削完成：找到候选", "category", "plugin", "work_id", work.ID, "title", work.Title, "candidates", len(candidates))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"candidates": candidates,
		"failures":   failures,
	})
}

func (s *Server) applyScrape(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Title    string `json:"title"`
		Author   string `json:"author"`
		Narrator string `json:"narrator"`
		Summary  string `json:"summary"`
		CoverURL string `json:"cover_url"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	work, err := s.catalog.GetWork(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, 404, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, 500, "internal_error", "could not load work")
		return
	}
	if !sameScrapeTitle(work.Title, body.Title) {
		writeError(w, 400, "title_mismatch", "candidate title does not match work")
		return
	}
	patch := catalog.WorkPatch{}
	if strings.TrimSpace(work.Author) == "" && strings.TrimSpace(body.Author) != "" {
		patch.Author = &body.Author
	}
	if strings.TrimSpace(work.Narrator) == "" && strings.TrimSpace(body.Narrator) != "" {
		patch.Narrator = &body.Narrator
	}
	if strings.TrimSpace(work.Summary) == "" && strings.TrimSpace(body.Summary) != "" {
		patch.Summary = &body.Summary
	}
	if body.CoverURL != "" {
		path, err := s.downloadScrapeCover(r, id, body.CoverURL)
		if err != nil {
			slog.Warn("应用封面失败", "category", "plugin", "work_id", id, "title", work.Title, "error", err.Error())
			writeError(w, 400, "cover_error", "could not download cover: "+err.Error())
			return
		}
		patch.CoverPath = &path
	}
	work, err = s.catalog.UpdateWork(r.Context(), id, patch)
	if err != nil {
		writeError(w, 500, "internal_error", "could not apply metadata")
		return
	}
	slog.Info("刮削结果已应用", "category", "plugin", "work_id", id, "title", work.Title, "cover", body.CoverURL != "")
	writeJSON(w, 200, viewWork(work))
	s.emit(r.Context(), "work.updated", map[string]any{"work_id": id})
}

func (s *Server) downloadScrapeCover(r *http.Request, id int64, raw string) (string, error) {
	return s.storeScrapeCover(r, fmt.Sprint(id), raw)
}

func (s *Server) storeScrapeCover(r *http.Request, key, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid URL")
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil || len(data) > maxCoverBytes {
		return "", fmt.Errorf("invalid image size")
	}
	ext := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp"}[http.DetectContentType(data)]
	if ext == "" {
		return "", fmt.Errorf("unsupported image")
	}
	dir := filepath.Join(s.dataDir, "covers")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".scrape-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	name := key + ext
	if err = os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return "", err
	}
	return "covers/" + name, nil
}
