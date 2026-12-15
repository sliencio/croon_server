package catalog

import (
	"context"
	"path/filepath"
)

// ScrapeTarget identifies a work for audiobook scraping or a track for music scraping.
type ScrapeTarget struct {
	PendingID int64 `json:"-"`
	WorkID    int64 `json:"work_id"`
	TrackID   int64 `json:"track_id,omitempty"`
}

// ScrapeTargets snapshots the batch before any metadata updates can affect its selection.
// incremental 只挑有失败记录或从未尝试过刮削的目标。
func (r *Repo) ScrapeTargets(ctx context.Context, contentType string, workID int64, incremental bool) ([]ScrapeTarget, error) {
	return r.scrapeTargets(ctx, contentType, workID, incremental, 0)
}

// PendingScrapeTargets 仅选指定媒体源中扫描发现的变化。
func (r *Repo) PendingScrapeTargets(ctx context.Context, contentType string, sourceID int64) ([]ScrapeTarget, error) {
	return r.scrapeTargets(ctx, contentType, 0, false, sourceID)
}

func (r *Repo) scrapeTargets(ctx context.Context, contentType string, workID int64, incremental bool, sourceID int64) ([]ScrapeTarget, error) {
	query := "SELECT w.id, 0, IFNULL(p.id,0) FROM works w LEFT JOIN pending_scrapes p ON p.work_id=w.id AND IFNULL(p.track_id,0)=0"
	if contentType == ContentMusic {
		query = "SELECT w.id, t.id, IFNULL(p.id,0) FROM works w JOIN tracks t ON t.work_id = w.id LEFT JOIN pending_scrapes p ON p.work_id=w.id AND IFNULL(p.track_id,0)=t.id"
	}
	if sourceID > 0 {
		// 定时任务从待处理队列出发，避免每次遍历整个曲库。
		query = "SELECT w.id,0,p.id FROM pending_scrapes p JOIN works w ON w.id=p.work_id AND p.track_id IS NULL"
		if contentType == ContentMusic {
			query = "SELECT w.id,t.id,p.id FROM pending_scrapes p JOIN tracks t ON t.id=p.track_id JOIN works w ON w.id=p.work_id AND t.work_id=w.id"
		}
	}
	if incremental {
		// 失败/未匹配的记录和「从未尝试」都算待处理；刮削成功过的目标不再重扫。
		if contentType == ContentMusic {
			query += " LEFT JOIN scrape_failures f ON f.work_id = w.id AND f.track_id = t.id"
		} else {
			query += " LEFT JOIN scrape_failures f ON f.work_id = w.id AND f.track_id IS NULL"
		}
	}
	query += " WHERE w.content_type = ?"
	args := []any{contentType}
	if workID > 0 {
		query += " AND w.id = ?"
		args = append(args, workID)
	}
	if sourceID > 0 {
		query += " AND w.source_id=?"
		args = append(args, sourceID)
	}
	if incremental {
		if contentType == ContentMusic {
			query += " AND (f.track_id IS NOT NULL OR t.scraped_at = '')"
		} else {
			query += " AND (f.work_id IS NOT NULL OR w.scraped_at = '')"
		}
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
		if err := rows.Scan(&target.WorkID, &target.TrackID, &target.PendingID); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, rows.Err()
}

// SaveScrapeResult keeps only pending failures. A successful scrape removes its own entry.
func (r *Repo) SaveScrapeResult(ctx context.Context, target ScrapeTarget, reason string) error {
	if err := r.saveScrapeResult(ctx, target, reason); err != nil {
		return err
	}
	if target.PendingID > 0 {
		_, err := r.db.ExecContext(ctx, "DELETE FROM pending_scrapes WHERE id=?", target.PendingID)
		return err
	}
	return nil
}

func (r *Repo) saveScrapeResult(ctx context.Context, target ScrapeTarget, reason string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 成功和失败都算「尝试过」，增量刮削据此跳过已经处理过的目标。
	if target.TrackID == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE works SET scraped_at = ? WHERE id = ?`, nowISO(), target.WorkID); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE tracks SET scraped_at = ? WHERE id = ?`, nowISO(), target.TrackID); err != nil {
			return err
		}
	}

	if reason == "" {
		if _, err = tx.ExecContext(ctx, "DELETE FROM scrape_failures WHERE work_id = ? AND track_id IS NULLIF(?, 0)",
			target.WorkID, target.TrackID); err != nil {
			return err
		}
		return tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO scrape_failures (work_id, track_id, reason, updated_at)
		VALUES (?, NULLIF(?, 0), ?, ?)
		ON CONFLICT DO UPDATE SET reason = excluded.reason, updated_at = excluded.updated_at`,
		target.WorkID, target.TrackID, reason, nowISO())
	if err != nil {
		return err
	}
	return tx.Commit()
}

// ScrapeFailure describes a pending failure without exposing the media's full path.
type ScrapeFailure struct {
	ScrapeTarget
	Title     string `json:"title,omitempty"`
	Author    string `json:"author,omitempty"`
	Narrator  string `json:"narrator,omitempty"`
	RelPath   string `json:"-"`
	Album     string `json:"album,omitempty"`
	File      string `json:"file,omitempty"`
	Reason    string `json:"reason"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func (r *Repo) ScrapeFailures(ctx context.Context, contentType string, workID int64) ([]ScrapeFailure, error) {
	query := `
		SELECT f.work_id, COALESCE(f.track_id, 0), w.title, w.author, w.narrator, w.rel_path,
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
		if err := rows.Scan(&failure.WorkID, &failure.TrackID, &failure.Title, &failure.Author, &failure.Narrator, &failure.RelPath,
			&trackTitle, &path, &failure.Reason, &failure.UpdatedAt); err != nil {
			return nil, err
		}
		if failure.TrackID != 0 {
			failure.Narrator = ""
			failure.Album, failure.Title = failure.Title, trackTitle
			if path != "" {
				failure.File = filepath.Base(path)
			}
		}
		failures = append(failures, failure)
	}
	return failures, rows.Err()
}
