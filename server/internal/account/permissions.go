package account

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// AllowedSources 返回该用户被允许访问的媒体源 id。
// 空切片表示不限制——普通用户默认可以看到全部媒体源。
func (r *Repo) AllowedSources(ctx context.Context, id int64) ([]int64, error) {
	var raw string
	err := r.db.QueryRowContext(ctx,
		`SELECT allowed_sources FROM members WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	out := []int64{}
	if raw == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return out, nil // 坏数据按「不限」处理，别把用户锁在门外
	}
	return out, nil
}

func (r *Repo) SetAllowedSources(ctx context.Context, id int64, sources []int64) error {
	if sources == nil {
		sources = []int64{}
	}
	raw, err := json.Marshal(sources)
	if err != nil {
		return err
	}

	res, err := r.db.ExecContext(ctx,
		`UPDATE members SET allowed_sources = ? WHERE id = ?`, string(raw), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
