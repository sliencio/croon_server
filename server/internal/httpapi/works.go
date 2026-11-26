package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

type workView struct {
	ID           int64   `json:"id"`
	SourceID     int64   `json:"source_id"`
	Title        string  `json:"title"`
	Author       string  `json:"author"`
	Narrator     string  `json:"narrator"`
	Summary      string  `json:"summary"`
	CoverPath    *string `json:"cover_path"`
	Accent       *string `json:"accent"`
	CollectionID *int64  `json:"collection_id"`
	TrackCount   int     `json:"track_count"`
	TotalMS      int64   `json:"total_ms"`
}

type trackView struct {
	ID         int64  `json:"id"`
	WorkID     int64  `json:"work_id"`
	Ordinal    int    `json:"ordinal"`
	Title      string `json:"title"`
	DurationMS int64  `json:"duration_ms"`
	ByteSize   int64  `json:"byte_size"`
}

func viewWork(w catalog.Work) workView {
	return workView{
		ID: w.ID, SourceID: w.SourceID, Title: w.Title,
		Author: w.Author, Narrator: w.Narrator, Summary: w.Summary,
		CoverPath: w.CoverPath, Accent: w.Accent, CollectionID: w.CollectionID,
		TrackCount: w.TrackCount, TotalMS: w.TotalMS,
	}
}

func viewTrack(t catalog.Track) trackView {
	return trackView{
		ID: t.ID, WorkID: t.WorkID, Ordinal: t.Ordinal,
		Title:      displayTrackTitle(t.FilePath, t.Title),
		DurationMS: t.DurationMS, ByteSize: t.ByteSize,
	}
}

// displayTrackTitle 取文件名（去扩展名）作为章节标题。
// 扫描时可能把分卷目录前缀一起存进了 title（如 "001-400/001"），
// 界面上只需要文件名，所以这里从 file_path 重新算，不用重扫数据库。
func displayTrackTitle(filePath, fallback string) string {
	name := filePath
	name = strings.TrimPrefix(name, "strm:")
	name = strings.TrimPrefix(name, "dav:")

	if idx := strings.LastIndexAny(name, `/\`); idx >= 0 {
		name = name[idx+1:]
	}
	if idx := strings.LastIndex(name, "."); idx > 0 {
		name = name[:idx]
	}
	if name == "" {
		return fallback
	}
	return name
}

func (s *Server) listWorks(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())

	query := r.URL.Query().Get("q")
	limit := clamp(queryInt(r, "limit", 50), 1, 200)
	offset := clamp(queryInt(r, "offset", 0), 0, 1<<20)

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}

	var sourceFilter []int64
	if restricted {
		sourceFilter = ids
	}

	works, total, err := s.catalog.WorksList(r.Context(), query, sourceFilter, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list works")
		return
	}

	views := make([]workView, 0, len(works))
	for _, item := range works {
		views = append(views, viewWork(item))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"works":  views,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (s *Server) getWork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	work, err := s.catalog.GetWork(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load work")
		return
	}
	writeJSON(w, http.StatusOK, viewWork(work))
}

func (s *Server) listWorkTracks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}

	p, _ := auth.FromContext(r.Context())
	if !s.canAccessWork(r.Context(), p, id) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	}

	if _, err := s.catalog.GetWork(r.Context(), id); errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load work")
		return
	}

	tracks, err := s.catalog.ListTracks(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list tracks")
		return
	}

	views := make([]trackView, 0, len(tracks))
	for _, t := range tracks {
		views = append(views, viewTrack(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": views})
}
