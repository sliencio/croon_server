package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ---------- 媒体源维护 ----------

// SourceUpdate 是部分更新：nil 表示这一项不动。
type SourceUpdate struct {
	Title       *string
	RootPath    *string
	Config      *string
	Layout      *string
	Enabled     *bool
	ContentType *string
}

func (r *Repo) UpdateSource(ctx context.Context, id int64, u SourceUpdate) (Source, error) {
	var sets []string
	var args []any

	// 音乐源必须按目录切专辑；只改 layout 也要拦住。
	if u.Layout != nil || u.ContentType != nil {
		var curType, curLayout string
		err := r.db.QueryRowContext(ctx,
			`SELECT content_type, layout FROM sources WHERE id = ?`, id).Scan(&curType, &curLayout)
		if errors.Is(err, sql.ErrNoRows) {
			return Source{}, ErrNotFound
		}
		if err != nil {
			return Source{}, err
		}
		effectiveType := curType
		if u.ContentType != nil {
			parsed, ok := ParseContentType(*u.ContentType)
			if !ok {
				return Source{}, errors.New("content_type must be audiobook or music")
			}
			effectiveType = parsed
		}
		effectiveLayout := curLayout
		if u.Layout != nil {
			effectiveLayout = *u.Layout
		}
		if effectiveType == ContentMusic && effectiveLayout != "dir" {
			if u.Layout != nil && *u.Layout != "dir" {
				return Source{}, errors.New("music sources require layout dir")
			}
			// 没显式给 layout 时自动切到 dir：音乐本来就按目录分专辑。
			if u.Layout == nil && curLayout != "dir" {
				sets = append(sets, "layout = ?")
				args = append(args, "dir")
			}
		}
	}

	if u.Title != nil {
		title := strings.TrimSpace(*u.Title)
		if title == "" {
			return Source{}, errors.New("title must not be empty")
		}
		sets = append(sets, "title = ?")
		args = append(args, title)
	}
	if u.RootPath != nil {
		root := strings.TrimSpace(*u.RootPath)
		if root == "" {
			return Source{}, errors.New("root_path must not be empty")
		}
		sets = append(sets, "root_path = ?")
		args = append(args, root)
	}
	if u.Config != nil {
		sets = append(sets, "config = ?")
		args = append(args, *u.Config)
	}
	if u.Layout != nil {
		layout := *u.Layout
		if layout != "dir" && layout != "book" {
			return Source{}, errors.New("layout must be dir or book")
		}
		sets = append(sets, "layout = ?")
		args = append(args, layout)
	}
	if u.Enabled != nil {
		sets = append(sets, "enabled = ?")
		args = append(args, boolInt(*u.Enabled))
	}
	if u.ContentType != nil {
		parsed, ok := ParseContentType(*u.ContentType)
		if !ok {
			return Source{}, errors.New("content_type must be audiobook or music")
		}
		sets = append(sets, "content_type = ?")
		args = append(args, parsed)
	}

	if len(sets) == 0 {
		return r.GetSource(ctx, id)
	}

	args = append(args, id)
	res, err := r.db.ExecContext(ctx,
		`UPDATE sources SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return Source{}, fmt.Errorf("update source: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Source{}, ErrNotFound
	}
	// 改内容类型要同步到它下面的作品；单独改某部作品的类型会被这次覆盖。
	if u.ContentType != nil {
		parsed, _ := ParseContentType(*u.ContentType)
		if _, err := r.db.ExecContext(ctx,
			`UPDATE works SET content_type = ?, updated_at = ? WHERE source_id = ?`,
			parsed, nowISO(), id); err != nil {
			return Source{}, fmt.Errorf("cascade content type: %w", err)
		}
	}
	return r.GetSource(ctx, id)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// ---------- 删除作品与忽略路径 ----------

// DeletedWork 记住被删作品的来源和相对路径，调用方据此把它记进忽略表。
type DeletedWork struct {
	SourceID int64
	RelPath  string
}

// DeleteWork 只删库里的记录，磁盘上的音频原样保留。
func (r *Repo) DeleteWork(ctx context.Context, id int64) (DeletedWork, error) {
	var d DeletedWork
	var hash string
	err := r.db.QueryRowContext(ctx,
		`SELECT source_id, rel_path, cover_hash FROM works WHERE id = ?`, id,
	).Scan(&d.SourceID, &d.RelPath, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return DeletedWork{}, ErrNotFound
	}
	if err != nil {
		return DeletedWork{}, fmt.Errorf("load work: %w", err)
	}

	if _, err := r.db.ExecContext(ctx, `DELETE FROM works WHERE id = ?`, id); err != nil {
		return DeletedWork{}, fmt.Errorf("delete work: %w", err)
	}
	// 删掉也要留痕，客户端才知道该清掉这本的封面和离线文件。
	if err := writeChange(ctx, r.db, Change{
		Entity: "work", EntityID: id, WorkID: id, SourceID: d.SourceID,
		Kind: ChangeDelete, CoverHash: hash,
	}); err != nil {
		return DeletedWork{}, fmt.Errorf("record delete: %w", err)
	}
	return d, nil
}

// IgnorePath 让下次扫描跳过这个目录。
func (r *Repo) IgnorePath(ctx context.Context, sourceID int64, relPath string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO ignored_paths (source_id, rel_path, created_at)
		 VALUES (?, ?, ?)`, sourceID, relPath, nowISO())
	if err != nil {
		return fmt.Errorf("ignore path: %w", err)
	}
	return nil
}

// UnignorePath 撤销忽略，下次扫描它会重新出现。
func (r *Repo) UnignorePath(ctx context.Context, sourceID int64, relPath string) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM ignored_paths WHERE source_id = ? AND rel_path = ?`, sourceID, relPath)
	if err != nil {
		return fmt.Errorf("unignore path: %w", err)
	}
	return nil
}

// ListIgnored 返回某个源下所有被忽略的相对路径，扫描时一次性读出来。
func (r *Repo) ListIgnored(ctx context.Context, sourceID int64) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT rel_path FROM ignored_paths WHERE source_id = ? ORDER BY rel_path`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---------- 章节维护 ----------

// RenameTrack 只改展示标题，不动磁盘上的文件名。
func (r *Repo) RenameTrack(ctx context.Context, id int64, title string) (Track, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Track{}, errors.New("title must not be empty")
	}

	res, err := r.db.ExecContext(ctx,
		`UPDATE tracks SET title = ? WHERE id = ?`, title, id)
	if err != nil {
		return Track{}, fmt.Errorf("rename track: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Track{}, ErrNotFound
	}
	return r.GetTrack(ctx, id)
}

// ReorderTracks 按 order 给出的顺序重排整本书的章节。
// order 必须恰好包含这本书的全部音轨 id，多一个少一个都算调用方出错，
// 免得界面传了残缺列表把章节顺序搞乱。
func (r *Repo) ReorderTracks(ctx context.Context, workID int64, order []int64) error {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id FROM tracks WHERE work_id = ?`, workID)
	if err != nil {
		return err
	}
	current := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		current[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	if len(order) != len(current) {
		return fmt.Errorf("order must list all %d tracks, got %d", len(current), len(order))
	}
	seen := make(map[int64]bool, len(order))
	for _, id := range order {
		if !current[id] {
			return fmt.Errorf("track %d does not belong to work %d", id, workID)
		}
		if seen[id] {
			return fmt.Errorf("track %d appears twice in order", id)
		}
		seen[id] = true
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 先全部挪到负数，避免逐个写回时撞 UNIQUE(work_id, ordinal)。
	if _, err := tx.ExecContext(ctx,
		`UPDATE tracks SET ordinal = -ordinal WHERE work_id = ?`, workID); err != nil {
		return fmt.Errorf("park ordinals: %w", err)
	}
	for i, id := range order {
		if _, err := tx.ExecContext(ctx,
			`UPDATE tracks SET ordinal = ? WHERE id = ?`, i+1, id); err != nil {
			return fmt.Errorf("reorder track %d: %w", id, err)
		}
	}
	return tx.Commit()
}
