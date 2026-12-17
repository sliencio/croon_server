package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"croon/server/internal/auth"
	"croon/server/internal/catalog"
)

type workView struct {
	ID            int64                  `json:"id"`
	SourceID      int64                  `json:"source_id"`
	Title         string                 `json:"title"`
	Author        string                 `json:"author"`
	Narrator      string                 `json:"narrator"`
	Summary       string                 `json:"summary"`
	ContentType   string                 `json:"content_type"`
	CoverPath     *string                `json:"cover_path"`
	CoverHash     string                 `json:"cover_hash,omitempty"`
	Accent        *string                `json:"accent"`
	CollectionID  *int64                 `json:"collection_id"`
	LockedFields  int                    `json:"locked_fields"`
	TrackCount    int                    `json:"track_count"`
	TotalMS       int64                  `json:"total_ms"`
	ShelfProgress *catalog.ShelfProgress `json:"shelf_progress,omitempty"`
}

type trackView struct {
	STRM        bool   `json:"strm,omitempty"`
	ID          int64  `json:"id"`
	WorkID      int64  `json:"work_id"`
	Ordinal     int    `json:"ordinal"`
	Title       string `json:"title"`
	DurationMS  int64  `json:"duration_ms"`
	ByteSize    int64  `json:"byte_size"`
	AudioFormat string `json:"audio_format,omitempty"`
}

func (s *Server) viewWork(w catalog.Work) workView {
	if w.ContentType == catalog.ContentAudiobook {
		w.Title, w.Author, w.Narrator = s.displayBookName(w.Title, w.Author, w.Narrator)
	}
	return workView{
		ID: w.ID, SourceID: w.SourceID, Title: w.Title,
		Author: w.Author, Narrator: w.Narrator, Summary: w.Summary,
		ContentType: w.ContentType, CoverPath: w.CoverPath, CoverHash: w.CoverHash, Accent: w.Accent,
		CollectionID: w.CollectionID, LockedFields: w.MetadataLocked,
		TrackCount: w.TrackCount, TotalMS: w.TotalMS,
		ShelfProgress: w.ShelfProgress,
	}
}

// contentTypeParam 读取并校验 ?content_type=。
// 空值表示不筛选，返回空串与 ok=true。
func contentTypeParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	raw := r.URL.Query().Get("content_type")
	if strings.TrimSpace(raw) == "" {
		return "", true
	}
	ct, ok := catalog.ParseContentType(raw)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "content_type must be audiobook or music")
		return "", false
	}
	return ct, true
}

func sourceFilterParam(w http.ResponseWriter, r *http.Request, allowed []int64) ([]int64, bool) {
	raw := r.URL.Query().Get("source_id")
	if raw == "" {
		return allowed, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid source_id")
		return nil, false
	}
	if allowed != nil && !slices.Contains(allowed, id) {
		return []int64{}, true
	}
	return []int64{id}, true
}

func viewTrack(t catalog.Track) trackView {
	return trackView{
		ID: t.ID, WorkID: t.WorkID, Ordinal: t.Ordinal,
		Title:      displayTrackTitle(t.FilePath, t.Title),
		DurationMS: t.DurationMS, ByteSize: t.ByteSize,
		AudioFormat: trackAudioFormat(t.FilePath),
		STRM:        strings.HasPrefix(t.FilePath, strmPrefix),
	}
}

// displayTrackTitle 决定章节在界面上的标题。
//
// 优先用库里存的 title：用户手改过的名字必须原样显示。
// 只有两种情况回退到从 file_path 推名字：
//   - title 为空（早期数据的兜底）
//   - title 里带着目录前缀（旧版本扫描时把 "001-400/001" 整段存了进去）
//
// 扫描现在存的就是纯文件名，所以新库不会走第二条分支。
func displayTrackTitle(filePath, fallback string) string {
	title := strings.TrimSpace(fallback)
	if title != "" && !strings.ContainsAny(title, `/\`) {
		return cleanMusicName(title)
	}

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
		return cleanMusicName(title)
	}
	return cleanMusicName(name)
}

func (s *Server) listWorks(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())

	query := r.URL.Query().Get("q")
	limit := clamp(queryInt(r, "limit", 50), 1, 200)
	offset := clamp(queryInt(r, "offset", 0), 0, 1<<20)

	contentType, ok := contentTypeParam(w, r)
	if !ok {
		return
	}

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}

	var sourceFilter []int64
	if restricted {
		sourceFilter = ids
	}
	sourceFilter, ok = sourceFilterParam(w, r, sourceFilter)
	if !ok {
		return
	}

	var opts catalog.WorksListOptions
	recent := false
	if contentType == catalog.ContentAudiobook && r.URL.Query().Get("sort") == "recent" {
		opts.RecentMemberID = &p.MemberID
		recent = true
	}
	// bookmarked=1 只返回当前成员加过书签的作品，书签页用它避免列出整个书库。
	if contentType == catalog.ContentAudiobook && r.URL.Query().Get("bookmarked") == "1" {
		opts.BookmarkedMember = &p.MemberID
	}
	works, total, err := s.catalog.WorksList(r.Context(), query, sourceFilter, contentType, limit, offset, &opts)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list works")
		return
	}

	views := make([]workView, 0, len(works))
	for _, item := range works {
		views = append(views, s.viewWork(item))
	}

	response := map[string]any{
		"works":  views,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	}
	if recent {
		response["sort"] = "recent"
	}
	writeJSON(w, http.StatusOK, response)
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
	writeJSON(w, http.StatusOK, s.viewWork(work))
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

	work, err := s.catalog.GetWork(r.Context(), id)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "work does not exist")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load work")
		return
	}

	limit, offset := -1, 0
	if r.URL.Query().Has("limit") || r.URL.Query().Has("offset") {
		limit = clamp(queryInt(r, "limit", 60), 1, 200)
		offset = clamp(queryInt(r, "offset", 0), 0, 1<<20)
	}
	var tracks []catalog.Track
	total := work.TrackCount
	if raw := r.URL.Query().Get("chapter"); r.URL.Query().Has("chapter") {
		chapter, parseErr := strconv.Atoi(raw)
		if parseErr != nil || chapter < 1 {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid chapter number")
			return
		}
		tracks, err = s.catalog.FindWorkChapter(r.Context(), id, chapter)
		total, offset = len(tracks), 0
	} else {
		tracks, err = s.catalog.ListTracksPage(r.Context(), id, limit, offset)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not list tracks")
		return
	}

	views := make([]trackView, 0, len(tracks))
	for _, t := range tracks {
		views = append(views, viewTrack(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": views, "total": total, "offset": offset})
}
