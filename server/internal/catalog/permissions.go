package catalog

import (
	"context"
	"database/sql"
	"strings"
)

const shelfProgressColumns = `, COALESCE(l.touched_at, a.touched_at),
	COALESCE(t.ordinal, 0), COALESCE(l.offset_ms, a.offset_ms, 0), COALESCE(l.finished, 0),
	COALESCE((SELECT SUM(p.duration_ms) FROM tracks p WHERE p.work_id = w.id
	AND (p.ordinal < t.ordinal OR (p.ordinal = t.ordinal AND p.id < t.id))), 0),
	(SELECT COUNT(*) FROM tracks ch JOIN read_marks rm ON rm.track_id=ch.id
 WHERE ch.work_id=w.id AND rm.member_id=viewer.member_id)`

const shelfProgressJoin = ` CROSS JOIN (SELECT ? AS member_id) viewer
	LEFT JOIN listening l ON l.work_id = w.id AND l.member_id = viewer.member_id
	LEFT JOIN listening_activity a ON l.work_id IS NULL AND a.member_id = viewer.member_id AND a.event_id = (
		SELECT h.event_id FROM tracks ht JOIN listening_activity h ON h.track_id = ht.id
		WHERE ht.work_id = w.id AND h.member_id = viewer.member_id
 AND NOT EXISTS (SELECT 1 FROM book_resets b WHERE b.member_id=h.member_id AND b.work_id=ht.work_id AND h.started_at<=b.reset_at)
		ORDER BY h.touched_at DESC, h.event_id DESC LIMIT 1)
	LEFT JOIN tracks t ON t.id = COALESCE(l.track_id, a.track_id) AND t.work_id = w.id`

func scanShelfWork(rows *sql.Rows, work *Work, withProgress bool) error {
	if !withProgress {
		return scanAliasedWork(rows, work)
	}
	var stamp sql.NullString
	var progress ShelfProgress
	if err := scanAliasedWork(rows, work, &stamp, &progress.Ordinal, &progress.OffsetMS,
		&progress.Finished, &progress.CompletedMS, &progress.ReadCount); err != nil {
		return err
	}
	progress.ReadComplete = work.TrackCount > 0 && progress.ReadCount >= work.TrackCount
	if stamp.Valid || progress.ReadCount > 0 {
		progress.TouchedAt = stamp.String
		work.ShelfProgress = &progress
	}
	return nil
}

// WorksListOptions 是可选的排序与筛选条件。nil 表示默认顺序。
type WorksListOptions struct {
	// RecentMemberID 非空时按该成员的最近收听时间排序。
	RecentMemberID *int64
	// BookmarkedMember 非空时只返回该成员添加过书签的作品。
	BookmarkedMember *int64
}

// WorksList 是「按媒体源过滤」的作品查询。sourceIDs 为 nil 表示不限制；
// 非 nil 时只返回这些源下的作品（空切片会直接返回空结果）。
// contentType 为空表示不按内容类型筛选。
func (r *Repo) WorksList(ctx context.Context, query string, sourceIDs []int64, contentType string, limit, offset int, opts *WorksListOptions) ([]Work, int, error) {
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

	if contentType != "" {
		if where == "" {
			where = " WHERE "
		} else {
			where += " AND "
		}
		where += "w.content_type = ?"
		args = append(args, contentType)
	}

	if q := strings.TrimSpace(query); q != "" {
		if where == "" {
			where = " WHERE "
		} else {
			where += " AND "
		}
		where += `(` + searchFields(&args, q, "w.title", "w.author", "w.narrator") + `
		   OR EXISTS (SELECT 1 FROM collections c WHERE c.id = w.collection_id AND ` + searchFields(&args, q, "c.title") + `)
		   OR EXISTS (
		     SELECT 1 FROM work_labels wl
		     JOIN labels l ON l.id = wl.label_id
		     WHERE wl.work_id = w.id AND ` + searchFields(&args, q, "l.name") + `
		   ))`
	}

	if opts != nil && opts.BookmarkedMember != nil {
		if where == "" {
			where = " WHERE "
		} else {
			where += " AND "
		}
		where += `EXISTS (SELECT 1 FROM bookmarks b WHERE b.work_id = w.id AND b.member_id = ?)`
		args = append(args, *opts.BookmarkedMember)
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM works w`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	columns, from, order := workColumnsAliased, " FROM works w", "w.id DESC"
	withProgress := opts != nil && opts.RecentMemberID != nil
	if withProgress {
		columns += shelfProgressColumns
		from += shelfProgressJoin
		order = "COALESCE(l.touched_at, a.touched_at) DESC, w.id DESC"
		args = append([]any{*opts.RecentMemberID}, args...)
	}
	args = append(args, limit, offset)
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+columns+from+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []Work{}
	for rows.Next() {
		var w Work
		if err := scanShelfWork(rows, &w, withProgress); err != nil {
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
// 与作品列表一样，受媒体源权限与内容类型约束。
type HistorySummary struct {
	Books      int   `json:"books"`
	Chapters   int   `json:"chapters"`
	PositionMS int64 `json:"position_ms"`
}

func (r *Repo) HistorySummary(ctx context.Context, memberID int64, sourceIDs []int64, contentType string) (HistorySummary, error) {
	var s HistorySummary

	clause, filterArgs := sourceClause(sourceIDs)
	ctClause, ctArgs := contentTypeClause(contentType)
	clause += ctClause
	args := append([]any{memberID}, filterArgs...)
	args = append(args, ctArgs...)

	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1), COALESCE(SUM(l.offset_ms), 0)
		 FROM listening l JOIN works w ON w.id = l.work_id
		 WHERE l.member_id = ?`+clause,
		args...).Scan(&s.Books, &s.PositionMS); err != nil {
		return s, err
	}

	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1)
		 FROM read_marks rm
		 JOIN tracks t ON t.id = rm.track_id
		 JOIN works w  ON w.id = t.work_id
		 WHERE rm.member_id = ?`+clause,
		args...).Scan(&s.Chapters); err != nil {
		return s, err
	}

	return s, nil
}
