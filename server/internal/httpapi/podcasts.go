package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"croon/server/internal/auth"
)

type podcastFeed struct {
	ID    int64  `json:"id"`
	URL   string `json:"url"`
	Title string `json:"title"`
	jobSettings
	LastCheck string `json:"last_check"`
	LastError string `json:"last_error"`
}

const podcastMaxBytes = 512 << 20

var podcastByteRange = regexp.MustCompile(`^bytes=(?:[0-9]+-[0-9]*|-[0-9]+)$`)

type podcastEpisode struct {
	ID         int64  `json:"id"`
	FeedTitle  string `json:"feed_title"`
	PlayedAt   string `json:"played_at"`
	Finished   bool   `json:"finished"`
	FeedID     int64  `json:"feed_id"`
	Title      string `json:"title"`
	Published  string `json:"published"`
	Downloaded bool   `json:"downloaded"`
	QueuedAt   int64  `json:"queued_at"`
	Offset     int    `json:"offset_seconds"`
}

func (s *Server) podcasts(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	rows, err := s.db.QueryContext(r.Context(), `SELECT id,url,title,interval_minutes,keep_count,last_check,last_error FROM podcast_feeds WHERE owner_id=? ORDER BY title,id`, p.MemberID)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load subscriptions")
		return
	}
	defer rows.Close()
	feeds := []podcastFeed{}
	for rows.Next() {
		var feed podcastFeed
		if err := rows.Scan(&feed.ID, &feed.URL, &feed.Title, &feed.Interval, &feed.Keep, &feed.LastCheck, &feed.LastError); err != nil {
			writeError(w, 500, "internal_error", "could not load subscriptions")
			return
		}
		feeds = append(feeds, feed)
	}
	if rows.Err() != nil {
		writeError(w, 500, "internal_error", "could not load subscriptions")
		return
	}
	writeJSON(w, 200, map[string]any{"feeds": feeds})
}

func (s *Server) subscribePodcast(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
		jobSettings
	}
	body.Interval, body.Keep = 60, 10
	if !decodeJSON(w, r, &body) {
		return
	}
	body.URL = strings.TrimSpace(body.URL)
	if !validSchedule(body.jobSettings, 100) || len(body.URL) > 4096 {
		writeError(w, 400, "bad_request", "invalid podcast settings")
		return
	}
	title, episodes, err := readPodcast(r.Context(), body.URL)
	if err != nil {
		writeError(w, 422, "podcast_fetch_failed", err.Error())
		return
	}
	p, _ := auth.FromContext(r.Context())
	id, err := s.saveFeed(r.Context(), p.MemberID, 0, body.URL, title, body.jobSettings, episodes)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, 409, "already_subscribed", "podcast is already subscribed")
		return
	}
	if err != nil {
		writeError(w, 500, "internal_error", "could not save podcast")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) saveFeed(ctx context.Context, owner, id int64, feedURL, title string, settings jobSettings, episodes []feedEpisode) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stamp := time.Now().UTC().Format(time.RFC3339)
	if id == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO podcast_feeds(owner_id,url,title,interval_minutes,keep_count,last_check)
			VALUES(?,?,?,?,?,?) ON CONFLICT(owner_id,url) DO NOTHING RETURNING id`,
			owner, feedURL, title, settings.Interval, settings.Keep, stamp).Scan(&id)
	} else {
		err = tx.QueryRowContext(ctx, `UPDATE podcast_feeds SET title=?,last_check=?,last_error='' WHERE id=? AND owner_id=? RETURNING id`,
			title, stamp, id, owner).Scan(&id)
	}
	if err != nil {
		return 0, err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO podcast_episodes(feed_id,guid,title,description,published,audio_url) VALUES(?,?,?,?,?,?)
		ON CONFLICT(feed_id,guid) DO UPDATE SET title=excluded.title,description=excluded.description,published=excluded.published,audio_url=excluded.audio_url`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	for _, ep := range episodes {
		if _, err := stmt.ExecContext(ctx, id, ep.GUID, ep.Title, ep.Description, ep.Published, ep.Audio); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func (s *Server) refreshFeed(ctx context.Context, owner, id int64, feedURL string) error {
	title, episodes, err := readPodcast(ctx, feedURL)
	if err != nil {
		_, dbErr := s.db.ExecContext(ctx, "UPDATE podcast_feeds SET last_check=?,last_error=? WHERE id=? AND owner_id=?",
			time.Now().UTC().Format(time.RFC3339), err.Error(), id, owner)
		return errors.Join(err, dbErr)
	}
	_, err = s.saveFeed(ctx, owner, id, feedURL, title, jobSettings{}, episodes)
	return err
}

func (s *Server) refreshPodcast(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())
	var feedURL string
	if err := s.db.QueryRowContext(r.Context(), "SELECT url FROM podcast_feeds WHERE id=? AND owner_id=?", id, p.MemberID).Scan(&feedURL); err != nil {
		writeError(w, 404, "not_found", "podcast does not exist")
		return
	}
	if err := s.refreshFeed(r.Context(), p.MemberID, id, feedURL); err != nil {
		writeError(w, 422, "podcast_fetch_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runPodcasts(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,owner_id,url FROM podcast_feeds
		WHERE interval_minutes>0 AND (last_check='' OR unixepoch(last_check)+interval_minutes*60 <= unixepoch())
		ORDER BY last_check,id LIMIT 20`)
	if err != nil {
		return err
	}
	type refresh struct {
		id, owner int64
		url       string
	}
	var due []refresh
	for rows.Next() {
		var feed refresh
		if err := rows.Scan(&feed.id, &feed.owner, &feed.url); err != nil {
			rows.Close()
			return err
		}
		due = append(due, feed)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, feed := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = s.refreshFeed(ctx, feed.owner, feed.id, feed.url)
	}
	return nil
}

func (s *Server) podcastEpisodes(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	filter, args := " ORDER BY e.published DESC,e.id DESC", []any{p.MemberID}
	if r.Pattern == "GET /podcast-queue" {
		filter = " AND e.queued_at>0 ORDER BY e.queued_at,e.id"
	} else if r.URL.Query().Get("view") == "continue" {
		filter = " AND e.offset_seconds>0 AND e.finished=0 ORDER BY e.played_at DESC,e.id DESC"
	}
	limit := clamp(queryInt(r, "limit", 50), 1, 200)
	offset := clamp(queryInt(r, "offset", 0), 0, 1000000)
	if r.PathValue("id") != "" {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		filter = " AND f.id=? ORDER BY e.published DESC,e.id DESC"
		args = append(args, id)
	}
	query := `SELECT e.id,e.feed_id,e.title,e.published,e.downloaded,e.queued_at,e.offset_seconds,e.finished,f.title,e.played_at
		FROM podcast_episodes e JOIN podcast_feeds f ON f.id=e.feed_id WHERE f.owner_id=?` + filter + " LIMIT ? OFFSET ?"
	rows, err := s.db.QueryContext(r.Context(), query, append(args, limit, offset)...)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load episodes")
		return
	}
	defer rows.Close()
	episodes := []podcastEpisode{}
	for rows.Next() {
		var ep podcastEpisode
		var downloaded int64
		if err := rows.Scan(&ep.ID, &ep.FeedID, &ep.Title, &ep.Published, &downloaded, &ep.QueuedAt, &ep.Offset, &ep.Finished, &ep.FeedTitle, &ep.PlayedAt); err != nil {
			writeError(w, 500, "internal_error", "could not load episodes")
			return
		}
		if downloaded > 0 {
			info, err := os.Stat(s.podcastFile(ep.ID))
			ep.Downloaded = err == nil && info.Mode().IsRegular()
		}
		episodes = append(episodes, ep)
	}
	if rows.Err() != nil {
		writeError(w, 500, "internal_error", "could not load episodes")
		return
	}
	writeJSON(w, 200, map[string]any{"episodes": episodes})
}

func (s *Server) podcastFile(id int64) string {
	return filepath.Join(s.dataDir, "podcast-audio", fmt.Sprintf("%d.audio", id))
}

func (s *Server) podcastAccess(w http.ResponseWriter, r *http.Request) (int64, int64, string, string, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, 0, "", "", false
	}
	p, _ := auth.FromContext(r.Context())
	var feed int64
	var audio, mimeType string
	err := s.db.QueryRowContext(r.Context(), `SELECT e.feed_id,e.audio_url,e.audio_type
		FROM podcast_episodes e JOIN podcast_feeds f ON f.id=e.feed_id WHERE e.id=? AND f.owner_id=?`, id, p.MemberID).Scan(&feed, &audio, &mimeType)
	if err != nil {
		writeError(w, 404, "not_found", "episode does not exist")
		return 0, 0, "", "", false
	}
	return id, feed, audio, mimeType, true
}

func (s *Server) updatePodcastEpisode(w http.ResponseWriter, r *http.Request) {
	id, _, _, _, ok := s.podcastAccess(w, r)
	if !ok {
		return
	}
	var body struct {
		Queue    *bool `json:"queued"`
		Offset   *int  `json:"offset_seconds"`
		Finished *bool `json:"finished"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Offset != nil && (*body.Offset < 0 || *body.Offset > 365*86400) {
		writeError(w, 400, "bad_request", "invalid playback position")
		return
	}
	var queued *int64
	if body.Queue != nil {
		stamp := int64(0)
		if *body.Queue {
			stamp = time.Now().UnixNano()
		}
		queued = &stamp
	}
	_, err := s.db.ExecContext(r.Context(), `UPDATE podcast_episodes SET
		queued_at=CASE WHEN ?>0 AND queued_at>0 THEN queued_at ELSE COALESCE(?,queued_at) END,
		offset_seconds=COALESCE(?,offset_seconds),
		finished=COALESCE(?,CASE WHEN ? IS NOT NULL THEN 0 ELSE finished END),
		played_at=CASE WHEN ? IS NOT NULL THEN ? ELSE played_at END WHERE id=?`,
		queued, queued, body.Offset, body.Finished, body.Offset, body.Offset, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		writeError(w, 500, "internal_error", "could not save episode")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) podcastAudio(w http.ResponseWriter, r *http.Request) {
	id, _, audio, mimeType, ok := s.podcastAccess(w, r)
	if !ok {
		return
	}
	file, err := os.Open(s.podcastFile(id))
	if err != nil {
		s.streamPodcast(w, r, audio)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, 404, "not_found", "episode audio is unavailable")
		return
	}
	if strings.HasPrefix(mimeType, "audio/") || mimeType == "application/ogg" {
		w.Header().Set("Content-Type", mimeType)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

// Use the same DNS and redirect validation as RSS and episode downloads.
func (s *Server) streamPodcast(w http.ResponseWriter, r *http.Request, audio string) {
	byteRange := r.Header.Get("Range")
	if byteRange != "" && (len(byteRange) > 64 || !podcastByteRange.MatchString(byteRange)) {
		writeError(w, http.StatusRequestedRangeNotSatisfiable, "bad_request", "invalid audio range")
		return
	}
	res, err := openPodcast(r.Context(), r.Method, audio, byteRange)
	if err != nil {
		writeError(w, http.StatusBadGateway, "podcast_fetch_failed", err.Error())
		return
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		w.Header().Set("Content-Range", res.Header.Get("Content-Range"))
		w.WriteHeader(res.StatusCode)
		return
	default:
		writeError(w, http.StatusBadGateway, "podcast_fetch_failed", "could not stream episode audio")
		return
	}
	mimeType, ok := podcastContentType(res.Header.Get("Content-Type"))
	if !ok || res.ContentLength > podcastMaxBytes {
		writeError(w, http.StatusBadGateway, "podcast_fetch_failed", "could not stream episode audio")
		return
	}

	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	if res.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	}
	for _, key := range []string{"Content-Range", "Accept-Ranges"} {
		if value := res.Header.Get(key); value != "" {
			w.Header().Set(key, value)
		}
	}
	w.WriteHeader(res.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, io.LimitReader(res.Body, podcastMaxBytes))
	}
}

func podcastContentType(header string) (string, bool) {
	mimeType, _, _ := mime.ParseMediaType(header)
	if mimeType == "" {
		return "application/octet-stream", header == ""
	}
	return mimeType, strings.HasPrefix(mimeType, "audio/") || mimeType == "application/octet-stream" || mimeType == "application/ogg"
}

func (s *Server) downloadPodcast(w http.ResponseWriter, r *http.Request) {
	id, feed, audio, _, ok := s.podcastAccess(w, r)
	if !ok {
		return
	}
	if s.dataDir == "" {
		writeError(w, 503, "unavailable", "podcast storage is unavailable")
		return
	}
	if err := s.fetchEpisode(r.Context(), id, feed, audio); err != nil {
		writeError(w, 422, "podcast_download_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) fetchEpisode(ctx context.Context, id, feed int64, audio string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	target := s.podcastFile(id)
	if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() {
		return nil
	}
	res, err := fetchPodcast(ctx, audio)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.ContentLength > podcastMaxBytes {
		return errors.New("episode exceeds 512 MiB")
	}
	mimeType, ok := podcastContentType(res.Header.Get("Content-Type"))
	if !ok {
		return errors.New("podcast host did not return audio")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(target), ".download-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	size, copyErr := io.Copy(temp, io.LimitReader(res.Body, podcastMaxBytes+1))
	closeErr := temp.Close()
	if copyErr != nil || closeErr != nil || size <= 0 || size > podcastMaxBytes {
		return errors.New("could not save episode within size limit")
	}
	s.podcastFiles.Lock()
	defer s.podcastFiles.Unlock()
	// A feed may have been deleted during the transfer.
	var keep int
	if err := s.db.QueryRowContext(ctx, "SELECT keep_count FROM podcast_feeds WHERE id=?", feed).Scan(&keep); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE podcast_episodes SET downloaded=?,audio_type=? WHERE id=?",
		time.Now().UnixNano(), mimeType, id); err != nil {
		os.Remove(target)
		return err
	}
	return s.prunePodcast(ctx, feed, keep)
}

func (s *Server) prunePodcast(ctx context.Context, feed int64, keep int) error {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM podcast_episodes WHERE feed_id=? AND downloaded>0 ORDER BY downloaded DESC LIMIT -1 OFFSET ?", feed, keep)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
	}
	for _, id := range ids {
		if err := s.removeEpisodeFile(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) removeEpisodeFile(ctx context.Context, id int64) error {
	if err := os.Remove(s.podcastFile(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err := s.db.ExecContext(ctx, "UPDATE podcast_episodes SET downloaded=0 WHERE id=?", id)
	return err
}

func (s *Server) deleteEpisodeFile(w http.ResponseWriter, r *http.Request) {
	id, _, _, _, ok := s.podcastAccess(w, r)
	if !ok {
		return
	}
	s.podcastFiles.Lock()
	defer s.podcastFiles.Unlock()
	if err := s.removeEpisodeFile(r.Context(), id); err != nil {
		writeError(w, 500, "internal_error", "could not remove episode download")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) configurePodcast(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body jobSettings
	if !decodeJSON(w, r, &body) {
		return
	}
	if !validSchedule(body, 100) {
		writeError(w, 400, "bad_request", "invalid podcast schedule")
		return
	}
	p, _ := auth.FromContext(r.Context())
	s.podcastFiles.Lock()
	defer s.podcastFiles.Unlock()
	var owned int64
	err := s.db.QueryRowContext(r.Context(), `UPDATE podcast_feeds SET interval_minutes=?,keep_count=? WHERE id=? AND owner_id=? RETURNING id`,
		body.Interval, body.Keep, id, p.MemberID).Scan(&owned)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, 404, "not_found", "podcast does not exist")
		return
	}
	if err != nil || s.prunePodcast(r.Context(), id, body.Keep) != nil {
		writeError(w, 500, "internal_error", "could not update podcast settings")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) unsubscribePodcast(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, _ := auth.FromContext(r.Context())
	s.podcastFiles.Lock()
	defer s.podcastFiles.Unlock()
	var owned int64
	if err := s.db.QueryRowContext(r.Context(), "SELECT id FROM podcast_feeds WHERE id=? AND owner_id=?", id, p.MemberID).Scan(&owned); err != nil {
		writeError(w, 404, "not_found", "podcast does not exist")
		return
	}
	if err := s.prunePodcast(r.Context(), id, 0); err != nil {
		writeError(w, 500, "internal_error", "could not remove podcast downloads")
		return
	}
	if _, err := s.db.ExecContext(r.Context(), "DELETE FROM podcast_feeds WHERE id=? AND owner_id=?", id, p.MemberID); err != nil {
		writeError(w, 500, "internal_error", "could not remove subscription")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
