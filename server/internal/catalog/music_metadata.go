package catalog

import (
	"context"
	"database/sql"
	"errors"
)

type MusicMetadata struct {
	Artist      string  `json:"artist"`
	AlbumTitle  string  `json:"album_title"`
	AlbumArtist string  `json:"album_artist"`
	AlbumKey    string  `json:"album_key"`
	Lyrics      string  `json:"lyrics"`
	CoverPath   *string `json:"cover_path"`
	CoverHash   string  `json:"cover_hash"`
}

func (r *Repo) TrackMusicMetadata(ctx context.Context, id int64) (MusicMetadata, error) {
	var m MusicMetadata
	err := r.db.QueryRowContext(ctx, `SELECT artist, album_title, album_artist, album_key, lyrics, cover_path, cover_hash FROM music_metadata WHERE track_id = ?`, id).
		Scan(&m.Artist, &m.AlbumTitle, &m.AlbumArtist, &m.AlbumKey, &m.Lyrics, &m.CoverPath, &m.CoverHash)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return m, err
}

func (r *Repo) SaveMusicMetadata(ctx context.Context, id int64, m MusicMetadata) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO music_metadata (track_id, artist, album_title, album_artist, album_key, lyrics, cover_path, cover_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(track_id) DO UPDATE SET
		artist = COALESCE(NULLIF(excluded.artist, ''), music_metadata.artist),
		album_title = COALESCE(NULLIF(excluded.album_title, ''), music_metadata.album_title),
		album_artist = CASE WHEN excluded.album_title <> '' THEN excluded.album_artist ELSE music_metadata.album_artist END,
		album_key = COALESCE(NULLIF(excluded.album_key, ''), music_metadata.album_key),
		lyrics = COALESCE(NULLIF(excluded.lyrics, ''), music_metadata.lyrics),
		cover_path = COALESCE(excluded.cover_path, music_metadata.cover_path),
		cover_hash = CASE WHEN excluded.cover_path IS NOT NULL THEN excluded.cover_hash ELSE music_metadata.cover_hash END`,
		id, m.Artist, m.AlbumTitle, m.AlbumArtist, m.AlbumKey, m.Lyrics, m.CoverPath, m.CoverHash)
	return err
}
