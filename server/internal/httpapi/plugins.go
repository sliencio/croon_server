package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

type pluginView struct {
	ID           int64           `json:"id"`
	Name         string          `json:"name"`
	Kind         string          `json:"kind"`
	BaseURL      string          `json:"base_url"`
	Config       json.RawMessage `json:"config"`
	Capabilities []string        `json:"capabilities"`
	Enabled      bool            `json:"enabled"`
	WasmSize     int64           `json:"wasm_size"`
	LastSeen     *string         `json:"last_seen"`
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
		WasmSize: p.WasmSize, LastSeen: p.LastSeen,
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
	r.Body = http.MaxBytesReader(w, r.Body, catalog.MaxPluginWasm+(1<<20))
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

	r.Body = http.MaxBytesReader(w, r.Body, catalog.MaxPluginWasm+1)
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
		Enabled *bool           `json:"enabled"`
		Config  json.RawMessage `json:"config"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	patch := catalog.PluginPatch{Enabled: body.Enabled}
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

	failures := []string{}
	sources := make([]plugin.Source, 0, len(plugins))
	for _, p := range plugins {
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
		writeJSON(w, http.StatusOK, map[string]any{
			"candidates": []any{},
			"failures":   append(failures, "no scrape plugins are enabled"),
		})
		return
	}

	candidates, scrapeFailures := s.plugins.ScrapeAll(r.Context(), sources, plugin.Query{
		Title:  work.Title,
		Author: work.Author,
	})
	failures = append(failures, scrapeFailures...)

	for _, p := range plugins {
		s.catalog.TouchPlugin(r.Context(), p.ID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"candidates": candidates,
		"failures":   failures,
	})
}

// applyScrape 把选中的候选字段写回作品。
func (s *Server) applyScrape(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		Title    *string `json:"title"`
		Author   *string `json:"author"`
		Narrator *string `json:"narrator"`
		Summary  *string `json:"summary"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	work, err := s.catalog.UpdateWork(r.Context(), workID, catalog.WorkPatch{
		Title:    body.Title,
		Author:   body.Author,
		Narrator: body.Narrator,
		Summary:  body.Summary,
	})
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not apply metadata")
		return
	}
	writeJSON(w, http.StatusOK, viewWork(work))
	s.emit(r.Context(), "work.updated", map[string]any{"work_id": work.ID})
}
