package httpapi

import (
	"errors"
	"net/http"

	"croon/server/internal/catalog"
)

type webhookView struct {
	ID        int64    `json:"id"`
	URL       string   `json:"url"`
	Events    []string `json:"events"`
	Enabled   bool     `json:"enabled"`
	CreatedAt string   `json:"created_at"`
}

func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request) {
	list, err := s.catalog.ListWebhooks(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list webhooks")
		return
	}
	views := make([]webhookView, 0, len(list))
	for _, h := range list {
		views = append(views, webhookView{
			ID: h.ID, URL: h.URL, Events: h.Events, Enabled: h.Enabled, CreatedAt: h.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": views})
}

func (s *Server) createWebhook(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL    string   `json:"url"`
		Secret string   `json:"secret"`
		Events []string `json:"events"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	hook, err := s.catalog.CreateWebhook(r.Context(), body.URL, body.Secret, body.Events)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "webhook url is required")
		return
	}
	writeJSON(w, http.StatusCreated, webhookView{
		ID: hook.ID, URL: hook.URL, Events: hook.Events, Enabled: hook.Enabled,
	})
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	err := s.catalog.DeleteWebhook(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "webhook does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete webhook")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// testWebhook 立刻派发一条测试事件，方便用户验证回调地址。
func (s *Server) testWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	hook, err := s.catalog.WebhookByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "webhook does not exist")
		return
	}

	s.hooks.DeliverNow(r.Context(), hook, "test", map[string]any{
		"message": "这是一条测试事件",
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}
