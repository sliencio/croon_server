package catalog

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Bookmark struct {
	ID        int64
	WorkID    int64
	TrackID   *int64
	OffsetMS  int64
	Note      string
	CreatedAt string
}

func (r *Repo) CreateBookmark(ctx context.Context, memberID, workID int64, trackID *int64, offsetMS int64, note string) (Bookmark, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO bookmarks (member_id, work_id, track_id, offset_ms, note, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		memberID, workID, trackID, offsetMS, note, nowISO())
	if err != nil {
		return Bookmark{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Bookmark{}, err
	}
	return Bookmark{ID: id, WorkID: workID, TrackID: trackID, OffsetMS: offsetMS, Note: note, CreatedAt: nowISO()}, nil
}

func (r *Repo) ListBookmarks(ctx context.Context, memberID, workID int64) ([]Bookmark, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, work_id, track_id, offset_ms, note, created_at
		 FROM bookmarks
		 WHERE member_id = ? AND work_id = ?
		 ORDER BY created_at DESC`, memberID, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Bookmark{}
	for rows.Next() {
		var b Bookmark
		var track sql.NullInt64
		if err := rows.Scan(&b.ID, &b.WorkID, &track, &b.OffsetMS, &b.Note, &b.CreatedAt); err != nil {
			return nil, err
		}
		if track.Valid {
			v := track.Int64
			b.TrackID = &v
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// UpdateBookmark 只更新备注，位置与作品保持不变。
func (r *Repo) UpdateBookmark(ctx context.Context, memberID, id int64, note string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE bookmarks SET note = ? WHERE id = ? AND member_id = ?`, note, id, memberID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteBookmark 带 member_id 条件，确保只能删自己的。
func (r *Repo) DeleteBookmark(ctx context.Context, memberID, id int64) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM bookmarks WHERE id = ? AND member_id = ?`, id, memberID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- 已读标记 ----------

func (r *Repo) SetRead(ctx context.Context, memberID, trackID int64, read bool) error {
	if read {
		_, err := r.db.ExecContext(ctx,
			`INSERT INTO read_marks (member_id, track_id, read_at) VALUES (?, ?, ?)
			 ON CONFLICT (member_id, track_id) DO NOTHING`,
			memberID, trackID, nowISO())
		return err
	}
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM read_marks WHERE member_id = ? AND track_id = ?`, memberID, trackID)
	return err
}

// ListReadTracks 返回该作品下当前用户标记为已读的音轨 id。
func (r *Repo) ListReadTracks(ctx context.Context, memberID, workID int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT rm.track_id
		 FROM read_marks rm
		 JOIN tracks t ON t.id = rm.track_id
		 WHERE rm.member_id = ? AND t.work_id = ?
		 ORDER BY t.ordinal`, memberID, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

var errNoTrack = errors.New("track not found")

func (r *Repo) SetBookRead(ctx context.Context, memberID, workID int64, read bool) (int64, error) {
	if read {
		_, err := r.db.ExecContext(ctx, `INSERT INTO read_marks(member_id,track_id,read_at)
 SELECT ?,id,? FROM tracks WHERE work_id=? ON CONFLICT(member_id,track_id) DO NOTHING`, memberID, nowISO(), workID)
		return 0, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// 保留累计时长，隔离重置前的历史和延迟提交的播放位置。
	var revision int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO book_resets(member_id,work_id,reset_at,revision)
 VALUES (?,?,?,1+COALESCE((SELECT revision FROM listening WHERE member_id=? AND work_id=?),0))
 ON CONFLICT(member_id,work_id) DO UPDATE SET reset_at=excluded.reset_at,
 revision=MAX(book_resets.revision+1,excluded.revision) RETURNING revision`, memberID, workID, time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z"), memberID, workID).Scan(&revision); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM listening WHERE member_id=? AND work_id=?`, memberID, workID); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM read_marks WHERE member_id=? AND track_id IN (SELECT id FROM tracks WHERE work_id=?)`, memberID, workID); err != nil {
		return 0, err
	}
	return revision, tx.Commit()
}
