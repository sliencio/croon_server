package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type ListeningActivity struct {
	Recent
	Chapter         string
	ChapterOrdinal  int
	ListenedMS      int64
	TrackDurationMS int64
}

type ActivityUpdate struct {
	EventID    string
	WorkID     int64
	TrackID    int64
	StartedAt  time.Time
	TouchedAt  time.Time
	ListenedMS int64
	OffsetMS   int64
	Device     PlaybackDevice
}

func (r *Repo) RecordActivity(ctx context.Context, memberID int64, a ActivityUpdate) (bool, error) {
	const stamp = "2006-01-02T15:04:05.000000000Z"
	result, err := r.db.ExecContext(ctx, `INSERT INTO listening_activity
		(member_id, event_id, track_id, started_at, touched_at, listened_ms, offset_ms, platform, device_name, client_type)
		SELECT ?, ?, t.id, ?, ?, ?, ?, ?, ?, ? FROM tracks t WHERE t.id = ? AND t.work_id = ?
		ON CONFLICT(member_id, event_id) DO UPDATE SET
			touched_at = MAX(listening_activity.touched_at, excluded.touched_at),
			listened_ms = excluded.listened_ms, offset_ms = excluded.offset_ms
		WHERE listening_activity.track_id = excluded.track_id AND
			listening_activity.started_at = excluded.started_at AND
			excluded.listened_ms > listening_activity.listened_ms`,
		memberID, a.EventID, a.StartedAt.UTC().Format(stamp), a.TouchedAt.UTC().Format(stamp),
		a.ListenedMS, a.OffsetMS, a.Device.Platform, a.Device.Name, a.Device.ClientType, a.TrackID, a.WorkID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if count != 0 || err != nil {
		return count != 0, err
	}
	// An already acknowledged snapshot is successful, even if a newer one won
	// the race. Reject event IDs reused for a different playback.
	var exists int
	err = r.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM listening_activity a JOIN tracks t ON t.id = a.track_id
		WHERE a.member_id = ? AND a.event_id = ? AND a.track_id = ? AND t.work_id = ? AND a.started_at = ?
	)`, memberID, a.EventID, a.TrackID, a.WorkID, a.StartedAt.UTC().Format(stamp)).Scan(&exists)
	return exists != 0, err
}

type ActivityFilter struct {
	WorkID      int64
	GroupByWork bool
}

func (r *Repo) ListActivity(ctx context.Context, memberID int64, sources []int64, contentType string, filter ActivityFilter, limit, offset int) ([]ListeningActivity, int, error) {
	legacy := `SELECT l.work_id, l.track_id, l.offset_ms, l.touched_at, l.platform, l.device_name, l.client_type, 0, ''
		FROM listening l WHERE l.member_id = ? AND NOT EXISTS (
			SELECT 1 FROM listening_activity a JOIN tracks t ON t.id = a.track_id
			WHERE a.member_id = l.member_id AND t.work_id = l.work_id
 AND NOT EXISTS (SELECT 1 FROM book_resets b WHERE b.member_id=a.member_id AND b.work_id=t.work_id AND a.started_at<=b.reset_at)
 AND (l.client_type = '' OR (
				a.client_type = l.client_type AND a.platform = l.platform AND a.device_name = l.device_name)))`
	if contentType == ContentMusic {
		legacy = `SELECT t.work_id, l.track_id, l.offset_ms, l.touched_at, l.platform, l.device_name, l.client_type, 0, ''
			FROM music_history l JOIN tracks t ON t.id = l.track_id WHERE l.member_id = ? AND NOT EXISTS (
				SELECT 1 FROM listening_activity a WHERE a.member_id = l.member_id AND a.track_id = l.track_id AND (l.client_type = '' OR (
				a.client_type = l.client_type AND a.platform = l.platform AND a.device_name = l.device_name)))`
	}
	history := `SELECT t.work_id, a.track_id, a.offset_ms, a.touched_at, a.platform, a.device_name, a.client_type, a.listened_ms, a.event_id
		FROM listening_activity a JOIN tracks t ON t.id = a.track_id WHERE a.member_id = ?
 AND NOT EXISTS (SELECT 1 FROM book_resets b WHERE b.member_id=a.member_id AND b.work_id=t.work_id AND a.started_at<=b.reset_at)
		UNION ALL ` + legacy
	if filter.GroupByWork {
		history = `SELECT * FROM (
			SELECT h.*, ROW_NUMBER() OVER (PARTITION BY h.work_id ORDER BY h.touched_at DESC, h.event_id DESC, h.track_id DESC) AS row_number
			FROM (` + history + `) h
		) WHERE row_number = 1`
	}
	clause, sourceArgs := sourceClause(sources)
	base := ` FROM (` + history + `) h JOIN works w ON w.id = h.work_id
	LEFT JOIN tracks t ON t.id = h.track_id
	LEFT JOIN music_metadata m ON m.track_id = t.id
	WHERE w.content_type = ?` + clause
	args := append([]any{memberID, memberID, contentType}, sourceArgs...)
	if filter.WorkID > 0 {
		base += " AND w.id = ?"
		args = append(args, filter.WorkID)
	}
	var total int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(1)"+base, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+workColumnsAliased+`,
		h.track_id, h.offset_ms, h.touched_at, h.platform, h.device_name, h.client_type, h.listened_ms,
		COALESCE(t.title, ''), COALESCE(t.file_path, ''), COALESCE(t.ordinal, 0), COALESCE(t.duration_ms, 0),
		COALESCE(NULLIF(m.album_title, ''), w.title), COALESCE(NULLIF(m.artist, ''), w.author), m.cover_path,
		w.cover_hash, COALESCE(m.cover_hash, '')`+base+
		` ORDER BY h.touched_at DESC, h.event_id DESC, w.id DESC, h.track_id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []ListeningActivity{}
	for rows.Next() {
		var item ListeningActivity
		var song Song
		var track sql.NullInt64
		var cover sql.NullString
		var albumHash, songHash string
		if err := scanAliasedWork(rows, &item.Work,
			&track, &item.Position.OffsetMS, &item.Position.TouchedAt, &item.Position.Device.Platform,
			&item.Position.Device.Name, &item.Position.Device.ClientType, &item.ListenedMS,
			&song.Title, &song.FilePath, &song.Ordinal, &song.DurationMS,
			&song.AlbumTitle, &song.Artist, &cover, &albumHash, &songHash); err != nil {
			return nil, 0, err
		}
		if track.Valid {
			item.Position.TrackID = &track.Int64
			item.Chapter = song.Title
			item.ChapterOrdinal = song.Ordinal
			item.TrackDurationMS = song.DurationMS
		}
		if contentType == ContentMusic && track.Valid {
			song.TrackID = track.Int64
			song.WorkID = item.Work.ID
			song.CoverPath = item.Work.CoverPath
			song.CoverHash = albumHash
			if cover.Valid {
				song.CoverPath = &cover.String
				song.CoverHash = songHash
				song.TrackCover = true
			}
			item.Song = &song
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

type RankedListening struct {
	Title      string `json:"title"`
	Artist     string `json:"artist,omitempty"`
	ListenedMS int64  `json:"listened_ms"`
}

type ListeningDay struct {
	Date       string `json:"date"`
	ListenedMS int64  `json:"listened_ms"`
}

type ListeningStats struct {
	PeriodDays int               `json:"period_days"`
	ListenedMS int64             `json:"listened_ms"`
	Items      int               `json:"item_count"`
	Sessions   int               `json:"session_count"`
	Days       []ListeningDay    `json:"days"`
	Ranking    []RankedListening `json:"ranking"`
}

func (r *Repo) ListeningStatistics(ctx context.Context, memberID int64, sources []int64, contentType string, utcOffset, periodDays int) (ListeningStats, error) {
	clause, sourceArgs := sourceClause(sources)
	base := ` FROM listening_activity a JOIN tracks t ON t.id = a.track_id
		JOIN works w ON w.id = t.work_id LEFT JOIN music_metadata m ON m.track_id = t.id
		WHERE a.member_id = ? AND w.content_type = ?` + clause
	args := append([]any{memberID, contentType}, sourceArgs...)
	group, title, artist := "w.id", "w.title", "w.author"
	if contentType == ContentMusic {
		group, title, artist = "t.id", "t.title", "COALESCE(NULLIF(m.artist, ''), w.author)"
	}
	stats := ListeningStats{PeriodDays: periodDays, Days: []ListeningDay{}, Ranking: []RankedListening{}}
	if err := r.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(a.listened_ms), 0), COUNT(DISTINCT "+group+"), COUNT(*)"+base, args...).
		Scan(&stats.ListenedMS, &stats.Items, &stats.Sessions); err != nil {
		return stats, err
	}

	offset := fmt.Sprintf("%+d minutes", utcOffset)
	today := time.Now().UTC().Add(time.Duration(utcOffset) * time.Minute)
	days, err := r.db.QueryContext(ctx, `SELECT date(a.started_at, ?), SUM(a.listened_ms)`+base+
		` AND date(a.started_at, ?) >= ? GROUP BY 1 ORDER BY 1`,
		append(append([]any{offset}, args...), offset, today.AddDate(0, 0, 1-periodDays).Format("2006-01-02"))...)
	if err != nil {
		return stats, err
	}
	defer days.Close()
	for days.Next() {
		var day ListeningDay
		if err := days.Scan(&day.Date, &day.ListenedMS); err != nil {
			return stats, err
		}
		stats.Days = append(stats.Days, day)
	}
	if err := days.Err(); err != nil {
		return stats, err
	}

	ranking, err := r.db.QueryContext(ctx, "SELECT "+title+", "+artist+", SUM(a.listened_ms)"+base+
		" GROUP BY "+group+" ORDER BY 3 DESC, "+group+" LIMIT 20", args...)
	if err != nil {
		return stats, err
	}
	defer ranking.Close()
	for ranking.Next() {
		var row RankedListening
		if err := ranking.Scan(&row.Title, &row.Artist, &row.ListenedMS); err != nil {
			return stats, err
		}
		stats.Ranking = append(stats.Ranking, row)
	}
	return stats, ranking.Err()
}
