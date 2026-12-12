package catalog

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"html"
	"regexp"
	"strings"

	"modernc.org/sqlite"
)

var artistCreditSeparator = regexp.MustCompile(`\s+_\s+|\s+&\s+|[＆、]`)

// PrimaryMusicArtist identifies the singer used to group a music credit.
func PrimaryMusicArtist(credit string) string {
	name := strings.TrimSpace(html.UnescapeString(credit))
	parts := artistCreditSeparator.Split(name, 2)
	if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
		return strings.TrimSpace(parts[0])
	}
	return name
}

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("croon_primary_artist", 1,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			credit, _ := args[0].(string)
			return PrimaryMusicArtist(credit), nil
		})
}

const musicArtistCredit = `COALESCE(NULLIF(m.artist, ''), w.author)`
const musicPrimaryArtist = `croon_primary_artist(` + musicArtistCredit + `)`

// MusicArtist 是按首位歌手聚合出来的一行。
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
	clause, args := sourceClause(sourceIDs)
	base := `WITH credits AS MATERIALIZED (
		SELECT ` + musicPrimaryArtist + ` AS name, ` + musicArtistCredit + ` AS credit,
		       COALESCE(NULLIF(m.album_key, ''), 'work:' || w.id) AS album,
		       t.id AS track, t.duration_ms AS duration
		FROM works w LEFT JOIN tracks t ON t.work_id = w.id LEFT JOIN music_metadata m ON m.track_id = t.id
		WHERE w.content_type = 'music'` + clause + `
	)`

	group := ` GROUP BY c.name`
	if q := strings.TrimSpace(query); q != "" {
		group += ` HAVING MAX(c.name LIKE ? OR c.credit LIKE ?) = 1`
		args = append(args, "%"+q+"%", "%"+q+"%")
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		base+` SELECT COUNT(*) FROM (SELECT c.name FROM credits c`+group+`)`, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	rows, err := r.db.QueryContext(ctx,
		base+` SELECT c.name, COUNT(DISTINCT c.album), COUNT(c.track), COALESCE(SUM(c.duration), 0),
		        COALESCE(MAX(NULLIF(primary_avatar.hash, '')), MAX(NULLIF(credit_avatar.hash, '')), '')
		FROM credits c
		LEFT JOIN music_artist_avatars primary_avatar ON primary_avatar.name = c.name AND primary_avatar.path <> ''
		LEFT JOIN music_artist_avatars credit_avatar ON credit_avatar.name = c.credit AND credit_avatar.path <> ''`+group+`
		 ORDER BY c.name COLLATE NOCASE, c.name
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
	args = append([]any{name, name}, args...)
	args = append(args, name, name)
	err := r.db.QueryRowContext(ctx, `WITH credits AS (
			SELECT DISTINCT `+musicArtistCredit+` AS credit FROM works w LEFT JOIN tracks t ON t.work_id = w.id
			LEFT JOIN music_metadata m ON m.track_id = t.id
			WHERE w.content_type = 'music' AND (`+musicArtistCredit+` = ? OR `+musicPrimaryArtist+` = ?)`+clause+`
		)
		SELECT COALESCE(a.path, ''), COALESCE(a.hash, ''), COALESCE(a.retry_after, 0)
		FROM credits c LEFT JOIN music_artist_avatars a ON a.name IN (c.credit, ?)
		ORDER BY COALESCE(a.path <> '', 0) DESC, COALESCE(a.name = ?, 0) DESC, a.hash DESC, a.name
		LIMIT 1`, args...).Scan(&avatar.Path, &avatar.Hash, &avatar.RetryAfter)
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
	Query         string  // 歌曲名 / 专辑名 / 歌手任一命中
	Artist        string  // 精确匹配完整署名
	PrimaryArtist *string // 按首位歌手匹配，空字符串表示未知歌手
	AlbumID       int64   // 只取原目录下的歌曲
	AlbumKey      string  // 只取识别出的专辑
}

// ListMusicSongs 分页列出音乐库的歌曲，按专辑名、音轨序号排序。
func (r *Repo) ListMusicSongs(ctx context.Context, f SongFilter, sourceIDs []int64, limit, offset int) ([]Song, int, error) {
	where := ` WHERE w.content_type = 'music'`
	args := []any{}

	clause, filterArgs := sourceClause(sourceIDs)
	where += clause
	args = append(args, filterArgs...)

	if f.PrimaryArtist != nil {
		where += ` AND ` + musicPrimaryArtist + ` = ?`
		args = append(args, strings.TrimSpace(*f.PrimaryArtist))
	} else if artist := strings.TrimSpace(f.Artist); artist != "" {
		where += ` AND ` + musicArtistCredit + ` = ?`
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
