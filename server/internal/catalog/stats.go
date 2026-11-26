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
