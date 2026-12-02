package catalog

import (
	"context"
	"strings"
	"unicode"
)

// WorksInCollection 列出某个系列下的作品。
func (r *Repo) WorksInCollection(ctx context.Context, collectionID int64, sourceIDs []int64, contentType string, limit, offset int, memberID int64) ([]Work, int, error) {
	clause, filterArgs := sourceClause(sourceIDs)
	ctClause, ctArgs := contentTypeClause(contentType)
	clause += ctClause
	filterArgs = append(filterArgs, ctArgs...)

	countArgs := append([]any{collectionID}, filterArgs...)
	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM works w WHERE w.collection_id = ?`+clause,
		countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args := append([]any{memberID, collectionID}, filterArgs...)
	args = append(args, limit, offset)

	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workColumnsAliased+shelfProgressColumns+`
		 FROM works w`+shelfProgressJoin+`
		 WHERE w.collection_id = ?`+clause+`
		 ORDER BY w.series_order IS NULL, w.series_order, w.title, w.id
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []Work{}
	for rows.Next() {
		var w Work
		if err := scanShelfWork(rows, &w, true); err != nil {
			return nil, 0, err
		}
		out = append(out, w)
	}
	return out, total, rows.Err()
}

// seriesCutRune 判断这个字符是否通常标志着「分卷编号」或「副标题」的开始。
func seriesCutRune(r rune) bool {
	switch r {
	case '第', '卷', '册', '部', '之', '：', ':', '（', '(', '【', '[', '·', '｜', '|', '　':
		return true
	}
	return unicode.IsDigit(r)
}

// guessSeriesBase 从书名里猜系列名。
//
//	盗墓笔记1之七星鲁王宫 - 周建龙  → 盗墓笔记
//	盗墓笔记2之秦岭神树            → 盗墓笔记
//	鬼吹灯之精绝古城               → 鬼吹灯
//	三体（全三册）                 → 三体
//	大奉打更人 - 头陀渊            → 大奉打更人
//	第1部 开端                     → ""（开头就是编号，没有书名可提取）
func guessSeriesBase(title string) string {
	title = strings.TrimSpace(title)

	// 「书名 - 演播者」这种写法，先把演播者部分去掉。
	if idx := strings.LastIndex(title, " - "); idx > 0 {
		title = strings.TrimSpace(title[:idx])
	}

	cut := len(title)
	for i, r := range title {
		if seriesCutRune(r) {
			cut = i
			break
		}
	}

	base := strings.TrimSpace(title[:cut])
	base = strings.TrimRight(base, "-_ ·、,，.。")

	if len([]rune(base)) >= 2 {
		return base
	}
	return ""
}

// AutoGroupSeries 按书名前缀把没有系列的作品归到一起。
// 只有同名前缀下至少 2 部作品时才会建系列，避免每本书都变成一个系列。
func (r *Repo) AutoGroupSeries(ctx context.Context) (createdCollections int, assignedWorks int, err error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, title FROM works WHERE collection_id IS NULL AND content_type = 'audiobook'`)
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
	existing := map[string]bool{}
	rows, err = r.db.QueryContext(ctx, `SELECT title FROM collections`)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			rows.Close()
			return 0, 0, err
		}
		existing[title] = true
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
		if !existing[base] {
			if len(ids) < 2 {
				continue
			}
			res, err := tx.ExecContext(ctx,
				`INSERT INTO collections (title) VALUES (?) ON CONFLICT(title) DO NOTHING`, base)
			if err != nil {
				return 0, 0, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return 0, 0, err
			}
			createdCollections += int(n)
		}

		for _, workID := range ids {
			res, err := tx.ExecContext(ctx,
				`UPDATE works SET collection_id = collections.id, updated_at = ?
				 FROM collections WHERE works.id = ? AND works.collection_id IS NULL
				 AND works.content_type = 'audiobook' AND collections.title = ?`,
				nowISO(), workID, base)
			if err != nil {
				return 0, 0, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return 0, 0, err
			}
			assignedWorks += int(n)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return createdCollections, assignedWorks, nil
}
