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
		ContentType     *string `json:"content_type"`
		CollectionID    *int64  `json:"collection_id"`
		ClearCollection bool    `json:"clear_collection"`
		LockedFields    *int    `json:"locked_fields"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	if body.ContentType != nil {
		if _, ok := catalog.ParseContentType(*body.ContentType); !ok {
			writeError(w, http.StatusBadRequest, "bad_request", "content_type must be audiobook or music")
			return
		}
	}

	patch := catalog.WorkPatch{
		Title:          body.Title,
		Author:         body.Author,
		Narrator:       body.Narrator,
		Summary:        body.Summary,
		ContentType:    body.ContentType,
		Collection:     body.CollectionID,
		ClearColl:      body.ClearCollection,
		ManualMetadata: true,
		MetadataLocked: body.LockedFields,
	}
	if body.LockedFields != nil && (*body.LockedFields&^catalog.LockAll) != 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid locked_fields")
		return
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
	writeJSON(w, http.StatusOK, s.viewWork(work))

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

	order, _ := s.catalog.SeriesOrder(r.Context(), workID)
	writeJSON(w, http.StatusOK, map[string]any{
		"series_order": order,
		"work":         s.viewWork(work),
		"labels":       labelNames,
		"favorite":     favorite,
		"position":     pos,
	})
}

// deleteWork 把一本书从库里移除。磁盘上的音频一个字节都不动，
// 同时把它的相对路径记进忽略表，下次扫描不会又冒出来。
func (s *Server) deleteWork(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	deleted, err := s.catalog.DeleteWork(r.Context(), workID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete work")
		return
	}

	if err := s.catalog.IgnorePath(r.Context(), deleted.SourceID, deleted.RelPath); err != nil {
		// 记录失败不影响这次删除，只是下次扫描可能会重新扫出来。
		s.emit(r.Context(), "work.delete_ignore_failed", map[string]any{
			"work_id": workID, "error": err.Error(),
		})
	}

	w.WriteHeader(http.StatusNoContent)
	s.emit(r.Context(), "work.deleted", map[string]any{
		"work_id": workID, "rel_path": deleted.RelPath,
	})
}

// ---------- 章节维护 ----------

func (s *Server) patchTrack(w http.ResponseWriter, r *http.Request) {
	trackID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		Title string `json:"title"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	track, err := s.catalog.RenameTrack(r.Context(), trackID, body.Title)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "track does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, viewTrack(track))
	s.emit(r.Context(), "track.updated", map[string]any{"track_id": trackID})
}

// reorderTracks 接收整本书的章节 id 顺序，按顺序重排。
func (s *Server) reorderTracks(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	var body struct {
		TrackIDs []int64 `json:"track_ids"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(body.TrackIDs) == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "track_ids must not be empty")
		return
	}

	if err := s.catalog.ReorderTracks(r.Context(), workID, body.TrackIDs); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	tracks, err := s.catalog.ListTracks(r.Context(), workID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list tracks")
		return
	}
	views := make([]trackView, 0, len(tracks))
	for _, t := range tracks {
		views = append(views, viewTrack(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": views})
	s.emit(r.Context(), "tracks.reordered", map[string]any{"work_id": workID})
}
