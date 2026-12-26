package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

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
		Title       string   `json:"title"`
		ContentType string   `json:"content_type"`
		Songs       []string `json:"songs"`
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
	if len(body.Songs) > 0 && body.ContentType == "" {
		body.ContentType = catalog.ContentMusic
	}
	if len(body.Songs) > 0 && body.ContentType != "" && body.ContentType != catalog.ContentMusic {
		writeError(w, http.StatusBadRequest, "bad_request", "songs can only be added to a music playlist")
		return
	}

	p, _ := auth.FromContext(r.Context())
	ctx := r.Context()

	// 按歌名批量建歌单：先匹配出歌曲，再创建，避免留下空歌单。
	var matched []catalog.Song
	var unmatched []string
	if len(body.Songs) > 0 {
		ids, restricted, err := s.allowedSourceIDs(ctx, p)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
			return
		}
		var filter []int64
		if restricted {
			filter = ids
		}
		matched, unmatched, err = s.resolveMusicPlaylistSongs(ctx, body.Songs, filter)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not load songs")
			return
		}
		if len(matched) == 0 {
			writeError(w, http.StatusBadRequest, "bad_request", "没有找到任何歌曲")
			return
		}
	}

	var pl catalog.Playlist
	var err error
	if r.PathValue("id") != "" {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		if len(matched) == 0 {
			writeError(w, 400, "bad_request", "songs required")
			return
		}
		pl, err = s.catalog.GetPlaylist(ctx, p.MemberID, id)
		if err != nil || pl.ContentType != catalog.ContentMusic {
			writeError(w, 404, "not_found", "music playlist does not exist")
			return
		}
	} else {
		pl, err = s.catalog.CreatePlaylist(ctx, p.MemberID, body.Title, body.ContentType)
		if err != nil {
			writeError(w, 400, "bad_request", mapPlaylistErr(err))
			return
		}
	}
	added := 0
	if len(matched) > 0 {
		added, err = s.catalog.AppendMusicSongs(ctx, p.MemberID, pl.ID, matched)
		if err == nil {
			pl, err = s.catalog.GetPlaylist(ctx, p.MemberID, pl.ID)
		}
		if err != nil {
			writeError(w, 500, "internal_error", "could not update playlist")
			return
		}
	}

	response := map[string]any{
		"id": pl.ID, "title": pl.Title, "content_type": pl.ContentType,
		"item_count": pl.ItemCount, "updated_at": pl.UpdatedAt,
	}
	if len(body.Songs) > 0 {
		views := make([]songView, 0, len(matched))
		for _, song := range matched {
			views = append(views, viewSong(song))
		}
		if unmatched == nil {
			unmatched = []string{}
		}
		response["added_count"] = added
		response["songs"] = views
		response["unmatched"] = unmatched
	}
	if r.PathValue("id") != "" {
		writeJSON(w, http.StatusOK, response)
		return
	}
	writeJSON(w, http.StatusCreated, response)
}

// resolveMusicPlaylistSongs 把一组歌名匹配成音乐库里的歌曲：
// 先精确匹配标题，再唯一包含匹配；同名时取第一首，重复歌名只加一次。
func (s *Server) resolveMusicPlaylistSongs(ctx context.Context, names []string, sourceIDs []int64) ([]catalog.Song, []string, error) {
	songs, _, err := s.catalog.ListMusicSongs(ctx, catalog.SongFilter{}, sourceIDs, 200000, 0)
	if err != nil {
		return nil, nil, err
	}
	type entry struct {
		song catalog.Song
		key  string
	}
	entries := make([]entry, 0, len(songs))
	for _, song := range songs {
		title := viewSong(song).Title
		entries = append(entries, entry{song: song, key: musicTitleKey(title)})
	}
	var matched []catalog.Song
	var unmatched []string
	seen := map[int64]bool{}
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		key := musicTitleKey(name)
		if key == "" {
			continue
		}
		found := -1
		for i, e := range entries {
			if e.key == key {
				found = i
				break
			}
		}
		if found < 0 {
			for i, e := range entries {
				if strings.Contains(e.key, key) {
					found = i
					break
				}
			}
		}
		if found < 0 {
			unmatched = append(unmatched, name)
			continue
		}
		song := entries[found].song
		if seen[song.TrackID] {
			continue
		}
		seen[song.TrackID] = true
		matched = append(matched, song)
	}
	return matched, unmatched, nil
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
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: playlists.member_id, playlists.title") {
		writeError(w, 409, "duplicate_playlist", "歌单名称已存在")
		return
	}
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
