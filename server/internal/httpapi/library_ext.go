package httpapi

import (
	"errors"
	"net/http"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

// ---------- 收藏 ----------

func (s *Server) listFavorites(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	limit := clamp(queryInt(r, "limit", 50), 1, 200)
	offset := clamp(queryInt(r, "offset", 0), 0, 1<<20)

	contentType, ok := contentTypeParam(w, r)
	if !ok {
		return
	}

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	var filter []int64
	if restricted {
		filter = ids
	}

	items, total, err := s.catalog.ListFavorites(r.Context(), p.MemberID, filter, contentType, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list favorites")
		return
	}

	views := make([]workView, 0, len(items))
	for _, it := range items {
		views = append(views, s.viewWork(it.Work))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"works": views, "total": total, "limit": limit, "offset": offset,
	})
}

func (s *Server) addFavorite(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	p, _ := auth.FromContext(r.Context())
	if !s.canAccessWork(r.Context(), p, workID) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}
	if _, err := s.catalog.GetWork(r.Context(), workID); errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}

	if err := s.catalog.AddFavorite(r.Context(), p.MemberID, workID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not add favorite")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeFavorite(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())
	if err := s.catalog.RemoveFavorite(r.Context(), p.MemberID, workID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not remove favorite")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 最近收听 ----------

func (s *Server) listRecent(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	limit := clamp(queryInt(r, "limit", 20), 1, 100)
	offset := clamp(queryInt(r, "offset", 0), 0, 1<<20)

	contentType, ok := contentTypeParam(w, r)
	if !ok {
		return
	}

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	var filter []int64
	if restricted {
		filter = ids
	}

	items, total, err := s.catalog.ListRecent(r.Context(), p.MemberID, filter, contentType, limit, offset, int64(queryInt(r, "track_id", 0)))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list recent")
		return
	}

	type item struct {
		Work           workView     `json:"work"`
		Position       positionView `json:"position"`
		Song           *songView    `json:"song,omitempty"`
		ChapterOrdinal int          `json:"chapter_ordinal,omitempty"`
	}
	views := make([]item, 0, len(items))
	for _, it := range items {
		row := item{Work: s.viewWork(it.Work), Position: viewPosition(it.Position), ChapterOrdinal: it.ChapterOrdinal}
		if it.Song != nil {
			song := viewSong(*it.Song)
			row.Song = &song
		}
		views = append(views, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": views, "total": total, "limit": limit, "offset": offset,
	})
}

func (s *Server) clearRecent(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if err := s.catalog.ClearRecent(r.Context(), p.MemberID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not clear recent")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 书签 ----------

type bookmarkView struct {
	ID        int64  `json:"id"`
	WorkID    int64  `json:"work_id"`
	TrackID   *int64 `json:"track_id"`
	OffsetMS  int64  `json:"offset_ms"`
	Note      string `json:"note"`
	CreatedAt string `json:"created_at"`
}

func (s *Server) listBookmarks(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	list, err := s.catalog.ListBookmarks(r.Context(), p.MemberID, workID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list bookmarks")
		return
	}
	views := make([]bookmarkView, 0, len(list))
	for _, b := range list {
		views = append(views, bookmarkView{
			ID: b.ID, WorkID: b.WorkID, TrackID: b.TrackID,
			OffsetMS: b.OffsetMS, Note: b.Note, CreatedAt: b.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"bookmarks": views})
}

func (s *Server) createBookmark(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		TrackID  *int64 `json:"track_id"`
		OffsetMS int64  `json:"offset_ms"`
		Note     string `json:"note"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.OffsetMS < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "offset_ms must not be negative")
		return
	}

	p, _ := auth.FromContext(r.Context())
	b, err := s.catalog.CreateBookmark(r.Context(), p.MemberID, workID, body.TrackID, body.OffsetMS, body.Note)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not create bookmark")
		return
	}
	writeJSON(w, http.StatusCreated, bookmarkView{
		ID: b.ID, WorkID: b.WorkID, TrackID: b.TrackID,
		OffsetMS: b.OffsetMS, Note: b.Note, CreatedAt: b.CreatedAt,
	})
}

func (s *Server) updateBookmark(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Note *string `json:"note"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Note == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "note is required")
		return
	}

	p, _ := auth.FromContext(r.Context())
	if err := s.catalog.UpdateBookmark(r.Context(), p.MemberID, id, *body.Note); err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "bookmark does not exist")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "could not update bookmark")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteBookmark(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	err := s.catalog.DeleteBookmark(r.Context(), p.MemberID, id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "bookmark does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete bookmark")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 已读标记 ----------

func (s *Server) listReadMarks(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	ids, err := s.catalog.ListReadTracks(r.Context(), p.MemberID, workID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list read marks")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"track_ids": ids})
}

func (s *Server) setReadMark(w http.ResponseWriter, r *http.Request, read bool) {
	trackID, ok := pathID(w, r, "track")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	if err := s.catalog.SetRead(r.Context(), p.MemberID, trackID, read); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not update read mark")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 标签 ----------

type labelView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	WorkCount int    `json:"work_count,omitempty"`
}

func (s *Server) listLabels(w http.ResponseWriter, r *http.Request) {
	list, err := s.catalog.ListLabels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list labels")
		return
	}
	views := make([]labelView, 0, len(list))
	for _, l := range list {
		views = append(views, labelView{ID: l.ID, Name: l.Name, WorkCount: l.WorkCount})
	}
	writeJSON(w, http.StatusOK, map[string]any{"labels": views})
}

func (s *Server) createLabel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	l, err := s.catalog.CreateLabel(r.Context(), body.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "label name is required")
		return
	}
	writeJSON(w, http.StatusCreated, labelView{ID: l.ID, Name: l.Name})
}

func (s *Server) deleteLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	err := s.catalog.DeleteLabel(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "label does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete label")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listWorkLabels(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.catalog.LabelsForWork(r.Context(), workID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list work labels")
		return
	}
	views := make([]labelView, 0, len(list))
	for _, l := range list {
		views = append(views, labelView{ID: l.ID, Name: l.Name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"labels": views})
}

func (s *Server) setWorkLabels(w http.ResponseWriter, r *http.Request) {
	workID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		LabelIDs []int64 `json:"label_ids"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.catalog.SetWorkLabels(r.Context(), workID, body.LabelIDs); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not set work labels")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 系列 ----------

type collectionView struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	WorkCount int    `json:"work_count,omitempty"`
}

func (s *Server) listCollections(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	var filter []int64
	if restricted {
		filter = ids
	}

	list, err := s.catalog.ListCollections(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list collections")
		return
	}
	views := make([]collectionView, 0, len(list))
	for _, c := range list {
		views = append(views, collectionView{ID: c.ID, Title: c.Title, WorkCount: c.WorkCount})
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": views})
}

func (s *Server) createCollection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	c, err := s.catalog.CreateCollection(r.Context(), body.Title)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "collection title is required")
		return
	}
	writeJSON(w, http.StatusCreated, collectionView{ID: c.ID, Title: c.Title})
}

func (s *Server) patchCollection(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Title string `json:"title"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	err := s.catalog.RenameCollection(r.Context(), id, body.Title)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "collection does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "could not rename collection")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteCollection(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	err := s.catalog.DeleteCollection(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "collection does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete collection")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listCollectionWorks 返回某个系列下的作品，界面上「点开系列再展开」用的就是它。
func (s *Server) listCollectionWorks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	limit := clamp(queryInt(r, "limit", 100), 1, 200)
	offset := clamp(queryInt(r, "offset", 0), 0, 1<<20)

	contentType, ok := contentTypeParam(w, r)
	if !ok {
		return
	}

	p, _ := auth.FromContext(r.Context())
	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	var filter []int64
	if restricted {
		filter = ids
	}

	filter, ok = sourceFilterParam(w, r, filter)
	if !ok {
		return
	}
	works, total, err := s.catalog.WorksInCollection(r.Context(), id, filter, contentType, limit, offset, p.MemberID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list collection works")
		return
	}

	views := make([]workView, 0, len(works))
	for _, item := range works {
		views = append(views, s.viewWork(item))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"works": views, "total": total, "limit": limit, "offset": offset,
	})
}

// autoGroupSeries 按书名前缀把作品归进系列。
func (s *Server) autoGroupSeries(w http.ResponseWriter, r *http.Request) {
	created, assigned, err := s.catalog.AutoGroupSeries(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not group series")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{
		"collections": created,
		"works":       assigned,
	})
}
