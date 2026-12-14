package httpapi

import (
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

var activityID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (s *Server) putListeningActivity(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var body struct {
		WorkID     int64     `json:"work_id"`
		TrackID    int64     `json:"track_id"`
		StartedAt  time.Time `json:"started_at"`
		TouchedAt  time.Time `json:"touched_at"`
		ListenedMS int64     `json:"listened_ms"`
		OffsetMS   int64     `json:"offset_ms"`
		Platform   string    `json:"platform"`
		DeviceName string    `json:"device_name"`
		ClientType string    `json:"client_type"`
	}
	id := r.PathValue("event")
	if !activityID.MatchString(id) ||
		json.NewDecoder(http.MaxBytesReader(baseResponseWriter(w), r.Body, 4<<10)).Decode(&body) != nil ||
		body.WorkID < 1 || body.TrackID < 1 || body.OffsetMS < 0 ||
		body.ListenedMS < 1 || body.ListenedMS > (7*24*time.Hour).Milliseconds() ||
		body.StartedAt.IsZero() || body.TouchedAt.Before(body.StartedAt) ||
		body.TouchedAt.After(time.Now().Add(5*time.Minute)) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid listening activity")
		return
	}
	if !s.canAccessWork(r.Context(), p, body.WorkID) {
		writeError(w, http.StatusForbidden, "forbidden", "access denied")
		return
	}
	ok, err := s.catalog.RecordActivity(r.Context(), p.MemberID, catalog.ActivityUpdate{
		EventID: id, WorkID: body.WorkID, TrackID: body.TrackID,
		StartedAt: body.StartedAt, TouchedAt: body.TouchedAt,
		ListenedMS: body.ListenedMS, OffsetMS: body.OffsetMS,
		Device: playbackDevice(body.Platform, body.DeviceName, body.ClientType, r.UserAgent()),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not save listening activity")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "track or listening activity not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listListeningActivity(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	contentType, ok := contentTypeParam(w, r)
	if !ok {
		return
	}
	if contentType == "" {
		contentType = catalog.ContentAudiobook
	}
	sources, _, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	limit := clamp(queryInt(r, "limit", 20), 1, 100)
	offset := clamp(queryInt(r, "offset", 0), 0, 1<<20)
	filter := catalog.ActivityFilter{
		WorkID:      int64(queryInt(r, "work_id", 0)),
		GroupByWork: contentType == catalog.ContentAudiobook && r.URL.Query().Get("group_by") == "work",
	}
	items, total, err := s.catalog.ListActivity(r.Context(), p.MemberID, sources, contentType, filter, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list listening activity")
		return
	}
	type entry struct {
		Work            workView     `json:"work"`
		Position        positionView `json:"position"`
		Song            *songView    `json:"song,omitempty"`
		Chapter         string       `json:"chapter,omitempty"`
		ChapterOrdinal  int          `json:"chapter_ordinal,omitempty"`
		ListenedMS      int64        `json:"listened_ms,omitempty"`
		TrackDurationMS int64        `json:"track_duration_ms,omitempty"`
	}
	views := make([]entry, 0, len(items))
	for _, item := range items {
		view := entry{Work: s.viewWork(item.Work), Position: viewPosition(item.Position), Chapter: item.Chapter, ChapterOrdinal: item.ChapterOrdinal, ListenedMS: item.ListenedMS, TrackDurationMS: item.TrackDurationMS}
		if item.Song != nil {
			song := viewSong(*item.Song)
			view.Song = &song
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": views, "total": total, "grouped": filter.GroupByWork})
}

func (s *Server) listeningStatistics(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	contentType, ok := contentTypeParam(w, r)
	if !ok {
		return
	}
	if contentType == "" {
		contentType = catalog.ContentAudiobook
	}
	sources, _, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	utcOffset := clamp(queryInt(r, "utc_offset", 0), -14*60, 14*60)
	periodDays := clamp(queryInt(r, "days", 7), 1, 90)
	stats, err := s.catalog.ListeningStatistics(r.Context(), p.MemberID, sources, contentType, utcOffset, periodDays)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not compute listening statistics")
		return
	}
	writeJSON(w, http.StatusOK, stats)
}
