package catalog

import (
	"context"
	"database/sql"
	"strings"
	"unicode"
)

// WorksInCollection 列出某个系列下的作品。
func (r *Repo) WorksInCollection(ctx context.Context, collectionID int64, limit, offset int) ([]Work, int, error) {
	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM works WHERE collection_id = ?`, collectionID).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workColumnsAliased+`
		 FROM works w
		 WHERE w.collection_id = ?
		 ORDER BY w.title, w.id
		 LIMIT ? OFFSET ?`, collectionID, limit, offset)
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

// guessSeriesBase 从书名里猜系列名：取第一个数字或「第/卷/册/部」之前的部分。
//
//	盗墓笔记1之七星鲁王宫   → 盗墓笔记
//	盗墓笔记2之秦岭神树     → 盗墓笔记
//	大奉打更人 - 头陀渊     → ""（没有分卷标记，不参与归组）
func guessSeriesBase(title string) string {
	title = strings.TrimSpace(title)

	for i, r := range title {
		if unicode.IsDigit(r) || r == '第' || r == '卷' || r == '册' || r == '部' {
			base := strings.TrimSpace(title[:i])
			base = strings.TrimRight(base, "-_ ·:：、")
			if len([]rune(base)) >= 2 {
				return base
			}
			return ""
		}
	}
	return ""
}

// AutoGroupSeries 按书名前缀把没有系列的作品归到一起。
// 只有同名前缀下至少 2 部作品时才会建系列，避免每本书都变成一个系列。
func (r *Repo) AutoGroupSeries(ctx context.Context) (createdCollections int, assignedWorks int, err error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, title FROM works WHERE collection_id IS NULL`)
	if err != nil {
		return 0, 0, err
	}

	groups := map[string][]int64{}
	for rows.Next() {
		var id int64
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			rows.Close()
			return 0, 0, err
		}
		if base := guessSeriesBase(title); base != "" {
			groups[base] = append(groups[base], id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	for base, ids := range groups {
		if len(ids) < 2 {
			continue
		}

		var collectionID int64
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM collections WHERE title = ?`, base).Scan(&collectionID)
		switch {
		case err == sql.ErrNoRows:
			res, insErr := tx.ExecContext(ctx,
				`INSERT INTO collections (title) VALUES (?)`, base)
			if insErr != nil {
				return 0, 0, insErr
			}
			collectionID, _ = res.LastInsertId()
			createdCollections++
		case err != nil:
			return 0, 0, err
		}

		for _, workID := range ids {
			if _, err := tx.ExecContext(ctx,
				`UPDATE works SET collection_id = ?, updated_at = ? WHERE id = ?`,
				collectionID, nowISO(), workID); err != nil {
				return 0, 0, err
			}
			assignedWorks++
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return createdCollections, assignedWorks, nil
}
