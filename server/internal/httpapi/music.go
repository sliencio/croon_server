package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

// ---------- 音乐浏览 ----------
// 专辑就是 content_type=music 的作品，用 /works?content_type=music 列；
// 这里补的是按歌手聚合和按歌曲平铺两种视图。

type musicArtistView struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	AlbumCount  int    `json:"album_count"`
	TrackCount  int    `json:"track_count"`
	TotalMS     int64  `json:"total_ms"`
	AvatarHash  string `json:"avatar_hash,omitempty"`
}

type songView struct {
	STRM         bool    `json:"strm,omitempty"`
	ID           int64   `json:"id"`
	WorkID       int64   `json:"work_id"`
	Ordinal      int     `json:"ordinal"`
	Title        string  `json:"title"`
	DisplayTitle string  `json:"display_title"`
	DurationMS   int64   `json:"duration_ms"`
	ByteSize     int64   `json:"byte_size"`
	AlbumTitle   string  `json:"album_title"`
	Artist       string  `json:"artist"`
	CoverPath    *string `json:"cover_path"`
	CoverHash    string  `json:"cover_hash,omitempty"`
	AlbumArtist  string  `json:"album_artist"`
	AlbumKey     string  `json:"album_key"`
	TrackCover   bool    `json:"track_cover"`
	AudioFormat  string  `json:"audio_format,omitempty"`
}

func viewSong(s catalog.Song) songView {
	title := displayTrackTitle(s.FilePath, s.Title)
	if filename := displayTrackTitle(s.FilePath, ""); filename != "" && title == filename {
		title = trimMusicTrailingNoise(musicQualitySuffix.ReplaceAllString(title, ""))
		if credit, name, ok := strings.Cut(title, " - "); ok &&
			strings.TrimSpace(name) != "" && s.Artist != "" && sameMusicCredit(credit, s.Artist) {
			title = name
		}
		title = firstMusicValue(decodeMusicInitials(title), filename)
	}
	return songView{
		ID: s.TrackID, WorkID: s.WorkID, Ordinal: s.Ordinal,
		Title: title, DisplayTitle: title,
		DurationMS: s.DurationMS, ByteSize: s.ByteSize,
		AlbumTitle: s.AlbumTitle, Artist: s.Artist, CoverPath: s.CoverPath, CoverHash: s.CoverHash, AlbumArtist: s.AlbumArtist, AlbumKey: s.AlbumKey, TrackCover: s.TrackCover,
		AudioFormat: trackAudioFormat(s.FilePath),
		STRM:        strings.HasPrefix(s.FilePath, strmPrefix),
	}
}

func (s *Server) musicRevision(w http.ResponseWriter, r *http.Request) {
	s.scrapeMu.Lock()
	batch := s.scrapeBatches[catalog.ContentMusic]
	s.scrapeMu.Unlock()
	running := false
	if batch != nil {
		batch.mu.Lock()
		running = batch.status.Running
		batch.mu.Unlock()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"revision": s.musicLibraryRevision.Load(),
		"running":  running,
	})
}

func (s *Server) listMusicArtists(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	limit := clamp(queryInt(r, "limit", 100), 1, 200)
	offset := clamp(queryInt(r, "offset", 0), 0, 1<<20)

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	var filter []int64
	if restricted {
		filter = ids
	}
	filter, ok := sourceFilterParam(w, r, filter)
	if !ok {
		return
	}

	artists, total, err := s.catalog.ListMusicArtists(
		r.Context(), r.URL.Query().Get("q"), filter, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list artists")
		return
	}

	views := make([]musicArtistView, 0, len(artists))
	var fallbackNames []string
	for _, a := range artists {
		first := firstAvatarArtist(a.Name)
		if a.AvatarHash == "" && first != a.Name {
			fallbackNames = append(fallbackNames, first)
		}
		views = append(views, musicArtistView{
			Name: a.Name, DisplayName: first, AlbumCount: a.AlbumCount,
			TrackCount: a.TrackCount, TotalMS: a.TotalMS, AvatarHash: a.AvatarHash,
		})
	}
	hashes, err := s.catalog.MusicArtistAvatarHashes(r.Context(), fallbackNames)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load artist avatars")
		return
	}
	for i := range views {
		if views[i].AvatarHash == "" {
			views[i].AvatarHash = hashes[views[i].DisplayName]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"artists": views, "total": total, "limit": limit, "offset": offset,
	})
}

func (s *Server) serveMusicArtistAvatar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principal, _ := auth.FromContext(ctx)
	ids, restricted, err := s.allowedSourceIDs(ctx, principal)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	if !restricted {
		ids = nil
	}
	name := r.URL.Query().Get("name")
	avatar, err := s.catalog.MusicArtistAvatar(ctx, name, ids)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "artist avatar does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load artist avatar")
		return
	}
	first := firstAvatarArtist(name)
	if avatar.Path == "" && first != name {
		avatar, err = s.catalog.StoredMusicArtistAvatar(ctx, first)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "could not load artist avatar")
			return
		}
	}
	if avatar.Path == "" {
		w.Header().Set("Cache-Control", "private, max-age=300")
		writeError(w, http.StatusNotFound, "not_found", "artist avatar does not exist")
		return
	}
	s.serveStoredCover(w, r, avatar.Path, avatar.Hash)
}

func (s *Server) listMusicSongs(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	limit := clamp(queryInt(r, "limit", 50), 1, 200)
	offset := clamp(queryInt(r, "offset", 0), 0, 1<<20)

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	var filter []int64
	if restricted {
		filter = ids
	}
	filter, ok := sourceFilterParam(w, r, filter)
	if !ok {
		return
	}

	f := catalog.SongFilter{
		Query:    r.URL.Query().Get("q"),
		Artist:   r.URL.Query().Get("artist"),
		AlbumID:  int64(queryInt(r, "album_id", 0)),
		AlbumKey: r.URL.Query().Get("album_key"),
	}
	if f.AlbumID < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "album_id must not be negative")
		return
	}

	songs, total, err := s.catalog.ListMusicSongs(r.Context(), f, filter, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list songs")
		return
	}

	views := make([]songView, 0, len(songs))
	for _, song := range songs {
		views = append(views, viewSong(song))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"songs": views, "total": total, "limit": limit, "offset": offset,
	})
}
