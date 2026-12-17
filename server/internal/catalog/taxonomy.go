package catalog

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type Label struct {
	ID        int64
	Name      string
	WorkCount int
}

func (r *Repo) ListLabels(ctx context.Context) ([]Label, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT l.id, l.name, (SELECT COUNT(1) FROM work_labels wl WHERE wl.label_id = l.id)
		 FROM labels l ORDER BY l.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Label{}
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.ID, &l.Name, &l.WorkCount); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *Repo) CreateLabel(ctx context.Context, name string) (Label, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Label{}, errors.New("label name is empty")
	}
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO labels (name) VALUES (?) ON CONFLICT (name) DO NOTHING`, name)
	if err != nil {
		return Label{}, err
	}
	id, _ := res.LastInsertId()
	if id == 0 {
		// 已存在，取回来。
		if err := r.db.QueryRowContext(ctx,
			`SELECT id FROM labels WHERE name = ?`, name).Scan(&id); err != nil {
			return Label{}, err
		}
	}
	return Label{ID: id, Name: name}, nil
}

func (r *Repo) DeleteLabel(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM labels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetWorkLabels 用给定集合整体替换作品的标签。
func (r *Repo) SetWorkLabels(ctx context.Context, workID int64, labelIDs []int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM work_labels WHERE work_id = ?`, workID); err != nil {
		return err
	}
	for _, lid := range labelIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO work_labels (work_id, label_id) VALUES (?, ?)
			 ON CONFLICT DO NOTHING`, workID, lid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repo) LabelsForWork(ctx context.Context, workID int64) ([]Label, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT l.id, l.name FROM work_labels wl
		 JOIN labels l ON l.id = wl.label_id
		 WHERE wl.work_id = ? ORDER BY l.name`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Label{}
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.ID, &l.Name); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ---------- 系列 ----------

type Collection struct {
	ID        int64
	Title     string
	WorkCount int
}

func (r *Repo) ListCollections(ctx context.Context, sourceIDs []int64) ([]Collection, error) {
	clause, filterArgs := sourceClause(sourceIDs)

	rows, err := r.db.QueryContext(ctx,
		`SELECT c.id, c.title,
		        (SELECT COUNT(1) FROM works w WHERE w.collection_id = c.id`+clause+`)
		 FROM collections c ORDER BY c.title`, filterArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Collection{}
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.ID, &c.Title, &c.WorkCount); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Repo) CreateCollection(ctx context.Context, title string) (Collection, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Collection{}, errors.New("collection title is empty")
	}
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO collections (title) VALUES (?)`, title)
	if err != nil {
		return Collection{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Collection{}, err
	}
	return Collection{ID: id, Title: title}, nil
}

func (r *Repo) RenameCollection(ctx context.Context, id int64, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("collection title is empty")
	}
	res, err := r.db.ExecContext(ctx, `UPDATE collections SET title = ? WHERE id = ?`, title, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) DeleteCollection(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM collections WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- 元数据编辑 ----------

type WorkPatch struct {
	Title          *string
	Author         *string
	Narrator       *string
	Summary        *string
	Collection     *int64
	ClearColl      bool
	CoverPath      *string
	CoverHash      *string
	ClearCover     bool
	ManualMetadata bool
	ContentType    *string
	// MetadataLocked 非 nil 时直接写入锁定掩码；见 Lock* 常量。
	MetadataLocked *int
}

// 用户锁定资料后，一键刮削不会覆盖对应字段。
const (
	LockTitle    = 1 << 0
	LockAuthor   = 1 << 1
	LockNarrator = 1 << 2
	LockSummary  = 1 << 3
	LockCover    = 1 << 4
	LockAll      = LockTitle | LockAuthor | LockNarrator | LockSummary | LockCover
)

func (r *Repo) UpdateWork(ctx context.Context, id int64, p WorkPatch) (Work, error) {
	sets := []string{}
	args := []any{}

	add := func(expr string, v any) {
		sets = append(sets, expr)
		args = append(args, v)
	}

	if p.Title != nil {
		add("title = ?", *p.Title)
	}
	if p.Author != nil {
		add("author = ?", *p.Author)
	}
	if p.Narrator != nil {
		add("narrator = ?", *p.Narrator)
	}
	if p.Summary != nil {
		add("summary = ?", *p.Summary)
	}
	if p.ManualMetadata {
		// Mark empty fields the user deliberately cleared. A scan already keeps nonempty fields.
		locked := 0
		for index, field := range []*string{p.Author, p.Narrator, p.Summary} {
			if field != nil && *field == "" {
				locked |= 1 << index
			}
		}
		if locked != 0 {
			add("local_metadata_locked = local_metadata_locked | ?", locked)
		}
	}
	if p.ContentType != nil {
		parsed, ok := ParseContentType(*p.ContentType)
		if !ok {
			return Work{}, errors.New("content_type must be audiobook or music")
		}
		add("content_type = ?", parsed)
	}
	if p.MetadataLocked != nil {
		add("metadata_locked = ?", *p.MetadataLocked&LockAll)
	}
	switch {
	case p.ClearColl:
		sets = append(sets, "series_order = NULL")
		add("collection_id = ?", sql.NullInt64{})
	case p.Collection != nil:
		add("series_order = CASE WHEN collection_id = ? THEN series_order ELSE NULL END", *p.Collection)
		add("collection_id = ?", *p.Collection)
	}
	switch {
	case p.ClearCover:
		add("cover_path = ?", sql.NullString{})
		add("cover_hash = ?", "")
	case p.CoverPath != nil:
		add("cover_path = ?", *p.CoverPath)
		// 换了封面就换指纹；没给指纹时清空，避免旧指纹配新图。
		if p.CoverHash != nil {
			add("cover_hash = ?", *p.CoverHash)
		} else {
			add("cover_hash = ?", "")
		}
	}

	if len(sets) == 0 {
		return r.GetWork(ctx, id)
	}

	sets = append(sets, "updated_at = ?")
	args = append(args, nowISO(), id)

	res, err := r.db.ExecContext(ctx,
		`UPDATE works SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return Work{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Work{}, ErrNotFound
	}
	return r.GetWork(ctx, id)
}
