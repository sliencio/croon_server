package catalog

import (
	"context"
	"database/sql"
)

// workColumnsAliased 与 workColumns 同序，用于 JOIN 场景。
const workColumnsAliased = `w.id, w.source_id, w.rel_path, w.title, w.author, w.narrator,
                            w.summary, w.content_type, w.cover_path, w.cover_hash, w.accent, w.collection_id,
                            w.metadata_locked, w.track_count, w.total_ms`

func scanAliasedWork(rows *sql.Rows, dest *Work, tail ...any) error {
	var cover, accent sql.NullString
	var collection sql.NullInt64
	targets := []any{
		&dest.ID, &dest.SourceID, &dest.RelPath, &dest.Title, &dest.Author, &dest.Narrator,
		&dest.Summary, &dest.ContentType, &cover, &dest.CoverHash, &accent, &collection,
		&dest.MetadataLocked, &dest.TrackCount, &dest.TotalMS,
	}
	targets = append(targets, tail...)
	if err := rows.Scan(targets...); err != nil {
		return err
	}
	if dest.ContentType == "" {
		dest.ContentType = ContentAudiobook
	}
	if cover.Valid {
		dest.CoverPath = &cover.String
	}
	if accent.Valid {
		dest.Accent = &accent.String
	}
	if collection.Valid {
		v := collection.Int64
		dest.CollectionID = &v
	}
	return nil
}

type Favored struct {
	Work  Work
	FavAt string
}

func (r *Repo) AddFavorite(ctx context.Context, memberID, workID int64) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO favorites (member_id, work_id, created_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT (member_id, work_id) DO NOTHING`,
		memberID, workID, nowISO())
	return err
}

func (r *Repo) RemoveFavorite(ctx context.Context, memberID, workID int64) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM favorites WHERE member_id = ? AND work_id = ?`,
		memberID, workID)
	return err
}

func (r *Repo) IsFavorite(ctx context.Context, memberID, workID int64) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM favorites WHERE member_id = ? AND work_id = ?`,
		memberID, workID).Scan(&n)
	return n > 0, err
}

func (r *Repo) ListFavorites(ctx context.Context, memberID int64, sourceIDs []int64, contentType string, limit, offset int) ([]Favored, int, error) {
	clause, filterArgs := sourceClause(sourceIDs)
	ctClause, ctArgs := contentTypeClause(contentType)
	clause += ctClause
	filterArgs = append(filterArgs, ctArgs...)

	countArgs := append([]any{memberID}, filterArgs...)
	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1)
		 FROM favorites f JOIN works w ON w.id = f.work_id
		 WHERE f.member_id = ?`+clause, countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args := append([]any{memberID}, filterArgs...)
	args = append(args, limit, offset)

	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workColumnsAliased+`, f.created_at
		 FROM favorites f
		 JOIN works w ON w.id = f.work_id
		 WHERE f.member_id = ?`+clause+`
		 ORDER BY f.created_at DESC
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []Favored{}
	for rows.Next() {
		var fav Favored
		if err := scanAliasedWork(rows, &fav.Work, &fav.FavAt); err != nil {
			return nil, 0, err
		}
		out = append(out, fav)
	}
	return out, total, rows.Err()
}

type Recent struct {
	Work           Work
	Position       Position
	Song           *Song
	ChapterOrdinal int
}

func (r *Repo) ListRecent(ctx context.Context, memberID int64, sourceIDs []int64, contentType string, limit, offset int, trackID ...int64) ([]Recent, int, error) {
	if contentType == ContentMusic {
		return r.listRecentMusic(ctx, memberID, sourceIDs, limit, offset, trackID...)
	}
	clause, filterArgs := sourceClause(sourceIDs)
	ctClause, ctArgs := contentTypeClause(contentType)
	clause += ctClause
	filterArgs = append(filterArgs, ctArgs...)

	countArgs := append([]any{memberID}, filterArgs...)
	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1)
		 FROM listening l JOIN works w ON w.id = l.work_id
		 WHERE l.member_id = ?`+clause, countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args := append([]any{memberID}, filterArgs...)
	args = append(args, limit, offset)

	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workColumnsAliased+`,
		        l.track_id, l.offset_ms, l.revision, l.finished, l.touched_at, l.platform, l.device_name, l.client_type,
		        COALESCE(t.ordinal, 0)
		 FROM listening l
		 JOIN works w ON w.id = l.work_id
		 LEFT JOIN tracks t ON t.id = l.track_id AND t.work_id = w.id AND w.content_type = 'audiobook'
		 WHERE l.member_id = ?`+clause+`
		 ORDER BY l.touched_at DESC
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []Recent{}
	for rows.Next() {
		var item Recent
		var track sql.NullInt64
		var finished int

		if err := scanAliasedWork(rows, &item.Work,
			&track, &item.Position.OffsetMS, &item.Position.Revision,
			&finished, &item.Position.TouchedAt, &item.Position.Device.Platform, &item.Position.Device.Name, &item.Position.Device.ClientType, &item.ChapterOrdinal); err != nil {
			return nil, 0, err
		}
		if track.Valid {
			v := track.Int64
			item.Position.TrackID = &v
		}
		item.Position.Finished = finished != 0
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (r *Repo) ClearRecent(ctx context.Context, memberID int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM listening WHERE member_id = ?`, memberID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM music_history WHERE member_id = ?`, memberID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM listening_activity WHERE member_id = ?`, memberID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repo) listRecentMusic(ctx context.Context, memberID int64, sourceIDs []int64, limit, offset int, trackID ...int64) ([]Recent, int, error) {
	clause, sourceArgs := sourceClause(sourceIDs)
	base := ` FROM music_history h JOIN tracks t ON t.id = h.track_id JOIN works w ON w.id = t.work_id
		LEFT JOIN music_metadata m ON m.track_id = t.id WHERE h.member_id = ? AND w.content_type = 'music'` + clause
	args := append([]any{memberID}, sourceArgs...)
	if len(trackID) > 0 && trackID[0] > 0 {
		base += " AND h.track_id = ?"
		args = append(args, trackID[0])
	}
	var total int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(1)"+base, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+workColumnsAliased+`,
		h.offset_ms, h.touched_at, h.platform, h.device_name, h.client_type, t.id, t.ordinal, t.title, t.file_path, t.duration_ms, t.byte_size,
		COALESCE(NULLIF(m.album_title, ''), w.title), COALESCE(NULLIF(m.artist, ''), w.author),
		COALESCE(m.album_artist, ''), COALESCE(m.album_key, ''), m.cover_path, w.cover_hash, COALESCE(m.cover_hash, '')`+base+
		` ORDER BY h.touched_at DESC, t.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Recent{}
	for rows.Next() {
		var row Recent
		var song Song
		var cover sql.NullString
		var albumHash, songHash string
		if err := scanAliasedWork(rows, &row.Work, &row.Position.OffsetMS, &row.Position.TouchedAt,
			&row.Position.Device.Platform, &row.Position.Device.Name, &row.Position.Device.ClientType,
			&song.TrackID, &song.Ordinal, &song.Title, &song.FilePath, &song.DurationMS, &song.ByteSize,
			&song.AlbumTitle, &song.Artist, &song.AlbumArtist, &song.AlbumKey, &cover,
			&albumHash, &songHash); err != nil {
			return nil, 0, err
		}
		song.WorkID = row.Work.ID
		song.CoverPath = row.Work.CoverPath
		song.CoverHash = albumHash
		if cover.Valid {
			song.TrackCover = true
			song.CoverPath = &cover.String
			song.CoverHash = songHash
		}
		row.Song = &song
		row.Position.TrackID = &song.TrackID
		out = append(out, row)
	}
	return out, total, rows.Err()
}
