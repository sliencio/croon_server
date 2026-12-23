package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"croon/server/internal/store"
)

var ErrNotFound = errors.New("not found")

// 内容类型。旧数据与默认值都是有声书。
// 音乐库的约定：目录 = 专辑（作品），文件 = 歌曲（音轨），works.author 存歌手。
const (
	ContentAudiobook = "audiobook"
	ContentMusic     = "music"
)

// ParseContentType 校验并归一化内容类型。
// 空串返回 ok=false，调用方自行决定是「不限制」还是「用默认值」。
func ParseContentType(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case ContentAudiobook:
		return ContentAudiobook, true
	case ContentMusic:
		return ContentMusic, true
	}
	return "", false
}

// contentTypeClause 生成用于 JOIN 查询的内容类型过滤片段。
// 空串表示不限制。
func contentTypeClause(ct string) (string, []any) {
	if ct == "" {
		return "", nil
	}
	return " AND w.content_type = ?", []any{ct}
}

type Source struct {
	ID          int64
	Title       string
	Kind        string // local | webdav（传输方式）
	Media       string // "" 普通音频；strm 以 .strm 指针为主
	ContentType string // audiobook | music
	RootPath    string
	Config      string
	Layout      string
	Enabled     bool
	ScannedAt   *string
}

// SourceSpec 是创建媒体源需要的全部字段。
// Kind 可以直接写 strm，落库时会拆成 kind=local + media=strm。
type SourceSpec struct {
	Title       string
	Kind        string // local | strm | webdav
	RootPath    string
	Config      string
	Layout      string // dir | book
	ContentType string // audiobook | music；空 = audiobook
}

type Work struct {
	ID             int64
	SourceID       int64
	RelPath        string
	Title          string
	Author         string
	Narrator       string
	Summary        string
	ContentType    string
	CoverPath      *string
	CoverHash      string
	Accent         *string
	CollectionID   *int64
	MetadataLocked int
	TrackCount     int
	TotalMS        int64
	ShelfProgress  *ShelfProgress
}

type ShelfProgress struct {
	TouchedAt    string `json:"touched_at"`
	Ordinal      int    `json:"chapter_ordinal"`
	OffsetMS     int64  `json:"offset_ms"`
	CompletedMS  int64  `json:"completed_ms"`
	Finished     bool   `json:"finished"`
	ReadCount    int    `json:"read_count"`
	ReadComplete bool   `json:"read_complete,omitempty"`
}

type Track struct {
	ID         int64
	WorkID     int64
	Ordinal    int
	Title      string
	FilePath   string
	ByteSize   int64
	DurationMS int64
	// SourceMTime 是源文件的修改时间（UnixNano），增量扫描靠它判断文件有没有变。
	SourceMTime int64
}

type Repo struct {
	db *store.DB
}

func NewRepo(db *store.DB) *Repo {
	return &Repo{db: db}
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// ---------- sources ----------

func (r *Repo) CreateSource(ctx context.Context, spec SourceSpec) (Source, error) {
	configJSON := spec.Config
	if configJSON == "" {
		configJSON = "{}"
	}

	contentType := ContentAudiobook
	if spec.ContentType != "" {
		parsed, ok := ParseContentType(spec.ContentType)
		if !ok {
			return Source{}, fmt.Errorf("content_type must be %s or %s", ContentAudiobook, ContentMusic)
		}
		contentType = parsed
	}

	layout := spec.Layout
	if layout != "dir" && layout != "book" {
		// 音乐库天然是「一张专辑一个目录」，默认按目录切；
		// 有声书默认按源根下的一级目录切（兼容分卷目录）。
		if contentType == ContentMusic {
			layout = "dir"
		} else {
			layout = "book"
		}
	}
	if contentType == ContentMusic && layout != "dir" {
		return Source{}, fmt.Errorf("music sources require layout dir")
	}

	// sources.kind 有 CHECK 约束，只允许 local / webdav。
	// STRM 源本质就是本地目录，用 media 列区分。
	kind := spec.Kind
	media := ""
	if kind == "strm" {
		kind = "local"
		media = "strm"
	}

	res, err := r.db.ExecContext(ctx,
		`INSERT INTO sources (title, kind, root_path, config, layout, media, content_type, enabled, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)`,
		spec.Title, kind, spec.RootPath, configJSON, layout, media, contentType, nowISO())
	if err != nil {
		return Source{}, fmt.Errorf("insert source: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Source{}, err
	}
	return r.GetSource(ctx, id)
}

func (r *Repo) GetSource(ctx context.Context, id int64) (Source, error) {
	var s Source
	var enabled int
	var scanned sql.NullString
	err := r.db.QueryRowContext(ctx,
		`SELECT id, title, kind, media, content_type, root_path, config, layout, enabled, scanned_at
		 FROM sources WHERE id = ?`, id,
	).Scan(&s.ID, &s.Title, &s.Kind, &s.Media, &s.ContentType, &s.RootPath, &s.Config, &s.Layout, &enabled, &scanned)
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	if err != nil {
		return Source{}, err
	}
	s.Enabled = enabled != 0
	if scanned.Valid {
		s.ScannedAt = &scanned.String
	}
	return s, nil
}

func (r *Repo) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, title, kind, media, content_type, root_path, config, layout, enabled, scanned_at
		 FROM sources ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Source{}
	for rows.Next() {
		var s Source
		var enabled int
		var scanned sql.NullString
		if err := rows.Scan(&s.ID, &s.Title, &s.Kind, &s.Media, &s.ContentType, &s.RootPath, &s.Config, &s.Layout, &enabled, &scanned); err != nil {
			return nil, err
		}
		s.Enabled = enabled != 0
		if scanned.Valid {
			s.ScannedAt = &scanned.String
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SetSourceLayout 切换作品切分方式。下次扫描会按新模式重新分组，
// 并把旧模式下产生的作品当作过期数据清掉。
func (r *Repo) SetSourceLayout(ctx context.Context, id int64, layout string) error {
	if layout != "dir" && layout != "book" {
		return fmt.Errorf("layout must be dir or book")
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE sources SET layout = ? WHERE id = ?`, layout, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) DeleteSource(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM sources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) MarkScanned(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE sources SET scanned_at = ? WHERE id = ?`, nowISO(), id)
	return err
}

// ---------- works ----------

// UpsertWork 建立或更新作品记录。contentType 为空表示沿用源的内容类型；
// 显式传入时以传进来的为准（管理员单独改过的作品，重扫不应被冲掉）。
func (r *Repo) UpsertWork(ctx context.Context, sourceID int64, relPath, title string) (int64, error) {
	return r.UpsertWorkTyped(ctx, sourceID, relPath, title, "")
}

func (r *Repo) UpsertWorkTyped(ctx context.Context, sourceID int64, relPath, title, contentType string) (int64, error) {
	ts := nowISO()
	var existing int64
	created := errors.Is(r.db.QueryRowContext(ctx,
		`SELECT id FROM works WHERE source_id = ? AND rel_path = ?`, sourceID, relPath).Scan(&existing), sql.ErrNoRows)

	_, err := r.db.ExecContext(ctx,
		`INSERT INTO works (source_id, rel_path, title, content_type, created_at, updated_at)
		 VALUES (?, ?, ?, COALESCE(NULLIF(?,''), (SELECT content_type FROM sources WHERE id = ?)), ?, ?)
		 ON CONFLICT (source_id, rel_path) DO UPDATE SET
		   updated_at = excluded.updated_at`,
		sourceID, relPath, title, contentType, sourceID, ts, ts)
	if err != nil {
		return 0, fmt.Errorf("upsert work %q: %w", relPath, err)
	}

	var id int64
	err = r.db.QueryRowContext(ctx,
		`SELECT id FROM works WHERE source_id = ? AND rel_path = ?`,
		sourceID, relPath).Scan(&id)
	if err != nil {
		return 0, err
	}
	// 只有新建的作品才写变更记录；重复扫描不该刷一堆无意义的 upsert。
	if created {
		if err := writeChange(ctx, r.db, Change{
			Entity: "work", EntityID: id, WorkID: id, SourceID: sourceID, Kind: ChangeUpsert,
		}); err != nil {
			return id, err
		}
	}
	return id, nil
}

// ReplaceTracks 用新的音轨列表整体替换某作品下的音轨，并回写统计字段。
// 扫描是幂等的：同一个目录重复扫不会产生重复音轨。
func (r *Repo) ReplaceTracks(ctx context.Context, workID int64, tracks []Track) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM tracks WHERE work_id = ?`, workID); err != nil {
		return fmt.Errorf("clear tracks: %w", err)
	}

	for _, t := range tracks {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tracks (work_id, ordinal, title, file_path, byte_size, duration_ms)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			workID, t.Ordinal, t.Title, t.FilePath, t.ByteSize, t.DurationMS,
		); err != nil {
			return fmt.Errorf("insert track %q: %w", t.FilePath, err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE works SET
		   track_count = (SELECT COUNT(1) FROM tracks WHERE work_id = ?),
		   total_ms    = (SELECT COALESCE(SUM(duration_ms), 0) FROM tracks WHERE work_id = ?),
		   updated_at  = ?
		 WHERE id = ?`,
		workID, workID, nowISO(), workID,
	); err != nil {
		return fmt.Errorf("update work stats: %w", err)
	}

	return tx.Commit()
}

const workColumns = `id, source_id, rel_path, title, author, narrator, summary,
                     content_type, cover_path, cover_hash, accent, collection_id, metadata_locked, track_count, total_ms`

func scanWork(row interface{ Scan(...any) error }) (Work, error) {
	var w Work
	var cover, accent sql.NullString
	var collection sql.NullInt64
	err := row.Scan(&w.ID, &w.SourceID, &w.RelPath, &w.Title, &w.Author, &w.Narrator,
		&w.Summary, &w.ContentType, &cover, &w.CoverHash, &accent, &collection, &w.MetadataLocked, &w.TrackCount, &w.TotalMS)
	if err != nil {
		return Work{}, err
	}
	if w.ContentType == "" {
		w.ContentType = ContentAudiobook
	}
	if cover.Valid {
		w.CoverPath = &cover.String
	}
	if accent.Valid {
		w.Accent = &accent.String
	}
	if collection.Valid {
		v := collection.Int64
		w.CollectionID = &v
	}
	return w, nil
}

func (r *Repo) GetWork(ctx context.Context, id int64) (Work, error) {
	w, err := scanWork(r.db.QueryRowContext(ctx,
		`SELECT `+workColumns+` FROM works WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Work{}, ErrNotFound
	}
	return w, err
}

func (r *Repo) ListWorks(ctx context.Context, query string, limit, offset int) ([]Work, int, error) {
	where := ""
	args := []any{}
	if q := strings.TrimSpace(query); q != "" {
		// 标题 / 作者 / 演播者 / 标签名 任一命中即可。
		where = ` WHERE (` + searchFields(&args, q, "w.title", "w.author", "w.narrator") + `
		   OR EXISTS (
		     SELECT 1 FROM work_labels wl
		     JOIN labels l ON l.id = wl.label_id
		     WHERE wl.work_id = w.id AND ` + searchFields(&args, q, "l.name") + `
		   ))`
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
		w, err := scanWork(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, w)
	}
	return out, total, rows.Err()
}

// ---------- tracks ----------

func (r *Repo) ListTracks(ctx context.Context, workID int64) ([]Track, error) {
	return r.ListTracksPage(ctx, workID, -1, 0)
}

func (r *Repo) ListTracksPage(ctx context.Context, workID int64, limit, offset int) ([]Track, error) {
	return r.listTracks(ctx, workID, limit, offset, 0)
}

func (r *Repo) FindWorkChapter(ctx context.Context, workID int64, chapter int) ([]Track, error) {
	return r.listTracks(ctx, workID, 1, 0, chapter)
}

func (r *Repo) listTracks(ctx context.Context, workID int64, limit, offset, chapter int) ([]Track, error) {
	query := `SELECT id, work_id, ordinal, title, file_path, byte_size, duration_ms
		FROM tracks WHERE work_id = ?`
	args := []any{workID}
	if chapter > 0 {
		query += " AND ordinal = ?"
		args = append(args, chapter)
	}
	rows, err := r.db.QueryContext(ctx, query+" ORDER BY ordinal, id LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Track{}
	for rows.Next() {
		var t Track
		if err := rows.Scan(&t.ID, &t.WorkID, &t.Ordinal, &t.Title,
			&t.FilePath, &t.ByteSize, &t.DurationMS); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *Repo) GetTrack(ctx context.Context, id int64) (Track, error) {
	var t Track
	err := r.db.QueryRowContext(ctx,
		`SELECT id, work_id, ordinal, title, file_path, byte_size, duration_ms
		 FROM tracks WHERE id = ?`, id,
	).Scan(&t.ID, &t.WorkID, &t.Ordinal, &t.Title, &t.FilePath, &t.ByteSize, &t.DurationMS)
	if errors.Is(err, sql.ErrNoRows) {
		return Track{}, ErrNotFound
	}
	return t, err
}

// GetTrackWithSource 连音轨所属的媒体源一起取出来，远程流需要源的地址和凭据。
func (r *Repo) GetTrackWithSource(ctx context.Context, id int64) (Track, Source, error) {
	var t Track
	var s Source
	var enabled int
	var scanned sql.NullString

	err := r.db.QueryRowContext(ctx,
		`SELECT t.id, t.work_id, t.ordinal, t.title, t.file_path, t.byte_size, t.duration_ms,
		        s.id, s.title, s.kind, s.root_path, s.config, s.enabled, s.scanned_at, w.content_type
		 FROM tracks t
		 JOIN works w   ON w.id = t.work_id
		 JOIN sources s ON s.id = w.source_id
		 WHERE t.id = ?`, id,
	).Scan(&t.ID, &t.WorkID, &t.Ordinal, &t.Title, &t.FilePath, &t.ByteSize, &t.DurationMS,
		&s.ID, &s.Title, &s.Kind, &s.RootPath, &s.Config, &enabled, &scanned, &s.ContentType)
	if errors.Is(err, sql.ErrNoRows) {
		return Track{}, Source{}, ErrNotFound
	}
	if err != nil {
		return Track{}, Source{}, err
	}
	s.Enabled = enabled != 0
	if scanned.Valid {
		s.ScannedAt = &scanned.String
	}
	return t, s, nil
}
