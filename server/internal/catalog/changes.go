package catalog

import (
	"context"
	"database/sql"
	"strings"
)

// 变更记录的两种动作。
const (
	ChangeUpsert = "upsert"
	ChangeDelete = "delete"
)

// Change 是媒体库的一次变更。客户端从 /changes?since= 拉取，
// 删除同样有记录，缓存才有依据失效。
type Change struct {
	Seq       int64  `json:"seq"`
	Entity    string `json:"entity"` // work | track
	EntityID  int64  `json:"id"`
	WorkID    int64  `json:"work_id"`
	SourceID  int64  `json:"source_id"`
	Kind      string `json:"kind"` // upsert | delete
	CoverHash string `json:"cover_hash,omitempty"`
	ChangedAt string `json:"changed_at"`
}

// changeKeep 是变更日志保留的条数，超出的旧记录清掉。
// 客户端太久没同步（since 比最老的记录还老）时会拿到 reset，需要全量重来。
const changeKeep = 20000

type changeWriter interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func writeChange(ctx context.Context, db changeWriter, c Change) error {
	_, err := db.ExecContext(ctx,
		`INSERT INTO library_changes (entity, entity_id, work_id, source_id, kind, cover_hash, changed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.Entity, c.EntityID, c.WorkID, c.SourceID, c.Kind, c.CoverHash, nowISO())
	return err
}

// RecordWorkUpsert 记录作品的新增或封面变化。
func (r *Repo) RecordWorkUpsert(ctx context.Context, w Work, hash string) error {
	return writeChange(ctx, r.db, Change{
		Entity: "work", EntityID: w.ID, WorkID: w.ID, SourceID: w.SourceID,
		Kind: ChangeUpsert, CoverHash: hash,
	})
}

// RecordTrackDelete 记录音轨被删。work_id 用于客户端连带清理整本书的缓存。
func (r *Repo) RecordTrackDelete(ctx context.Context, trackID, workID int64) error {
	var sourceID int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT source_id FROM works WHERE id = ?`, workID).Scan(&sourceID); err != nil && err != sql.ErrNoRows {
		return err
	}
	return writeChange(ctx, r.db, Change{
		Entity: "track", EntityID: trackID, WorkID: workID, SourceID: sourceID, Kind: ChangeDelete,
	})
}

// ChangesSince 返回 since 之后的变更，以及客户端下一次应该用的 seq。
// reset 表示 since 太老、记录已经被清掉，客户端应当清空本地缓存全量重来。
func (r *Repo) ChangesSince(ctx context.Context, since int64, sourceIDs []int64, limit int) ([]Change, int64, bool, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}

	var oldest int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(seq), 0) FROM library_changes`).Scan(&oldest); err != nil {
		return nil, since, false, err
	}

	query := `SELECT seq, entity, entity_id, work_id, source_id, kind, cover_hash, changed_at
	          FROM library_changes WHERE seq > ?`
	args := []any{since}
	if sourceIDs != nil {
		if len(sourceIDs) == 0 {
			return []Change{}, since, false, nil
		}
		placeholders := make([]string, len(sourceIDs))
		for i, id := range sourceIDs {
			placeholders[i] = "?"
			args = append(args, id)
		}
		query += " AND source_id IN (" + strings.Join(placeholders, ", ") + ")"
	}
	query += " ORDER BY seq LIMIT ?"
	args = append(args, limit)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, since, false, err
	}
	defer rows.Close()

	out := []Change{}
	next := since
	for rows.Next() {
		var c Change
		if err := rows.Scan(&c.Seq, &c.Entity, &c.EntityID, &c.WorkID, &c.SourceID,
			&c.Kind, &c.CoverHash, &c.ChangedAt); err != nil {
			return nil, since, false, err
		}
		out = append(out, c)
		next = c.Seq
	}
	if err := rows.Err(); err != nil {
		return nil, since, false, err
	}

	reset := since > 0 && oldest > 0 && since < oldest-1
	return out, next, reset, nil
}

// PruneChanges 只保留最近 changeKeep 条记录。
func (r *Repo) PruneChanges(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM library_changes WHERE seq <= (SELECT COALESCE(MAX(seq), 0) - ? FROM library_changes)`,
		changeKeep)
	return err
}
