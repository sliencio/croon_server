package catalog

import (
	"context"
	"path/filepath"
)

// ScrapeTarget identifies a work for audiobook scraping or a track for music scraping.
type ScrapeTarget struct {
	WorkID  int64 `json:"work_id"`
	TrackID int64 `json:"track_id,omitempty"`
}

// ScrapeTargets snapshots the batch before any metadata updates can affect its selection.
func (r *Repo) ScrapeTargets(ctx context.Context, contentType string, workID int64, failedOnly bool) ([]ScrapeTarget, error) {
	query := "SELECT w.id, 0 FROM works w"
	if contentType == ContentMusic {
		query = "SELECT w.id, t.id FROM works w JOIN tracks t ON t.work_id = w.id"
	}
	if failedOnly {
		query += " JOIN scrape_failures f ON f.work_id = w.id"
		if contentType == ContentMusic {
			query += " AND f.track_id = t.id"
		} else {
			query += " AND f.track_id IS NULL"
		}
	}
	query += " WHERE w.content_type = ?"
	args := []any{contentType}
	if workID > 0 {
		query += " AND w.id = ?"
		args = append(args, workID)
	}
	query += " ORDER BY w.id"
	if contentType == ContentMusic {
		query += ", t.ordinal, t.id"
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var targets []ScrapeTarget
	for rows.Next() {
		var target ScrapeTarget
		if err := rows.Scan(&target.WorkID, &target.TrackID); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, rows.Err()
}

// SaveScrapeResult keeps only pending failures. A successful scrape removes its own entry.
func (r *Repo) SaveScrapeResult(ctx context.Context, target ScrapeTarget, reason string) error {
	if reason == "" {
		_, err := r.db.ExecContext(ctx, "DELETE FROM scrape_failures WHERE work_id = ? AND track_id IS NULLIF(?, 0)",
			target.WorkID, target.TrackID)
		return err
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO scrape_failures (work_id, track_id, reason, updated_at)
		VALUES (?, NULLIF(?, 0), ?, ?)
		ON CONFLICT DO UPDATE SET reason = excluded.reason, updated_at = excluded.updated_at`,
		target.WorkID, target.TrackID, reason, nowISO())
	return err
}

// ScrapeFailure describes a pending failure without exposing the media's full path.
type ScrapeFailure struct {
	ScrapeTarget
	Title     string `json:"title,omitempty"`
	Author    string `json:"author,omitempty"`
	Album     string `json:"album,omitempty"`
	File      string `json:"file,omitempty"`
	Reason    string `json:"reason"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func (r *Repo) ScrapeFailures(ctx context.Context, contentType string, workID int64) ([]ScrapeFailure, error) {
	query := `
		SELECT f.work_id, COALESCE(f.track_id, 0), w.title, w.author,
			COALESCE(t.title, ''), COALESCE(t.file_path, ''), f.reason, f.updated_at
		FROM scrape_failures f JOIN works w ON w.id = f.work_id
		LEFT JOIN tracks t ON t.id = f.track_id AND t.work_id = w.id
		WHERE w.content_type = ?`
	if contentType == ContentMusic {
		query += " AND t.id IS NOT NULL"
	} else {
		query += " AND f.track_id IS NULL"
	}
	args := []any{contentType}
	if workID > 0 {
		query += " AND w.id = ?"
		args = append(args, workID)
	}
	rows, err := r.db.QueryContext(ctx, query+" ORDER BY w.id, t.ordinal, t.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	failures := make([]ScrapeFailure, 0)
	for rows.Next() {
		var failure ScrapeFailure
		var trackTitle, path string
		if err := rows.Scan(&failure.WorkID, &failure.TrackID, &failure.Title, &failure.Author,
			&trackTitle, &path, &failure.Reason, &failure.UpdatedAt); err != nil {
			return nil, err
		}
		if failure.TrackID != 0 {
			failure.Album, failure.Title = failure.Title, trackTitle
			if path != "" {
				failure.File = filepath.Base(path)
			}
		}
		failures = append(failures, failure)
	}
	return failures, rows.Err()
}
