package catalog

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrStale 表示客户端提交的 revision 落后于服务端已存的值。
// 典型场景：两个设备同时听同一本书，慢的那个不该覆盖快的。
var ErrStale = errors.New("stale revision")

type Position struct {
	TrackID   *int64
	OffsetMS  int64
	Revision  int64
	Finished  bool
	TouchedAt string
	Device    PlaybackDevice
}

type PlaybackDevice struct {
	Platform   string
	Name       string
	ClientType string
}

func (r *Repo) GetPosition(ctx context.Context, memberID, workID int64) (Position, bool, error) {
	var p Position
	var track sql.NullInt64
	var finished int

	err := r.db.QueryRowContext(ctx,
		`SELECT track_id, offset_ms, revision, finished, touched_at, platform, device_name, client_type
		 FROM listening WHERE member_id = ?1 AND work_id = ?2
 UNION ALL SELECT NULL,0,revision,0,'','','','' FROM book_resets WHERE member_id=?1 AND work_id=?2 LIMIT 1`,
		memberID, workID,
	).Scan(&track, &p.OffsetMS, &p.Revision, &finished, &p.TouchedAt, &p.Device.Platform, &p.Device.Name, &p.Device.ClientType)
	if errors.Is(err, sql.ErrNoRows) {
		return Position{}, false, nil
	}
	if err != nil {
		return Position{}, false, err
	}
	if track.Valid {
		v := track.Int64
		p.TrackID = &v
	}
	p.Finished = finished != 0
	return p, true, nil
}

// SavePosition 乐观并发：只有 expected 不小于已存 revision 才写入，写入后 revision+1。
func (r *Repo) SavePosition(
	ctx context.Context,
	memberID, workID int64,
	trackID *int64,
	offsetMS, expected int64,
	finished bool,
) (Position, error) {
	return r.SavePositionWithDevice(ctx, memberID, workID, trackID, offsetMS, expected, finished, PlaybackDevice{})
}

func (r *Repo) SavePositionWithDevice(
	ctx context.Context, memberID, workID int64, trackID *int64,
	offsetMS, expected int64, finished bool, device PlaybackDevice,
) (Position, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Position{}, err
	}
	defer tx.Rollback()

	var current int64
	err = tx.QueryRowContext(ctx,
		`SELECT revision FROM listening WHERE member_id = ? AND work_id = ?`,
		memberID, workID).Scan(&current)

	timestamp := time.Now().UTC()
	now := timestamp.Format(time.RFC3339)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(revision),0) FROM book_resets WHERE member_id=? AND work_id=?`, memberID, workID).Scan(&current); err != nil {
			return Position{}, err
		}
		if expected < current {
			return Position{}, ErrStale
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO listening (member_id, work_id, track_id, offset_ms, revision, finished, touched_at, platform, device_name, client_type)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			memberID, workID, trackID, offsetMS, current+1, flagInt(finished), now, device.Platform, device.Name, device.ClientType,
		); err != nil {
			return Position{}, err
		}

	case err != nil:
		return Position{}, err

	default:
		if expected < current {
			return Position{}, ErrStale
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE listening
			 SET track_id = ?, offset_ms = ?, revision = ?, finished = ?, touched_at = ?, platform = ?, device_name = ?, client_type = ?
			 WHERE member_id = ? AND work_id = ?`,
			trackID, offsetMS, current+1, flagInt(finished), now, device.Platform, device.Name, device.ClientType, memberID, workID,
		); err != nil {
			return Position{}, err
		}
	}

	if trackID != nil {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO music_history (member_id, track_id, offset_ms, touched_at, platform, device_name, client_type)
			SELECT ?, t.id, ?, ?, ?, ?, ? FROM tracks t JOIN works w ON w.id = t.work_id
			WHERE t.id = ? AND w.id = ? AND w.content_type = 'music'
			ON CONFLICT(member_id, track_id) DO UPDATE SET offset_ms = excluded.offset_ms, touched_at = excluded.touched_at,
				platform = excluded.platform, device_name = excluded.device_name, client_type = excluded.client_type`,
			memberID, offsetMS, timestamp.Format("2006-01-02T15:04:05.000000000Z"), device.Platform, device.Name, device.ClientType, *trackID, workID); err != nil {
			return Position{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Position{}, err
	}

	p, _, err := r.GetPosition(ctx, memberID, workID)
	return p, err
}

func flagInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
