package catalog

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ErrPlaylistKind 表示条目类型和歌单类型不符：
// 往书单塞音轨、往歌单塞作品，或把有声书的音轨加进歌单。
var ErrPlaylistKind = errors.New("playlist content type mismatch")

type Playlist struct {
	ID          int64
	Title       string
	ContentType string
	ItemCount   int
	CreatedAt   string
	UpdatedAt   string
}

// playlistCountExpr 按歌单类型取条目数：歌单数音轨，书单数作品。
const playlistCountExpr = `CASE p.content_type
	WHEN 'music' THEN (SELECT COUNT(1) FROM playlist_tracks pt WHERE pt.playlist_id = p.id)
	ELSE (SELECT COUNT(1) FROM playlist_items i WHERE i.playlist_id = p.id)
END`

func (r *Repo) ListPlaylists(ctx context.Context, memberID int64, contentType string) ([]Playlist, error) {
	where := ` WHERE p.member_id = ?`
	args := []any{memberID}
	if contentType != "" {
		where += ` AND p.content_type = ?`
		args = append(args, contentType)
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT p.id, p.title, p.content_type, `+playlistCountExpr+`,
		        p.created_at, p.updated_at
		 FROM playlists p`+where+`
		 ORDER BY p.updated_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Playlist{}
	for rows.Next() {
		var p Playlist
		if err := rows.Scan(&p.ID, &p.Title, &p.ContentType, &p.ItemCount,
			&p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		if p.ContentType == "" {
			p.ContentType = ContentAudiobook
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPlaylist 取一张列表并校验归属。
func (r *Repo) GetPlaylist(ctx context.Context, memberID, id int64) (Playlist, error) {
	var p Playlist
	err := r.db.QueryRowContext(ctx,
		`SELECT p.id, p.title, p.content_type, `+playlistCountExpr+`,
		        p.created_at, p.updated_at
		 FROM playlists p
		 WHERE p.id = ? AND p.member_id = ?`, id, memberID,
	).Scan(&p.ID, &p.Title, &p.ContentType, &p.ItemCount, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Playlist{}, ErrNotFound
	}
	if err != nil {
		return Playlist{}, err
	}
	if p.ContentType == "" {
		p.ContentType = ContentAudiobook
	}
	return p, nil
}

func (r *Repo) CreatePlaylist(ctx context.Context, memberID int64, title, contentType string) (Playlist, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Playlist{}, errors.New("playlist title is empty")
	}
	if contentType == "" {
		contentType = ContentAudiobook
	}
	parsed, ok := ParseContentType(contentType)
	if !ok {
		return Playlist{}, errors.New("content_type must be audiobook or music")
	}

	ts := nowISO()
	if parsed == ContentMusic {
		var id int64
		err := r.db.QueryRowContext(ctx, `INSERT INTO playlists (member_id,title,content_type,created_at,updated_at)
            VALUES (?, ?, 'music', ?, ?)
            ON CONFLICT(member_id,title) WHERE content_type='music' DO UPDATE SET title=excluded.title
            RETURNING id`, memberID, title, ts, ts).Scan(&id)
		if err != nil {
			return Playlist{}, err
		}
		return r.GetPlaylist(ctx, memberID, id)
	}
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO playlists (member_id, title, content_type, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)`,
		memberID, title, parsed, ts, ts)
	if err != nil {
		return Playlist{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Playlist{}, err
	}
	return Playlist{ID: id, Title: title, ContentType: parsed, CreatedAt: ts, UpdatedAt: ts}, nil
}

// AppendMusicSongs 接收已按访问权限匹配的歌曲。
func (r *Repo) AppendMusicSongs(ctx context.Context, memberID, id int64, songs []Song) (int, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE playlists SET updated_at=? WHERE id=? AND member_id=? AND content_type='music'`, nowISO(), id, memberID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	var pos int
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(position),0) FROM playlist_tracks WHERE playlist_id=?`, id).Scan(&pos); err != nil {
		return 0, err
	}
	added := 0
	for _, song := range songs {
		res, err := tx.ExecContext(ctx, `INSERT INTO playlist_tracks(playlist_id,track_id,position) VALUES(?,?,?) ON CONFLICT DO NOTHING`, id, song.TrackID, pos+added+1)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		added += int(n)
	}
	return added, tx.Commit()
}

func (r *Repo) RenamePlaylist(ctx context.Context, memberID, id int64, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("playlist title is empty")
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE playlists SET title = ?, updated_at = ? WHERE id = ? AND member_id = ?`,
		title, nowISO(), id, memberID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) DeletePlaylist(ctx context.Context, memberID, id int64) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM playlists WHERE id = ? AND member_id = ?`, id, memberID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ownedPlaylist 校验列表属于该用户，并且类型符合预期。
func (r *Repo) ownedPlaylist(ctx context.Context, memberID, playlistID int64, want string) error {
	var owner int64
	var contentType string
	err := r.db.QueryRowContext(ctx,
		`SELECT member_id, content_type FROM playlists WHERE id = ?`, playlistID,
	).Scan(&owner, &contentType)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if owner != memberID {
		return ErrNotFound
	}
	if contentType == "" {
		contentType = ContentAudiobook
	}
	if contentType != want {
		return ErrPlaylistKind
	}
	return nil
}

func (r *Repo) touchPlaylist(ctx context.Context, playlistID int64) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE playlists SET updated_at = ? WHERE id = ?`, nowISO(), playlistID)
	return err
}

// ---------- 书单：条目是作品 ----------

func (r *Repo) PlaylistWorks(ctx context.Context, memberID, id int64, sourceIDs []int64) ([]Work, error) {
	if err := r.ownedPlaylist(ctx, memberID, id, ContentAudiobook); err != nil {
		return nil, err
	}

	clause, filterArgs := sourceClause(sourceIDs)
	args := append([]any{id}, filterArgs...)

	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workColumnsAliased+`
		 FROM playlist_items i
		 JOIN works w ON w.id = i.work_id
		 WHERE i.playlist_id = ?`+clause+`
		 ORDER BY i.position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Work{}
	for rows.Next() {
		var w Work
		if err := scanAliasedWork(rows, &w); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (r *Repo) AddPlaylistItem(ctx context.Context, memberID, playlistID, workID int64) error {
	if err := r.ownedPlaylist(ctx, memberID, playlistID, ContentAudiobook); err != nil {
		return err
	}

	var next int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position), 0) + 1 FROM playlist_items WHERE playlist_id = ?`,
		playlistID).Scan(&next); err != nil {
		return err
	}

	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO playlist_items (playlist_id, work_id, position) VALUES (?, ?, ?)
		 ON CONFLICT (playlist_id, work_id) DO NOTHING`,
		playlistID, workID, next); err != nil {
		return err
	}

	return r.touchPlaylist(ctx, playlistID)
}

func (r *Repo) RemovePlaylistItem(ctx context.Context, memberID, playlistID, workID int64) error {
	if err := r.ownedPlaylist(ctx, memberID, playlistID, ContentAudiobook); err != nil {
		return err
	}

	if _, err := r.db.ExecContext(ctx,
		`DELETE FROM playlist_items WHERE playlist_id = ? AND work_id = ?`,
		playlistID, workID); err != nil {
		return err
	}
	return r.touchPlaylist(ctx, playlistID)
}

// ---------- 歌单：条目是音轨 ----------

// PlaylistTracks 返回歌单里的歌曲，按列表内顺序排序。
// 复用 Song 结构，字段与 /music/songs 一致。
func (r *Repo) PlaylistTracks(ctx context.Context, memberID, id int64, sourceIDs []int64) ([]Song, error) {
	if err := r.ownedPlaylist(ctx, memberID, id, ContentMusic); err != nil {
		return nil, err
	}

	clause, filterArgs := sourceClause(sourceIDs)
	args := append([]any{id}, filterArgs...)

	rows, err := r.db.QueryContext(ctx,
		`SELECT t.id, t.work_id, t.ordinal, t.title, t.file_path, t.duration_ms, t.byte_size,
		        COALESCE(NULLIF(m.album_title, ''), w.title), COALESCE(NULLIF(m.artist, ''), w.author),
                w.cover_path, COALESCE(m.album_artist, ''), COALESCE(m.album_key, ''), m.cover_path,
                w.cover_hash, COALESCE(m.cover_hash, '')
		 FROM playlist_tracks pt
		 JOIN tracks t ON t.id = pt.track_id
		 JOIN works w  ON w.id = t.work_id
         LEFT JOIN music_metadata m ON m.track_id = t.id
		 WHERE pt.playlist_id = ?`+clause+`
		 ORDER BY pt.position, t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Song{}
	for rows.Next() {
		var s Song
		var cover, songCover sql.NullString
		var albumHash, songHash string
		if err := rows.Scan(&s.TrackID, &s.WorkID, &s.Ordinal, &s.Title, &s.FilePath,
			&s.DurationMS, &s.ByteSize, &s.AlbumTitle, &s.Artist, &cover, &s.AlbumArtist, &s.AlbumKey, &songCover,
			&albumHash, &songHash); err != nil {
			return nil, err
		}
		s.CoverHash = albumHash
		if songCover.Valid {
			s.TrackCover = true
			cover = songCover
			s.CoverHash = songHash
		}
		if cover.Valid {
			s.CoverPath = &cover.String
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *Repo) AddPlaylistTrack(ctx context.Context, memberID, playlistID, trackID int64) error {
	if err := r.ownedPlaylist(ctx, memberID, playlistID, ContentMusic); err != nil {
		return err
	}

	// 只有音乐库的音轨能进歌单。
	var ok int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM tracks t JOIN works w ON w.id = t.work_id
		 WHERE t.id = ? AND w.content_type = 'music'`, trackID).Scan(&ok); err != nil {
		return err
	}
	if ok == 0 {
		return ErrPlaylistKind
	}

	var next int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position), 0) + 1 FROM playlist_tracks WHERE playlist_id = ?`,
		playlistID).Scan(&next); err != nil {
		return err
	}

	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO playlist_tracks (playlist_id, track_id, position) VALUES (?, ?, ?)
		 ON CONFLICT (playlist_id, track_id) DO NOTHING`,
		playlistID, trackID, next); err != nil {
		return err
	}
	return r.touchPlaylist(ctx, playlistID)
}

func (r *Repo) RemovePlaylistTrack(ctx context.Context, memberID, playlistID, trackID int64) error {
	if err := r.ownedPlaylist(ctx, memberID, playlistID, ContentMusic); err != nil {
		return err
	}

	if _, err := r.db.ExecContext(ctx,
		`DELETE FROM playlist_tracks WHERE playlist_id = ? AND track_id = ?`,
		playlistID, trackID); err != nil {
		return err
	}
	return r.touchPlaylist(ctx, playlistID)
}

// ReorderPlaylistTracks 按给定的音轨 id 顺序重排歌单。
// 只调整 position，不要求把所有条目都传上来；没传的保持相对顺序留在末尾前面不会乱。
func (r *Repo) ReorderPlaylistTracks(ctx context.Context, memberID, playlistID int64, trackIDs []int64) error {
	if err := r.ownedPlaylist(ctx, memberID, playlistID, ContentMusic); err != nil {
		return err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for i, trackID := range trackIDs {
		res, err := tx.ExecContext(ctx,
			`UPDATE playlist_tracks SET position = ? WHERE playlist_id = ? AND track_id = ?`,
			i+1, playlistID, trackID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrPlaylistKind
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	return r.touchPlaylist(ctx, playlistID)
}
