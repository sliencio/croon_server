package catalog

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// MusicArtist 是按歌手聚合出来的一行。
// 歌手复用 works.author；作者为空的作品归到空名字下，由客户端决定怎么显示。
type MusicArtist struct {
	Name       string
	AlbumCount int
	TrackCount int
	TotalMS    int64
	AvatarHash string
}

// ListMusicArtists 列出音乐库里出现过的歌手及其专辑 / 歌曲数量。
// q 匹配歌手名；sourceIDs 的语义与作品列表一致（nil = 不限制）。
func (r *Repo) ListMusicArtists(ctx context.Context, query string, sourceIDs []int64, limit, offset int) ([]MusicArtist, int, error) {
	base := ` FROM works w LEFT JOIN tracks t ON t.work_id = w.id LEFT JOIN music_metadata m ON m.track_id = t.id
	          WHERE w.content_type = 'music'`
	args := []any{}

	clause, filterArgs := sourceClause(sourceIDs)
	base += clause
	args = append(args, filterArgs...)

	if q := strings.TrimSpace(query); q != "" {
		base += ` AND COALESCE(NULLIF(m.artist, ''), w.author) LIKE ?`
		args = append(args, "%"+q+"%")
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT COALESCE(NULLIF(m.artist, ''), w.author))`+base, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT COALESCE(NULLIF(m.artist, ''), w.author), COUNT(DISTINCT COALESCE(NULLIF(m.album_key, ''), 'work:' || w.id)), COUNT(t.id), COALESCE(SUM(t.duration_ms), 0),
		        COALESCE((SELECT hash FROM music_artist_avatars WHERE name = COALESCE(NULLIF(m.artist, ''), w.author)), '')`+
			base+`
		 GROUP BY 1
		 ORDER BY 1 COLLATE NOCASE, 1
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []MusicArtist{}
	for rows.Next() {
		var a MusicArtist
		if err := rows.Scan(&a.Name, &a.AlbumCount, &a.TrackCount, &a.TotalMS, &a.AvatarHash); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

type MusicArtistAvatar struct {
	Path, Hash string
	RetryAfter int64
}

func (r *Repo) MusicArtistAvatarHashes(ctx context.Context, names []string) (map[string]string, error) {
	hashes := make(map[string]string, len(names))
	if len(names) == 0 {
		return hashes, nil
	}
	args := make([]any, len(names))
	for i, name := range names {
		args[i] = name
	}
	rows, err := r.db.QueryContext(ctx, `SELECT name, hash FROM music_artist_avatars
		WHERE path <> '' AND name IN (`+strings.Repeat("?,", len(args)-1)+`?)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, hash string
		if err := rows.Scan(&name, &hash); err != nil {
			return nil, err
		}
		hashes[name] = hash
	}
	return hashes, rows.Err()
}

// StoredMusicArtistAvatar reads the shared portrait cache. The HTTP layer
// checks access to the original artist credit before it can use this cache.
func (r *Repo) StoredMusicArtistAvatar(ctx context.Context, name string) (MusicArtistAvatar, error) {
	var avatar MusicArtistAvatar
	err := r.db.QueryRowContext(ctx, `SELECT path, hash, retry_after FROM music_artist_avatars WHERE name = ?`, name).
		Scan(&avatar.Path, &avatar.Hash, &avatar.RetryAfter)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return avatar, err
}

func (r *Repo) MusicArtistAvatar(ctx context.Context, name string, sourceIDs []int64) (MusicArtistAvatar, error) {
	clause, args := sourceClause(sourceIDs)
	var avatar MusicArtistAvatar
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(a.path, ''), COALESCE(a.hash, ''), COALESCE(a.retry_after, 0)
		FROM (SELECT ? AS name) artist LEFT JOIN music_artist_avatars a ON a.name = artist.name
		WHERE EXISTS (
			SELECT 1 FROM works w LEFT JOIN tracks t ON t.work_id = w.id
			LEFT JOIN music_metadata m ON m.track_id = t.id
			WHERE w.content_type = 'music' AND COALESCE(NULLIF(m.artist, ''), w.author) = artist.name`+clause+`
		)`, append([]any{name}, args...)...).Scan(&avatar.Path, &avatar.Hash, &avatar.RetryAfter)
	return avatar, err
}

func (r *Repo) SaveMusicArtistAvatar(ctx context.Context, name, path, hash string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO music_artist_avatars (name, path, hash)
		VALUES (?, ?, ?) ON CONFLICT(name) DO UPDATE SET path = excluded.path, hash = excluded.hash, retry_after = 0`, name, path, hash)
	return err
}

func (r *Repo) DeferMusicArtistAvatarLookup(ctx context.Context, name string, retryAfter int64) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO music_artist_avatars (name, path, hash, retry_after)
		VALUES (?, '', '', ?) ON CONFLICT(name) DO UPDATE SET retry_after = excluded.retry_after
		WHERE music_artist_avatars.path = ''`, name, retryAfter)
	return err
}

// Song 是音乐库里的一首歌，带上它所属专辑的信息。
// 专辑即作品：封面和歌手都归在专辑上。
type Song struct {
	TrackID     int64
	WorkID      int64
	Ordinal     int
	Title       string
	FilePath    string
	DurationMS  int64
	ByteSize    int64
	AlbumTitle  string
	Artist      string
	CoverPath   *string
	CoverHash   string
	AlbumArtist string
	AlbumKey    string
	TrackCover  bool
}

// SongFilter 是歌曲列表的筛选条件，零值表示不限制。
type SongFilter struct {
	Query    string // 歌曲名 / 专辑名 / 歌手任一命中
	Artist   string // 精确匹配歌手
	AlbumID  int64  // 只取原目录下的歌曲
	AlbumKey string // 只取识别出的专辑
}

// ListMusicSongs 分页列出音乐库的歌曲，按专辑名、音轨序号排序。
func (r *Repo) ListMusicSongs(ctx context.Context, f SongFilter, sourceIDs []int64, limit, offset int) ([]Song, int, error) {
	where := ` WHERE w.content_type = 'music'`
	args := []any{}

	clause, filterArgs := sourceClause(sourceIDs)
	where += clause
	args = append(args, filterArgs...)

	if artist := strings.TrimSpace(f.Artist); artist != "" {
		where += ` AND COALESCE(NULLIF(m.artist, ''), w.author) = ?`
		args = append(args, artist)
	}
	if f.AlbumID > 0 {
		where += ` AND w.id = ?`
		args = append(args, f.AlbumID)
	}
	if f.AlbumKey != "" {
		where += " AND m.album_key = ?"
		args = append(args, f.AlbumKey)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		where += ` AND (t.title LIKE ? OR w.title LIKE ? OR COALESCE(NULLIF(m.artist, ''), w.author) LIKE ? OR m.album_title LIKE ?)`
		args = append(args, like, like, like, like)
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM tracks t JOIN works w ON w.id = t.work_id LEFT JOIN music_metadata m ON m.track_id = t.id`+where,
		args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT t.id, t.work_id, t.ordinal, t.title, t.file_path, t.duration_ms, t.byte_size,
		        COALESCE(NULLIF(m.album_title, ''), w.title), COALESCE(NULLIF(m.artist, ''), w.author),
                w.cover_path, COALESCE(m.album_artist, ''), COALESCE(m.album_key, ''), m.cover_path,
                w.cover_hash, COALESCE(m.cover_hash, '')
		 FROM tracks t JOIN works w ON w.id = t.work_id LEFT JOIN music_metadata m ON m.track_id = t.id`+where+`
		 ORDER BY COALESCE(NULLIF(m.album_title, ''), w.title) COLLATE NOCASE, t.ordinal, t.id
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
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
			return nil, 0, err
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
	return out, total, rows.Err()
}
