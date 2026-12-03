package catalog

import (
	"context"
	"database/sql"
)

func (r *Repo) FillLocalBook(ctx context.Context, id int64, author, narrator, summary, cover, coverHash string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE works SET
		author=CASE WHEN author='' AND local_metadata_locked&1=0 THEN ? ELSE author END,
		narrator=CASE WHEN narrator='' AND local_metadata_locked&2=0 THEN ? ELSE narrator END,
		summary=CASE WHEN summary='' AND local_metadata_locked&4=0 THEN ? ELSE summary END,
		cover_path=COALESCE(cover_path, NULLIF(?, '')),
		cover_hash=COALESCE(NULLIF(cover_hash, ''), ?) WHERE id=? AND content_type='audiobook'`,
		author, narrator, summary, cover, coverHash, id)
	return err
}

func (r *Repo) SeriesOrder(ctx context.Context, workID int64) (*float64, error) {
	var order sql.NullFloat64
	err := r.db.QueryRowContext(ctx, "SELECT series_order FROM works WHERE id=?", workID).Scan(&order)
	if !order.Valid {
		return nil, err
	}
	return &order.Float64, err
}

func (r *Repo) SetSeriesOrder(ctx context.Context, workID int64, order *float64) error {
	_, err := r.db.ExecContext(ctx, "UPDATE works SET series_order=? WHERE id=?", order, workID)
	return err
}

func (r *Repo) ContinueSeries(ctx context.Context, memberID int64, sourceIDs []int64) ([]Work, error) {
	clause, filter := sourceClause(sourceIDs)
	args := append([]any{memberID}, filter...)
	rows, err := r.db.QueryContext(ctx, `WITH ranked AS (
		SELECT w.id, w.collection_id, p.touched_at,
		ROW_NUMBER() OVER (PARTITION BY w.collection_id ORDER BY w.series_order IS NULL, w.series_order, w.title, w.id) AS seq,
		CASE WHEN p.finished=1 AND t.ordinal=(SELECT MAX(ordinal) FROM tracks WHERE work_id=w.id) THEN 1 ELSE 0 END AS done
		FROM works w LEFT JOIN listening p ON p.work_id=w.id AND p.member_id=?
		LEFT JOIN tracks t ON t.id=p.track_id
		WHERE w.content_type='audiobook' AND w.collection_id IS NOT NULL AND w.track_count>0`+clause+`
	), completed AS (
		SELECT *, ROW_NUMBER() OVER (PARTITION BY collection_id ORDER BY touched_at DESC, seq DESC) AS latest
		FROM ranked WHERE touched_at IS NOT NULL
	), suggestions AS (
		SELECT c.touched_at, (SELECT r.id FROM ranked r WHERE r.collection_id=c.collection_id AND r.seq>c.seq AND r.done=0 ORDER BY r.seq LIMIT 1) AS next_id
		FROM completed c WHERE c.latest=1 AND c.done=1
	) SELECT `+workColumnsAliased+` FROM suggestions s JOIN works w ON w.id=s.next_id ORDER BY s.touched_at DESC LIMIT 12`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Work{}
	for rows.Next() {
		var work Work
		if err := scanAliasedWork(rows, &work); err != nil {
			return nil, err
		}
		out = append(out, work)
	}
	return out, rows.Err()
}
