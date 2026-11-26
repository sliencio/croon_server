package catalog

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type Playlist struct {
	ID        int64
	Title     string
	ItemCount int
	CreatedAt string
	UpdatedAt string
}

func (r *Repo) ListPlaylists(ctx context.Context, memberID int64) ([]Playlist, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT p.id, p.title,
		        (SELECT COUNT(1) FROM playlist_items i WHERE i.playlist_id = p.id),
		        p.created_at, p.updated_at
		 FROM playlists p
		 WHERE p.member_id = ?
		 ORDER BY p.updated_at DESC`, memberID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Playlist{}
	for rows.Next() {
		var p Playlist
		if err := rows.Scan(&p.ID, &p.Title, &p.ItemCount, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repo) CreatePlaylist(ctx context.Context, memberID int64, title string) (Playlist, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Playlist{}, errors.New("playlist title is empty")
	}
	ts := nowISO()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO playlists (member_id, title, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		memberID, title, ts, ts)
	if err != nil {
		return Playlist{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Playlist{}, err
	}
	return Playlist{ID: id, Title: title, CreatedAt: ts, UpdatedAt: ts}, nil
}

func (r *Repo) RenamePlaylist(ctx context.Context, memberID, id int64, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("playlist title is empty")
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE playlists SET title = ?, updated_at = ? WHERE id = ? AND member_id = ?`,
		title, nowISO(), id, memberID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) DeletePlaylist(ctx context.Context, memberID, id int64) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM playlists WHERE id = ? AND member_id = ?`, id, memberID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) PlaylistWorks(ctx context.Context, memberID, id int64, sourceIDs []int64) ([]Work, error) {
	// 先确认归属，避免越权读别人的书单。
	var owner int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT member_id FROM playlists WHERE id = ?`, id).Scan(&owner); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if owner != memberID {
		return nil, ErrNotFound
	}

	clause, filterArgs := sourceClause(sourceIDs)
	args := append([]any{id}, filterArgs...)

	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workColumnsAliased+`
		 FROM playlist_items i
		 JOIN works w ON w.id = i.work_id
		 WHERE i.playlist_id = ?`+clause+`
		 ORDER BY i.position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Work{}
	for rows.Next() {
		var w Work
		if err := scanAliasedWork(rows, &w); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (r *Repo) AddPlaylistItem(ctx context.Context, memberID, playlistID, workID int64) error {
	var owner int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT member_id FROM playlists WHERE id = ?`, playlistID).Scan(&owner); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if owner != memberID {
		return ErrNotFound
	}

	var next int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position), 0) + 1 FROM playlist_items WHERE playlist_id = ?`,
		playlistID).Scan(&next); err != nil {
		return err
	}

	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO playlist_items (playlist_id, work_id, position) VALUES (?, ?, ?)
		 ON CONFLICT (playlist_id, work_id) DO NOTHING`,
		playlistID, workID, next); err != nil {
		return err
	}

	_, err := r.db.ExecContext(ctx,
		`UPDATE playlists SET updated_at = ? WHERE id = ?`, nowISO(), playlistID)
	return err
}

func (r *Repo) RemovePlaylistItem(ctx context.Context, memberID, playlistID, workID int64) error {
	var owner int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT member_id FROM playlists WHERE id = ?`, playlistID).Scan(&owner); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if owner != memberID {
		return ErrNotFound
	}

	if _, err := r.db.ExecContext(ctx,
		`DELETE FROM playlist_items WHERE playlist_id = ? AND work_id = ?`,
		playlistID, workID); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE playlists SET updated_at = ? WHERE id = ?`, nowISO(), playlistID)
	return err
}
