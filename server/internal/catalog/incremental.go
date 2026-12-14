package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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

// existingTrack 是同步时需要的旧行快照。
type existingTrack struct {
	id         int64
	size       int64
	modTime    int64
	probeState int
}

// SyncTracks 按 file_path 做增量同步：存在的更新、新的插入、消失的删除。
//
// 关键点是「更新」而不是「删了重插」——音轨 id 保持不变，
// listening / bookmarks / read_marks 里对它的引用才不会断。
//
// 大小或 mtime 变了的文件会把 probe_state 重置为待探测，时长清零，
// 由后台任务重新算。
func (r *Repo) SyncTracks(ctx context.Context, workID int64, tracks []Track) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	existing := map[string]existingTrack{}
	var sourceID int64
	var contentType string
	var autoScrape bool
	if err := tx.QueryRowContext(ctx, `SELECT source_id, content_type, EXISTS(
			SELECT 1 FROM maintenance_jobs
			WHERE key = 'scan:' || works.source_id AND interval_minutes > 0 AND auto_scrape = 1
		) FROM works WHERE id = ?`, workID).Scan(&sourceID, &contentType, &autoScrape); err != nil {
		return fmt.Errorf("load work source: %w", err)
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT id, file_path, byte_size, source_mtime, probe_state
		 FROM tracks WHERE work_id = ?`, workID)
	if err != nil {
		return fmt.Errorf("load existing tracks: %w", err)
	}
	for rows.Next() {
		var path string
		var ex existingTrack
		if err := rows.Scan(&ex.id, &path, &ex.size, &ex.modTime, &ex.probeState); err != nil {
			rows.Close()
			return err
		}
		existing[path] = ex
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
	for path, ex := range existing {
		if kept[path] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tracks WHERE id = ?`, ex.id); err != nil {
			return fmt.Errorf("delete track %q: %w", path, err)
		}
		if err := writeChange(ctx, tx, Change{
			Entity: "track", EntityID: ex.id, WorkID: workID, SourceID: sourceID, Kind: ChangeDelete,
		}); err != nil {
			return fmt.Errorf("record track delete %q: %w", path, err)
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

	// 新增和替换才进入待刮削队列，章节重排与删除不触发刮削。
	queuedBook := false
	changed := func(id int64) error {
		if autoScrape && !queuedBook {
			var track any
			if contentType == ContentMusic {
				track = id
			} else {
				queuedBook = true
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO pending_scrapes(work_id,track_id) VALUES(?,?)`, workID, track); err != nil {
				return err
			}
		}
		return writeChange(ctx, tx, Change{Entity: "track", EntityID: id, WorkID: workID, SourceID: sourceID, Kind: ChangeUpsert})
	}
	// 3) 按 file_path 更新或插入，保持已有行的 id 不变。
	for _, t := range tracks {
		state := ProbePending
		if unprobeable(t.FilePath) {
			state = ProbeSkipped
		}

		ex, exists := existing[t.FilePath]
		if !exists {
			res, err := tx.ExecContext(ctx,
				`INSERT INTO tracks (work_id, ordinal, title, file_path, byte_size, duration_ms, source_mtime, probe_state)
				 VALUES (?, ?, ?, ?, ?, 0, ?, ?)`,
				workID, t.Ordinal, t.Title, t.FilePath, t.ByteSize, t.SourceMTime, state,
			)
			if err != nil {
				return fmt.Errorf("insert track %q: %w", t.FilePath, err)
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if err := changed(id); err != nil {
				return fmt.Errorf("record track %q: %w", t.FilePath, err)
			}
			continue
		}

		// 老版本远程条目没有修改时间。首次获取时只补基准，不把整库当作替换。
		remoteBaseline := strings.HasPrefix(t.FilePath, remotePrefix) && (ex.modTime == 0 || t.SourceMTime == 0)
		if ex.size == t.ByteSize && (ex.modTime == t.SourceMTime || remoteBaseline) {
			// 文件没动：只更新展示字段，时长和探测状态原样保留。
			if _, err := tx.ExecContext(ctx,
				`UPDATE tracks SET ordinal = ?, title = ?, source_mtime = COALESCE(NULLIF(?,0),source_mtime) WHERE id = ?`,
				t.Ordinal, t.Title, t.SourceMTime, ex.id,
			); err != nil {
				return fmt.Errorf("update track %q: %w", t.FilePath, err)
			}
			continue
		}

		// 文件变了：时长作废，重新排队探测。
		if _, err := tx.ExecContext(ctx,
			`UPDATE tracks
			 SET ordinal = ?, title = ?, byte_size = ?, source_mtime = ?,
			     duration_ms = 0, probe_state = ?
			 WHERE id = ?`,
			t.Ordinal, t.Title, t.ByteSize, t.SourceMTime, state, ex.id,
		); err != nil {
			return fmt.Errorf("update track %q: %w", t.FilePath, err)
		}
		// 音频文件被替换过，客户端缓存的这一条也应该重新取。
		if err := changed(ex.id); err != nil {
			return fmt.Errorf("record track %q: %w", t.FilePath, err)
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

// DeleteStaleWorks 删掉本次扫描没有产出、但库里还留着的作品。
// 典型场景：切换分组方式（按目录 → 按书），原来的分卷作品要一并清掉；
// 或者整个目录被移除了。
func (r *Repo) DeleteStaleWorks(ctx context.Context, sourceID int64, keep []string) error {
	keepSet := make(map[string]bool, len(keep))
	for _, k := range keep {
		keepSet[k] = true
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT id, rel_path, cover_hash FROM works WHERE source_id = ?`, sourceID)
	if err != nil {
		return err
	}

	type staleWork struct {
		id   int64
		hash string
	}
	var stale []staleWork
	for rows.Next() {
		var rel string
		var item staleWork
		if err := rows.Scan(&item.id, &rel, &item.hash); err != nil {
			rows.Close()
			return err
		}
		if !keepSet[rel] {
			stale = append(stale, item)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, item := range stale {
		if _, err := r.db.ExecContext(ctx,
			`DELETE FROM works WHERE id = ?`, item.id); err != nil {
			return fmt.Errorf("delete stale work %d: %w", item.id, err)
		}
		if err := writeChange(ctx, r.db, Change{
			Entity: "work", EntityID: item.id, WorkID: item.id, SourceID: sourceID,
			Kind: ChangeDelete, CoverHash: item.hash,
		}); err != nil {
			return fmt.Errorf("record stale work %d: %w", item.id, err)
		}
	}
	return nil
}

// unprobeable 判断这类音轨是否根本没法本地探测时长。
func unprobeable(filePath string) bool {
	return strings.HasPrefix(filePath, remotePrefix) || strings.HasPrefix(filePath, strmPrefix)
}

const (
	remotePrefix = "dav:"
	strmPrefix   = "strm:"
)
