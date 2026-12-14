package httpapi

import (
	"errors"
	"net/http"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

type playlistView struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	ContentType string `json:"content_type"`
	ItemCount   int    `json:"item_count"`
	UpdatedAt   string `json:"updated_at"`
}

func viewPlaylist(p catalog.Playlist) playlistView {
	return playlistView{
		ID: p.ID, Title: p.Title, ContentType: p.ContentType,
		ItemCount: p.ItemCount, UpdatedAt: p.UpdatedAt,
	}
}

func (s *Server) listPlaylists(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())

	contentType, ok := contentTypeParam(w, r)
	if !ok {
		return
	}

	list, err := s.catalog.ListPlaylists(r.Context(), p.MemberID, contentType)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list playlists")
		return
	}
	views := make([]playlistView, 0, len(list))
	for _, pl := range list {
		views = append(views, viewPlaylist(pl))
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": views})
}

func (s *Server) createPlaylist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title       string `json:"title"`
		ContentType string `json:"content_type"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.ContentType != "" {
		if _, ok := catalog.ParseContentType(body.ContentType); !ok {
			writeError(w, http.StatusBadRequest, "bad_request", "content_type must be audiobook or music")
			return
		}
	}

	p, _ := auth.FromContext(r.Context())
	pl, err := s.catalog.CreatePlaylist(r.Context(), p.MemberID, body.Title, body.ContentType)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", mapPlaylistErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, viewPlaylist(pl))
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

// getPlaylist 按歌单类型返回对应条目：
// 书单返回 works，歌单返回 songs；两者都带 playlist 本身。
func (s *Server) getPlaylist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	pl, err := s.catalog.GetPlaylist(r.Context(), p.MemberID, id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load playlist")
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

	resp := map[string]any{"playlist": viewPlaylist(pl)}

	if pl.ContentType == catalog.ContentMusic {
		songs, err := s.catalog.PlaylistTracks(r.Context(), p.MemberID, id, filter)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not load playlist")
			return
		}
		views := make([]songView, 0, len(songs))
		for _, song := range songs {
			views = append(views, viewSong(song))
		}
		resp["songs"] = views
	} else {
		works, err := s.catalog.PlaylistWorks(r.Context(), p.MemberID, id, filter)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not load playlist")
			return
		}
		views := make([]workView, 0, len(works))
		for _, item := range works {
			views = append(views, s.viewWork(item))
		}
		resp["works"] = views
	}

	writeJSON(w, http.StatusOK, resp)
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
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
	case errors.Is(err, catalog.ErrPlaylistKind):
		writeError(w, http.StatusBadRequest, "playlist_kind_mismatch", "this is a music playlist; add tracks instead")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", "could not add item")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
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
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
	case errors.Is(err, catalog.ErrPlaylistKind):
		writeError(w, http.StatusBadRequest, "playlist_kind_mismatch", "this is a music playlist; remove tracks instead")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", "could not remove item")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---------- 歌单条目（音轨级） ----------

func (s *Server) addPlaylistTrack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	trackID, ok := pathID(w, r, "track")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	err := s.catalog.AddPlaylistTrack(r.Context(), p.MemberID, id, trackID)
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
	case errors.Is(err, catalog.ErrPlaylistKind):
		writeError(w, http.StatusBadRequest, "playlist_kind_mismatch", "only music tracks can be added to a music playlist")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", "could not add track")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) removePlaylistTrack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	trackID, ok := pathID(w, r, "track")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())

	err := s.catalog.RemovePlaylistTrack(r.Context(), p.MemberID, id, trackID)
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
	case errors.Is(err, catalog.ErrPlaylistKind):
		writeError(w, http.StatusBadRequest, "playlist_kind_mismatch", "this is a music playlist; use its tracks")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", "could not remove track")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) reorderPlaylistTracks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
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

	p, _ := auth.FromContext(r.Context())
	err := s.catalog.ReorderPlaylistTracks(r.Context(), p.MemberID, id, body.TrackIDs)
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "playlist does not exist")
	case errors.Is(err, catalog.ErrPlaylistKind):
		writeError(w, http.StatusBadRequest, "bad_request", "track does not belong to this playlist")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal_error", "could not reorder playlist")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// mapPlaylistErr 给创建失败挑一条能直接返回的文案。
func mapPlaylistErr(err error) string {
	if errors.Is(err, catalog.ErrPlaylistKind) {
		return "playlist content type mismatch"
	}
	return err.Error()
}
