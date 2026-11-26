package httpapi

import (
	"errors"
	"net/http"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

type playlistView struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	ItemCount int    `json:"item_count"`
	UpdatedAt string `json:"updated_at"`
}

func (s *Server) listPlaylists(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	list, err := s.catalog.ListPlaylists(r.Context(), p.MemberID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list playlists")
		return
	}
	views := make([]playlistView, 0, len(list))
	for _, pl := range list {
		views = append(views, playlistView{
			ID: pl.ID, Title: pl.Title, ItemCount: pl.ItemCount, UpdatedAt: pl.UpdatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": views})
}

func (s *Server) createPlaylist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	p, _ := auth.FromContext(r.Context())
	pl, err := s.catalog.CreatePlaylist(r.Context(), p.MemberID, body.Title)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "playlist title is required")
		return
	}
	writeJSON(w, http.StatusCreated, playlistView{ID: pl.ID, Title: pl.Title})
}

func (s *Server) patchPlaylist(w http.ResponseWriter, r *http.Request) {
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
	p, _ := auth.FromContext(r.Context())

	err := s.catalog.RenamePlaylist(r.Context(), p.MemberID, id, body.Title)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "could not rename playlist")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	err := s.catalog.DeletePlaylist(r.Context(), p.MemberID, id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not delete playlist")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getPlaylist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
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

	works, err := s.catalog.PlaylistWorks(r.Context(), p.MemberID, id, filter)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load playlist")
		return
	}

	views := make([]workView, 0, len(works))
	for _, item := range works {
		views = append(views, viewWork(item))
	}
	writeJSON(w, http.StatusOK, map[string]any{"works": views})
}

func (s *Server) addPlaylistItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	workID, ok := pathID(w, r, "work")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	err := s.catalog.AddPlaylistItem(r.Context(), p.MemberID, id, workID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not add item")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removePlaylistItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	workID, ok := pathID(w, r, "work")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	err := s.catalog.RemovePlaylistItem(r.Context(), p.MemberID, id, workID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not remove item")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
