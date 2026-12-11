package catalog

import "context"

type Stats struct {
	Works        int   `json:"works"`
	Tracks       int   `json:"tracks"`
	Sources      int   `json:"sources"`
	Members      int   `json:"members"`
	Favorites    int   `json:"favorites"`
	Listening    int   `json:"listening"`
	TotalMS      int64 `json:"total_ms"`
	LocalTotalMS int64 `json:"local_total_ms"`
	TotalByte    int64 `json:"total_bytes"`
	// 按内容类型拆分的数量。works / tracks 仍是全站合计，二者相加即总数。
	AudiobookWorks   int `json:"audiobook_works"`
	MusicAlbums      int `json:"music_albums"`
	MusicTracks      int `json:"music_tracks"`
	AudiobookTracks  int `json:"audiobook_tracks"`
	AudiobookSources int `json:"audiobook_sources"`
	MusicSources     int `json:"music_sources"`
	MusicArtists     int `json:"music_artists"`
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
		{&s.MusicAlbums, `SELECT COUNT(DISTINCT COALESCE(NULLIF(m.album_key, ''), 'work:' || w.id))
			FROM works w LEFT JOIN tracks t ON t.work_id = w.id LEFT JOIN music_metadata m ON m.track_id = t.id WHERE w.content_type = 'music'`},
		{&s.MusicTracks, `SELECT COUNT(1) FROM tracks t JOIN works w ON w.id = t.work_id WHERE w.content_type = 'music'`},
		{&s.MusicArtists, `SELECT COUNT(DISTINCT NULLIF(TRIM(COALESCE(NULLIF(m.artist, ''), w.author)), ''))
			FROM works w LEFT JOIN tracks t ON t.work_id = w.id LEFT JOIN music_metadata m ON m.track_id = t.id WHERE w.content_type = 'music'`},
		{&s.AudiobookSources, `SELECT COUNT(1) FROM sources WHERE content_type = 'audiobook'`},
		{&s.MusicSources, `SELECT COUNT(1) FROM sources WHERE content_type = 'music'`},
		{&s.AudiobookTracks, `SELECT COUNT(1) FROM tracks t JOIN works w ON w.id = t.work_id WHERE w.content_type = 'audiobook'`},
	}
	for _, q := range queries {
		if err := r.db.QueryRowContext(ctx, q.sql).Scan(q.dest); err != nil {
			return Stats{}, err
		}
	}

	if err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(t.duration_ms), 0), COALESCE(SUM(t.byte_size), 0),
		        COALESCE(SUM(CASE WHEN s.kind = 'local' AND t.file_path NOT LIKE 'strm:%' THEN t.duration_ms END), 0)
		 FROM tracks t JOIN works w ON w.id = t.work_id JOIN sources s ON s.id = w.source_id`,
	).Scan(&s.TotalMS, &s.TotalByte, &s.LocalTotalMS); err != nil {
		return Stats{}, err
	}

	return s, nil
}
