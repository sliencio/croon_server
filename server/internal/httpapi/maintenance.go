package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"croon/server/internal/backup"
	"croon/server/internal/scanner"
)

type jobSettings struct {
	Interval int `json:"interval_minutes"`
	Keep     int `json:"keep_count"`
}

type maintenanceJob struct {
	Key string `json:"key"`
	jobSettings
	AutoScrape bool   `json:"auto_scrape"`
	Attempt    string `json:"last_attempt"`
	Success    string `json:"last_success"`
	Error      string `json:"last_error"`
}

func (s *Server) maintenanceKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.PathValue("id") == "" {
		return "backup", true
	}
	id, ok := pathID(w, r, "id")
	if !ok {
		return "", false
	}
	if _, err := s.catalog.GetSource(r.Context(), id); err != nil {
		writeError(w, 404, "not_found", "source does not exist")
		return "", false
	}
	return fmt.Sprintf("scan:%d", id), true
}

func (s *Server) getMaintenance(w http.ResponseWriter, r *http.Request) {
	key, ok := s.maintenanceKey(w, r)
	if !ok {
		return
	}
	job := maintenanceJob{Key: key, jobSettings: jobSettings{Keep: 7}}
	err := s.db.QueryRowContext(r.Context(), `SELECT interval_minutes,keep_count,auto_scrape,last_attempt,last_success,last_error FROM maintenance_jobs WHERE key=?`, key).
		Scan(&job.Interval, &job.Keep, &job.AutoScrape, &job.Attempt, &job.Success, &job.Error)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeError(w, 500, "internal_error", "could not load schedule")
		return
	}
	files := []string{}
	if key == "backup" && s.dataDir != "" {
		files, err = backup.ScheduledFiles(s.dataDir)
		if err != nil {
			writeError(w, 500, "internal_error", "could not list backups")
			return
		}
	}
	writeJSON(w, 200, struct {
		maintenanceJob
		Files []string `json:"files"`
	}{job, files})
}

func (s *Server) putMaintenance(w http.ResponseWriter, r *http.Request) {
	key, ok := s.maintenanceKey(w, r)
	if !ok {
		return
	}
	settings := struct {
		jobSettings
		AutoScrape bool `json:"auto_scrape"`
	}{jobSettings: jobSettings{Keep: 7}}
	if !decodeJSON(w, r, &settings) {
		return
	}
	if !validSchedule(settings.jobSettings, 100) {
		writeError(w, 400, "bad_request", "invalid schedule interval or retention")
		return
	}
	if _, err := s.db.ExecContext(r.Context(), `INSERT INTO maintenance_jobs(key, interval_minutes, keep_count,auto_scrape)
		VALUES(?,?,?,?) ON CONFLICT(key) DO UPDATE SET interval_minutes=excluded.interval_minutes, keep_count=excluded.keep_count,auto_scrape=excluded.auto_scrape`,
		key, settings.Interval, settings.Keep, key != "backup" && settings.Interval > 0 && settings.AutoScrape); err != nil {
		writeError(w, 500, "internal_error", "could not save schedule")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validSchedule(settings jobSettings, maxKeep int) bool {
	return settings.Interval >= 0 && settings.Interval <= 525600 && settings.Keep > 0 && settings.Keep <= maxKeep
}

func (s *Server) downloadScheduled(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	file, err := backup.OpenScheduled(s.dataDir, name)
	if err != nil {
		writeError(w, 404, "not_found", "backup does not exist")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, 404, "not_found", "backup does not exist")
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func runPeriodically(ctx context.Context, task func(context.Context) error) {
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	for ctx.Err() == nil {
		if err := task(ctx); err != nil && ctx.Err() == nil {
			slog.Error("background task failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func (s *Server) runMaintenance(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT key,interval_minutes,keep_count,auto_scrape,last_attempt
		FROM maintenance_jobs WHERE interval_minutes>0 AND (key='backup' OR EXISTS(
		SELECT 1 FROM sources WHERE 'scan:'||id=key AND enabled=1)) ORDER BY last_attempt,key`)
	if err != nil {
		return err
	}
	var jobs []maintenanceJob
	for rows.Next() {
		var job maintenanceJob
		if err := rows.Scan(&job.Key, &job.Interval, &job.Keep, &job.AutoScrape, &job.Attempt); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, job)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, job := range jobs {
		attempt, _ := time.Parse(time.RFC3339, job.Attempt)
		now := time.Now().UTC()
		if now.Sub(attempt) < time.Duration(job.Interval)*time.Minute {
			continue
		}
		stamp := now.Format(time.RFC3339)
		result, err := s.db.ExecContext(ctx, `UPDATE maintenance_jobs SET last_attempt=? WHERE key=? AND last_attempt=? AND interval_minutes=? AND keep_count=? AND auto_scrape=?`,
			stamp, job.Key, job.Attempt, job.Interval, job.Keep, job.AutoScrape)
		if err != nil {
			return err
		}
		if changed, _ := result.RowsAffected(); changed == 0 {
			continue
		}

		err = s.runMaintenanceJob(ctx, job)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errScrapeBusy) || errors.Is(err, scanner.ErrScanRunning) {
			// 同类任务正在运行，下轮重试，不消耗本次定时机会。
			if _, err := s.db.ExecContext(ctx, `UPDATE maintenance_jobs SET last_attempt=? WHERE key=? AND last_attempt=?`, job.Attempt, job.Key, stamp); err != nil {
				return err
			}
			continue
		}
		message := ""
		if err != nil {
			message = err.Error()
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE maintenance_jobs SET last_error=?, last_success=CASE WHEN ?='' THEN ? ELSE last_success END WHERE key=?`,
			message, message, time.Now().UTC().Format(time.RFC3339), job.Key); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) runMaintenanceJob(ctx context.Context, job maintenanceJob) error {
	if job.Key == "backup" {
		if s.dataDir == "" {
			return errors.New("backup data directory is unavailable")
		}
		return backup.Scheduled(ctx, s.dataDir, s.db, job.Keep)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(job.Key, "scan:"), 10, 64)
	if err != nil || s.scanner == nil {
		return errors.New("scan source is unavailable")
	}
	if job.AutoScrape {
		return s.scanAndScrape(ctx, id)
	}
	return s.scanLibrary(ctx, id)
}

func (s *Server) scanLibrary(ctx context.Context, id int64) error {
	result, err := s.scanner.ScanSourceContext(ctx, id)
	if err == nil {
		s.emit(ctx, "library.scanned", map[string]any{"source_id": id, "works": result.Works, "tracks": result.Tracks})
		if s.catalog != nil {
			if pruneErr := s.catalog.PruneChanges(ctx); pruneErr != nil {
				s.logger.Warn("清理媒体库变更日志失败", "category", "library", "error", pruneErr.Error())
			}
		}
	}
	return err
}

func scanConflict(w http.ResponseWriter, err error) bool {
	if errors.Is(err, scanner.ErrScanRunning) {
		writeError(w, http.StatusConflict, "scan_running", err.Error())
		return true
	}
	return false
}
