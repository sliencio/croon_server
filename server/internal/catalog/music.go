package catalog

import (
	"context"
	"database/sql"
	"strings"
)

// MusicArtist 是按歌手聚合出来的一行。
// 歌手复用 works.author；作者为空的作品归到空名字下，由客户端决定怎么显示。
type MusicArtist struct {
	Name       string
	AlbumCount int
	TrackCount int
	TotalMS    int64
}

// ListMusicArtists 列出音乐库里出现过的歌手及其专辑 / 歌曲数量。
// q 匹配歌手名；sourceIDs 的语义与作品列表一致（nil = 不限制）。
func (r *Repo) ListMusicArtists(ctx context.Context, query string, sourceIDs []int64, limit, offset int) ([]MusicArtist, int, error) {
	base := ` FROM works w LEFT JOIN tracks t ON t.work_id = w.id
	          WHERE w.content_type = 'music'`
	args := []any{}

	clause, filterArgs := sourceClause(sourceIDs)
	base += clause
	args = append(args, filterArgs...)

	if q := strings.TrimSpace(query); q != "" {
		base += ` AND w.author LIKE ?`
		args = append(args, "%"+q+"%")
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT w.author)`+base, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT w.author, COUNT(DISTINCT w.id), COUNT(t.id), COALESCE(SUM(t.duration_ms), 0)`+
			base+`
		 GROUP BY w.author
		 ORDER BY w.author COLLATE NOCASE, w.author
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []MusicArtist{}
	for rows.Next() {
		var a MusicArtist
		if err := rows.Scan(&a.Name, &a.AlbumCount, &a.TrackCount, &a.TotalMS); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// Song 是音乐库里的一首歌，带上它所属专辑的信息。
// 专辑即作品：封面和歌手都归在专辑上。
type Song struct {
	TrackID    int64
	WorkID     int64
	Ordinal    int
	Title      string
	FilePath   string
	DurationMS int64
	ByteSize   int64
	AlbumTitle string
	Artist     string
	CoverPath  *string
}

// SongFilter 是歌曲列表的筛选条件，零值表示不限制。
type SongFilter struct {
	Query   string // 歌曲名 / 专辑名 / 歌手任一命中
	Artist  string // 精确匹配歌手
	AlbumID int64  // 只取某张专辑
}

// ListMusicSongs 分页列出音乐库的歌曲，按专辑名、音轨序号排序。
func (r *Repo) ListMusicSongs(ctx context.Context, f SongFilter, sourceIDs []int64, limit, offset int) ([]Song, int, error) {
	where := ` WHERE w.content_type = 'music'`
	args := []any{}

	clause, filterArgs := sourceClause(sourceIDs)
	where += clause
	args = append(args, filterArgs...)

	if artist := strings.TrimSpace(f.Artist); artist != "" {
		where += ` AND w.author = ?`
		args = append(args, artist)
	}
	if f.AlbumID > 0 {
		where += ` AND w.id = ?`
		args = append(args, f.AlbumID)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		where += ` AND (t.title LIKE ? OR w.title LIKE ? OR w.author LIKE ?)`
		args = append(args, like, like, like)
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM tracks t JOIN works w ON w.id = t.work_id`+where,
		args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT t.id, t.work_id, t.ordinal, t.title, t.file_path, t.duration_ms, t.byte_size,
		        w.title, w.author, w.cover_path
		 FROM tracks t JOIN works w ON w.id = t.work_id`+where+`
		 ORDER BY w.title COLLATE NOCASE, t.ordinal, t.id
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []Song{}
	for rows.Next() {
		var s Song
		var cover sql.NullString
		if err := rows.Scan(&s.TrackID, &s.WorkID, &s.Ordinal, &s.Title, &s.FilePath,
			&s.DurationMS, &s.ByteSize, &s.AlbumTitle, &s.Artist, &cover); err != nil {
			return nil, 0, err
		}
		if cover.Valid {
			s.CoverPath = &cover.String
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}
