package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// TrackState 是增量扫描时用来判断「这个文件有没有变」的最小信息。
type TrackState struct {
	ID         int64
	ByteSize   int64
	ModTime    int64
	DurationMS int64
}

// WorkMeta 返回某个作品在扫描时需要的元信息，避免把整个 Work 结构读出来。
func (r *Repo) WorkMeta(ctx context.Context, sourceID int64, relPath string) (id int64, stamp string, trackCount int, found bool, err error) {
	err = r.db.QueryRowContext(ctx,
		`SELECT id, scan_stamp, track_count FROM works WHERE source_id = ? AND rel_path = ?`,
		sourceID, relPath,
	).Scan(&id, &stamp, &trackCount)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", 0, false, nil
	}
	if err != nil {
		return 0, "", 0, false, err
	}
	return id, stamp, trackCount, true, nil
}

func (r *Repo) SetWorkStamp(ctx context.Context, workID int64, stamp string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE works SET scan_stamp = ? WHERE id = ?`, stamp, workID)
	return err
}

func (r *Repo) TrackStates(ctx context.Context, workID int64) (map[string]TrackState, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, file_path, byte_size, source_mtime, duration_ms
		 FROM tracks WHERE work_id = ?`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]TrackState{}
	for rows.Next() {
		var path string
		var st TrackState
		if err := rows.Scan(&st.ID, &path, &st.ByteSize, &st.ModTime, &st.DurationMS); err != nil {
			return nil, err
		}
		out[path] = st
	}
	return out, rows.Err()
}

// SyncTracks 按 file_path 做增量同步：存在的更新、新的插入、消失的删除。
//
// 关键点是「更新」而不是「删了重插」——音轨 id 保持不变，
// listening / bookmarks / read_marks 里对它的引用才不会断。
func (r *Repo) SyncTracks(ctx context.Context, workID int64, tracks []Track) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	existing := map[string]int64{}
	rows, err := tx.QueryContext(ctx, `SELECT id, file_path FROM tracks WHERE work_id = ?`, workID)
	if err != nil {
		return fmt.Errorf("load existing tracks: %w", err)
	}
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			rows.Close()
			return err
		}
		existing[path] = id
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	kept := make(map[string]bool, len(tracks))
	for _, t := range tracks {
		kept[t.FilePath] = true
	}

	// 1) 先删掉已经不存在的文件，腾出它们占着的 ordinal。
	for path, id := range existing {
		if kept[path] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tracks WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete track %q: %w", path, err)
		}
		delete(existing, path)
	}

	// 2) 把剩下的 ordinal 临时挪到负数。
	//    重排时（比如删了第一集，后面的往前移）正数序号会互相撞
	//    UNIQUE(work_id, ordinal)，先挪开再写回。
	if len(existing) > 0 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE tracks SET ordinal = -ordinal WHERE work_id = ?`, workID); err != nil {
			return fmt.Errorf("park ordinals: %w", err)
		}
	}

	// 3) 按 file_path 更新或插入，保持已有行的 id 不变。
	for _, t := range tracks {
		if id, ok := existing[t.FilePath]; ok {
			if _, err := tx.ExecContext(ctx,
				`UPDATE tracks
				 SET ordinal = ?, title = ?, byte_size = ?, duration_ms = ?, source_mtime = ?
				 WHERE id = ?`,
				t.Ordinal, t.Title, t.ByteSize, t.DurationMS, t.SourceMTime, id,
			); err != nil {
				return fmt.Errorf("update track %q: %w", t.FilePath, err)
			}
			continue
		}

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tracks (work_id, ordinal, title, file_path, byte_size, duration_ms, source_mtime)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			workID, t.Ordinal, t.Title, t.FilePath, t.ByteSize, t.DurationMS, t.SourceMTime,
		); err != nil {
			return fmt.Errorf("insert track %q: %w", t.FilePath, err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE works SET
		   track_count = (SELECT COUNT(1) FROM tracks WHERE work_id = ?),
		   total_ms    = (SELECT COALESCE(SUM(duration_ms), 0) FROM tracks WHERE work_id = ?),
		   updated_at  = ?
		 WHERE id = ?`,
		workID, workID, nowISO(), workID,
	); err != nil {
		return fmt.Errorf("update work stats: %w", err)
	}

	return tx.Commit()
}
