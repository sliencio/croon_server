package catalog

import (
	"context"
	"fmt"
)

// ProbeRef 指向一条还没探测过时长的音轨。
type ProbeRef struct {
	TrackID  int64
	WorkID   int64
	FilePath string
}

// 探测状态取值。
const (
	ProbePending  = 0 // 还没探测过
	ProbeDone     = 1 // 探测成功
	ProbeSkipped  = 2 // 不需要探测（.strm 指针、WebDAV 远程、或探测失败）
)

// TracksMissingDuration 取一批待探测的音轨。
// 只取 probe_state = 0，失败过的不会反复重试，避免后台任务空转。
func (r *Repo) TracksMissingDuration(ctx context.Context, limit int) ([]ProbeRef, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, work_id, file_path FROM tracks WHERE probe_state = 0 LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProbeRef{}
	for rows.Next() {
		var ref ProbeRef
		if err := rows.Scan(&ref.TrackID, &ref.WorkID, &ref.FilePath); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// CountPendingProbes 返回还有多少音轨等着探测时长。
func (r *Repo) CountPendingProbes(ctx context.Context) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM tracks WHERE probe_state = 0`).Scan(&n)
	return n, err
}

func (r *Repo) SetProbeResult(ctx context.Context, trackID, durationMS int64, state int) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE tracks SET duration_ms = ?, probe_state = ? WHERE id = ?`,
		durationMS, state, trackID)
	return err
}

// RecomputeWorkStats 重算作品的音轨数与总时长。
func (r *Repo) RecomputeWorkStats(ctx context.Context, workID int64) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE works SET
		   track_count = (SELECT COUNT(1) FROM tracks WHERE work_id = ?),
		   total_ms    = (SELECT COALESCE(SUM(duration_ms), 0) FROM tracks WHERE work_id = ?),
		   updated_at  = ?
		 WHERE id = ?`,
		workID, workID, nowISO(), workID)
	if err != nil {
		return fmt.Errorf("recompute work stats: %w", err)
	}
	return nil
}
