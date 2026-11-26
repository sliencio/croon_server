package catalog

import (
	"context"
	"database/sql"
	"strings"
)

// WorksList 是「按媒体源过滤」的作品查询。sourceIDs 为 nil 表示不限制；
// 非 nil 时只返回这些源下的作品（空切片会直接返回空结果）。
func (r *Repo) WorksList(ctx context.Context, query string, sourceIDs []int64, limit, offset int) ([]Work, int, error) {
	where := ""
	args := []any{}

	if sourceIDs != nil {
		if len(sourceIDs) == 0 {
			return []Work{}, 0, nil
		}
		placeholders := ""
		for i, id := range sourceIDs {
			if i > 0 {
				placeholders += ", "
			}
			placeholders += "?"
			args = append(args, id)
		}
		where = " WHERE w.source_id IN (" + placeholders + ")"
	}

	if q := strings.TrimSpace(query); q != "" {
		like := "%" + q + "%"
		if where == "" {
			where = " WHERE "
		} else {
			where += " AND "
		}
		where += `(w.title LIKE ? OR w.author LIKE ? OR w.narrator LIKE ?
		   OR EXISTS (
		     SELECT 1 FROM work_labels wl
		     JOIN labels l ON l.id = wl.label_id
		     WHERE wl.work_id = w.id AND l.name LIKE ?
		   ))`
		args = append(args, like, like, like, like)
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM works w`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workColumnsAliased+` FROM works w`+where+` ORDER BY w.id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []Work{}
	for rows.Next() {
		var w Work
		if err := scanAliasedWork(rows, &w); err != nil {
			return nil, 0, err
		}
		out = append(out, w)
	}
	return out, total, rows.Err()
}

// WorkSourceID 返回作品所属的媒体源，用于访问控制。
func (r *Repo) WorkSourceID(ctx context.Context, workID int64) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx,
		`SELECT source_id FROM works WHERE id = ?`, workID).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, ErrNotFound
	}
	return id, err
}

// sourceClause 生成「 AND w.source_id IN (?, ...)」这样的过滤片段。
// ids 为 nil 表示不限制；空切片表示一个都看不到。
func sourceClause(ids []int64) (string, []any) {
	if ids == nil {
		return "", nil
	}
	if len(ids) == 0 {
		return " AND 1 = 0", nil
	}

	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	return " AND w.source_id IN (" + strings.Join(placeholders, ", ") + ")", args
}

// HistorySummary 是「我的历史」页顶部的汇总。
type HistorySummary struct {
	Books      int   `json:"books"`
	Chapters   int   `json:"chapters"`
	PositionMS int64 `json:"position_ms"`
}

func (r *Repo) HistorySummary(ctx context.Context, memberID int64) (HistorySummary, error) {
	var s HistorySummary

	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1), COALESCE(SUM(offset_ms), 0) FROM listening WHERE member_id = ?`,
		memberID).Scan(&s.Books, &s.PositionMS); err != nil {
		return s, err
	}

	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM read_marks WHERE member_id = ?`, memberID).Scan(&s.Chapters); err != nil {
		return s, err
	}

	return s, nil
}
