package httpapi

import (
	"errors"
	"net/http"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

func (s *Server) patchWork(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		Title           *string `json:"title"`
		Author          *string `json:"author"`
		Narrator        *string `json:"narrator"`
		Summary         *string `json:"summary"`
		CollectionID    *int64  `json:"collection_id"`
		ClearCollection bool    `json:"clear_collection"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	patch := catalog.WorkPatch{
		Title:      body.Title,
		Author:     body.Author,
		Narrator:   body.Narrator,
		Summary:    body.Summary,
		Collection: body.CollectionID,
		ClearColl:  body.ClearCollection,
	}

	work, err := s.catalog.UpdateWork(r.Context(), workID, patch)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not update work")
		return
	}
	writeJSON(w, http.StatusOK, viewWork(work))

	s.emit(r.Context(), "work.updated", map[string]any{"work_id": workID})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.catalog.Stats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not compute stats")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// getWorkDetail 在基础字段上再带上标签、是否收藏、当前进度，省客户端三次请求。
func (s *Server) getWorkDetail(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	p, _ := auth.FromContext(r.Context())
	if !s.canAccessWork(r.Context(), p, workID) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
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

	labels, _ := s.catalog.LabelsForWork(r.Context(), workID)
	labelNames := make([]string, 0, len(labels))
	for _, l := range labels {
		labelNames = append(labelNames, l.Name)
	}

	favorite, _ := s.catalog.IsFavorite(r.Context(), p.MemberID, workID)

	var pos *positionView
	if stored, found, err := s.catalog.GetPosition(r.Context(), p.MemberID, workID); err == nil && found {
		v := viewPosition(stored)
		pos = &v
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"work":     viewWork(work),
		"labels":   labelNames,
		"favorite": favorite,
		"position": pos,
	})
}
