package httpapi

import (
	"errors"
	"net/http"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

type pluginView struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	BaseURL      string   `json:"base_url"`
	Capabilities []string `json:"capabilities"`
	Enabled      bool     `json:"enabled"`
	LastSeen     *string  `json:"last_seen"`
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	list, err := s.catalog.ListPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list plugins")
		return
	}
	views := make([]pluginView, 0, len(list))
	for _, p := range list {
		views = append(views, pluginView{
			ID: p.ID, Name: p.Name, BaseURL: p.BaseURL,
			Capabilities: p.Capabilities, Enabled: p.Enabled, LastSeen: p.LastSeen,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": views})
}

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
	writeJSON(w, http.StatusCreated, pluginView{
		ID: p.ID, Name: p.Name, BaseURL: p.BaseURL,
		Capabilities: p.Capabilities, Enabled: p.Enabled,
	})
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
	if len(plugins) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"candidates": []any{},
			"failures":   []string{"no scrape plugins are enabled"},
		})
		return
	}

	client := plugin.NewClient()
	candidates, failures := client.ScrapeAll(r.Context(), plugins, plugin.Query{
		Title:  work.Title,
		Author: work.Author,
	})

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
	s.emit(r.Context(), "work.updated", map[string]any{"work_id": workID, "source": "scrape"})
}
