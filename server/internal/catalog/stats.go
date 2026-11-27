package catalog

import (
	"context"
	"database/sql"
)

type Stats struct {
	Works     int   `json:"works"`
	Tracks    int   `json:"tracks"`
	Sources   int   `json:"sources"`
	Members   int   `json:"members"`
	Favorites int   `json:"favorites"`
	Listening int   `json:"listening"`
	TotalMS   int64 `json:"total_ms"`
	TotalByte int64 `json:"total_bytes"`
	// 按内容类型拆分的数量。works / tracks 仍是全站合计，二者相加即总数。
	AudiobookWorks  int `json:"audiobook_works"`
	MusicAlbums     int `json:"music_albums"`
	MusicTracks     int `json:"music_tracks"`
	AudiobookTracks int `json:"audiobook_tracks"`
}

func (r *Repo) Stats(ctx context.Context) (Stats, error) {
	var s Stats

	queries := []struct {
		dest *int
		sql  string
	}{
		{&s.Works, `SELECT COUNT(1) FROM works`},
		{&s.Tracks, `SELECT COUNT(1) FROM tracks`},
		{&s.Sources, `SELECT COUNT(1) FROM sources`},
		{&s.Members, `SELECT COUNT(1) FROM members`},
		{&s.Favorites, `SELECT COUNT(1) FROM favorites`},
		{&s.Listening, `SELECT COUNT(1) FROM listening`},
		{&s.AudiobookWorks, `SELECT COUNT(1) FROM works WHERE content_type = 'audiobook'`},
		{&s.MusicAlbums, `SELECT COUNT(1) FROM works WHERE content_type = 'music'`},
		{&s.MusicTracks, `SELECT COUNT(1) FROM tracks t JOIN works w ON w.id = t.work_id WHERE w.content_type = 'music'`},
		{&s.AudiobookTracks, `SELECT COUNT(1) FROM tracks t JOIN works w ON w.id = t.work_id WHERE w.content_type = 'audiobook'`},
	}
	for _, q := range queries {
		if err := r.db.QueryRowContext(ctx, q.sql).Scan(q.dest); err != nil {
			return Stats{}, err
		}
	}

	var totalMS, totalByte sql.NullInt64
	if err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(duration_ms), 0), COALESCE(SUM(byte_size), 0) FROM tracks`,
	).Scan(&totalMS, &totalByte); err != nil {
		return Stats{}, err
	}
	s.TotalMS = totalMS.Int64
	s.TotalByte = totalByte.Int64

	return s, nil
}
