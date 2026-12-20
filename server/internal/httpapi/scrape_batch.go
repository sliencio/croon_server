package httpapi

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

type scrapeBatchRequest struct {
	scrapeOptions
	ContentType string `json:"content_type"`
	WorkID      int64  `json:"work_id,omitempty"`
	Incremental bool   `json:"incremental"`
	// FailedOnly 是旧客户端仍在发送的字段，和 Incremental 等价。
	FailedOnly bool `json:"failed_only"`
	ScanFirst  bool `json:"scan_first"`
	Parallel   int  `json:"parallel"`
}

func (r scrapeBatchRequest) incremental() bool { return r.Incremental || r.FailedOnly }

type scrapeBatchStatus struct {
	ID          string `json:"id"`
	ContentType string `json:"content_type"`
	WorkID      int64  `json:"work_id,omitempty"`
	Incremental bool   `json:"incremental"`
	Scanning    bool   `json:"scanning,omitempty"`
	Automatic   bool   `json:"automatic,omitempty"`
	Cancelled   bool   `json:"cancelled,omitempty"`
	Running     bool   `json:"running"`
	Total       int    `json:"total"`
	Done        int    `json:"done"`
	Matched     int    `json:"matched"`
	Missed      int    `json:"missed"`
	Failed      int    `json:"failed"`
	Skipped     int    `json:"skipped"`
	Active      int    `json:"active"`
	Current     string `json:"current,omitempty"`
	Error       string `json:"error,omitempty"`
}

type scrapeOutcome int

const (
	scrapeMatched scrapeOutcome = iota
	scrapeMissed
	scrapeFailed
	scrapeSkipped
)

type scrapeBatch struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	status scrapeBatchStatus
	next   int
	active map[int]string
}

func (b *scrapeBatch) snapshot() scrapeBatchStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	status := b.status
	status.Active = len(b.active)
	for _, title := range b.active {
		if title != "" {
			status.Current = title
			break
		}
	}
	return status
}

func scrapeFailureReason(reason string, failures []string, err error) string {
	if err != nil {
		return err.Error()
	}
	if len(failures) > 0 {
		return reason + " · " + strings.Join(failures, "；")
	}
	return reason
}

func (s *Server) recordScrapeResult(ctx context.Context, target catalog.ScrapeTarget, reason string) error {
	err := s.catalog.SaveScrapeResult(ctx, target, reason)
	if err != nil {
		s.logger.Error("更新刮削失败记录出错", "category", "plugin", "work_id", target.WorkID,
			"track_id", target.TrackID, "err", err)
	}
	return err
}

func (s *Server) scrapeBatchStatus(w http.ResponseWriter, r *http.Request) {
	s.scrapeMu.Lock()
	defer s.scrapeMu.Unlock()
	batches := make([]scrapeBatchStatus, 0, len(s.scrapeBatches))
	for _, batch := range s.scrapeBatches {
		batches = append(batches, batch.snapshot())
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"batches": batches})
}

func setBookFailureName(item *catalog.ScrapeFailure, work catalog.Work, rules []compiledScrapeNameRule) {
	item.Title, item.Author, item.Narrator = work.Title, work.Author, work.Narrator
	if names := workScrapeNameQueries(work, rules); len(names) > 0 {
		name := names[0]
		item.Title = name.Title
		if name.Author != "" {
			item.Author = name.Author
		}
		if name.Narrator != "" {
			item.Narrator = name.Narrator
		}
	}
}

func (s *Server) listScrapeFailures(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	contentType, valid := catalog.ParseContentType(query.Get("content_type"))
	var workID int64
	if raw := query.Get("work_id"); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			workID = id
		} else {
			valid = false
		}
	}
	if !valid {
		writeError(w, 400, "bad_request", "invalid scrape failure filters")
		return
	}
	failures, err := s.catalog.ScrapeFailures(r.Context(), contentType, workID)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load scrape failures")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if contentType == catalog.ContentAudiobook {
		var rules []compiledScrapeNameRule
		if current := s.bookNameRules.Load(); current != nil {
			rules = *current
		}
		for i := range failures {
			f := &failures[i]
			setBookFailureName(f, catalog.Work{ContentType: contentType, Title: f.Title, Author: f.Author, Narrator: f.Narrator, RelPath: f.RelPath}, rules)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"content_type": contentType, "failures": failures})
}

func (s *Server) startScrapeBatch(w http.ResponseWriter, r *http.Request) {
	var req scrapeBatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	contentType, valid := catalog.ParseContentType(req.ContentType)
	if !valid || (req.ScanFirst && req.WorkID != 0) || req.WorkID < 0 || req.Parallel < 0 || req.Parallel > 32 || req.PluginID < 0 {
		writeError(w, 400, "bad_request", "invalid scrape batch options")
		return
	}
	ctx := r.Context()
	if req.WorkID > 0 {
		work, err := s.catalog.GetWork(ctx, req.WorkID)
		if errors.Is(err, catalog.ErrNotFound) || (err == nil && work.ContentType != contentType) {
			writeError(w, 404, "not_found", "work does not exist")
			return
		}
		if err != nil {
			writeError(w, 500, "internal_error", "could not load work")
			return
		}
	}
	enabled, err := s.catalog.EnabledPlugins(ctx)
	if err != nil {
		writeError(w, 500, "internal_error", "could not load plugins")
		return
	}
	var selected bool
	for _, p := range enabled {
		if p.ContentType == contentType && (req.PluginID == p.ID || req.PluginID == 0) {
			selected = true
			break
		}
	}
	if !selected {
		writeError(w, 400, "no_scrape_plugin", "没有适用的已启用刮削插件")
		return
	}
	var providers []catalog.Plugin
	parallel := 1
	if contentType == catalog.ContentMusic {
		providers = musicScrapePlugins(enabled, req.scrapeOptions)
		parallel = max(req.Parallel, 1)
	} else {
		providers = workScrapePlugins(enabled, contentType, req.scrapeOptions)
	}
	rules, ok := s.readScrapeNameRules(w, r, contentType)
	if !ok {
		return
	}
	req.nameRules = rules
	batch := s.reserveScrape(scrapeBatchStatus{ContentType: contentType, WorkID: req.WorkID, Incremental: req.incremental(), Scanning: req.ScanFirst})
	if batch == nil {
		writeError(w, 409, "scrape_running", "已有刮削正在进行")
		return
	}
	if req.ScanFirst {
		writeJSON(w, http.StatusAccepted, batch.snapshot())
		s.launchScrape(func() {
			ctx := batch.ctx
			sources, err := s.catalog.ListSources(ctx)
			if err != nil {
				batch.finishScan(err)
				return
			}
			for _, source := range sources {
				if source.Enabled && source.ContentType == contentType {
					if err := s.scanLibrary(ctx, source.ID); err != nil {
						batch.finishScan(err)
						return
					}
				}
			}
			targets, err := s.catalog.ScrapeTargets(ctx, contentType, 0, req.incremental())
			if err != nil {
				batch.finishScan(err)
				return
			}
			batch.setTotal(len(targets))
			s.runScrapeBatch(batch, targets, providers, req.scrapeOptions, parallel)
		})
		return
	}
	targets, err := s.catalog.ScrapeTargets(batch.ctx, contentType, req.WorkID, req.incremental())
	if err != nil {
		batch.finishScan(err)
		writeError(w, 500, "internal_error", "could not load scrape targets")
		return
	}
	batch.setTotal(len(targets))
	writeJSON(w, http.StatusAccepted, batch.snapshot())
	s.launchScrape(func() { s.runScrapeBatch(batch, targets, providers, req.scrapeOptions, parallel) })
}

var errScrapeBusy = errors.New("已有刮削正在进行")

// 扫描和刮削共用同一任务位置，避免同步期间另一个批次抢先启动。
func (s *Server) reserveScrape(status scrapeBatchStatus) *scrapeBatch {
	s.scrapeMu.Lock()
	defer s.scrapeMu.Unlock()
	if batch := s.scrapeBatches[status.ContentType]; batch != nil && batch.snapshot().Running {
		return nil
	}
	status.ID = time.Now().UTC().Format(time.RFC3339Nano)
	status.Running = true
	ctx, cancel := context.WithCancel(s.background)
	batch := &scrapeBatch{ctx: ctx, cancel: cancel, status: status, active: make(map[int]string)}
	s.scrapeBatches[status.ContentType] = batch
	return batch
}

func (b *scrapeBatch) setTotal(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status.Scanning = false
	b.status.Total = n
}

func (b *scrapeBatch) finishScan(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status.Scanning = false
	b.status.Running = false
	b.cancel()
	if err != nil && !b.status.Cancelled {
		b.status.Error = err.Error()
	}
}

func (s *Server) launchScrape(run func()) {
	if s.workers == nil {
		go run()
	} else {
		s.workers.Go(run)
	}
}

func (s *Server) scanAndScrape(ctx context.Context, id int64) (err error) {
	source, err := s.catalog.GetSource(ctx, id)
	if err != nil {
		return err
	}
	kind := source.ContentType
	batch := s.reserveScrape(scrapeBatchStatus{ContentType: kind, Scanning: true, Automatic: true})
	if batch == nil {
		return errScrapeBusy
	}
	defer func() {
		if err != nil {
			batch.finishScan(err)
		}
	}()
	if err = s.scanLibrary(ctx, id); err != nil {
		return err
	}
	return s.runPendingScrape(ctx, batch, source)
}

// runPendingScrape 消费扫描写入的待刮削队列：只有新增和替换过的音频会进来。
func (s *Server) runPendingScrape(ctx context.Context, batch *scrapeBatch, source catalog.Source) error {
	kind := source.ContentType
	targets, err := s.catalog.PendingScrapeTargets(ctx, kind, source.ID)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		batch.finishScan(nil)
		return nil
	}
	enabled, err := s.catalog.EnabledPlugins(ctx)
	if err != nil {
		return err
	}
	options := scrapeOptions{Fallback: true}
	for _, p := range enabled {
		if kind == catalog.ContentMusic && p.ContentType == kind && p.ScrapeDefault {
			options.PluginID = p.ID
			break
		}
	}
	providers := workScrapePlugins(enabled, kind, options)
	if kind == catalog.ContentMusic {
		providers = musicScrapePlugins(enabled, options)
	}
	if len(providers) == 0 {
		return errors.New("扫描完成，等待启用适用的刮削插件")
	}
	rules, err := s.loadScrapeNameRules(ctx, kind)
	if err != nil {
		return err
	}
	options.nameRules, err = compileScrapeNameRules(kind, rules)
	if err != nil {
		return err
	}
	batch.setTotal(len(targets))
	s.launchScrape(func() { s.runScrapeBatch(batch, targets, providers, options, 1) })
	return nil
}

// startPendingScrape 在手动扫描结束后立刻消费一次待刮削队列，不必等下一个定时周期。
// 只在媒体源开了「扫描后自动增量刮削」时调用；同类刮削正在运行时跳过，队列留给下一次。
func (s *Server) startPendingScrape(sourceID int64) {
	s.launchScrape(func() {
		ctx := s.background
		source, err := s.catalog.GetSource(ctx, sourceID)
		if err != nil {
			s.logger.Warn("读取媒体源失败，跳过自动增量刮削", "category", "library", "source_id", sourceID, "error", err.Error())
			return
		}
		batch := s.reserveScrape(scrapeBatchStatus{ContentType: source.ContentType, Automatic: true})
		if batch == nil {
			return
		}
		if err := s.runPendingScrape(ctx, batch, source); err != nil {
			batch.finishScan(err)
			s.logger.Warn("扫描后自动增量刮削失败", "category", "library", "source_id", sourceID, "error", err.Error())
		}
	})
}

// autoScrapeEnabled 报告该媒体源是否启用了「扫描后自动增量刮削」。
func (s *Server) autoScrapeEnabled(ctx context.Context, sourceID int64) bool {
	var enabled bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM maintenance_jobs
		WHERE key = 'scan:' || ? AND interval_minutes > 0 AND auto_scrape = 1
	)`, sourceID).Scan(&enabled)
	return err == nil && enabled
}

func (b *scrapeBatch) claim(total int) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.status.Cancelled || b.next >= total {
		return 0, false
	}
	index := b.next
	b.next++
	b.active[index] = ""
	return index, true
}

func (s *Server) runScrapeBatch(batch *scrapeBatch, targets []catalog.ScrapeTarget, providers []catalog.Plugin, options scrapeOptions, parallel int) {
	ctx := batch.ctx
	defer batch.cancel()
	status := batch.snapshot()
	failures := make([]*catalog.ScrapeFailure, len(targets))
	var workers sync.WaitGroup
	for range min(parallel, len(targets)) {
		workers.Go(func() {
			for ctx.Err() == nil {
				index, ok := batch.claim(len(targets))
				if !ok {
					return
				}
				target := targets[index]
				failure, outcome := s.scrapeBatchItem(ctx, target, status.ContentType, providers, options, func(title string) {
					batch.mu.Lock()
					batch.active[index] = title
					batch.mu.Unlock()
				})
				if ctx.Err() != nil {
					return
				}
				var saveErr error
				if outcome != scrapeSkipped {
					saveErr = s.recordScrapeResult(ctx, target, failure.Reason)
				}
				batch.mu.Lock()
				delete(batch.active, index)
				batch.status.Done++
				switch outcome {
				case scrapeMatched:
					batch.status.Matched++
				case scrapeMissed:
					batch.status.Missed++
				case scrapeFailed:
					batch.status.Failed++
				case scrapeSkipped:
					batch.status.Skipped++
				}
				if saveErr != nil {
					batch.status.Error = "无法保存部分刮削失败记录"
				}
				if failure.Reason != "" {
					failures[index] = &failure
				}
				batch.mu.Unlock()
			}
		})
	}
	workers.Wait()

	failedItems := make([]catalog.ScrapeFailure, 0)
	for _, failure := range failures {
		if failure != nil {
			failedItems = append(failedItems, *failure)
		}
	}

	batch.mu.Lock()
	defer batch.mu.Unlock()
	clear(batch.active)
	status = batch.status
	if !status.Cancelled && ctx.Err() != nil && status.Done < status.Total {
		status.Error = "服务端停止，批量刮削中断"
	}
	message := "批量刮削结束 · 失败列表"
	if status.Cancelled {
		message = "批量刮削已取消"
	}
	logger := s.logger.Info
	if len(failedItems) > 0 || status.Error != "" {
		logger = s.logger.Warn
	}
	logger(message, "category", "plugin", "batch_id", status.ID, "content_type", status.ContentType,
		"work_id", status.WorkID, "incremental", status.Incremental, "total", status.Total, "done", status.Done,
		"matched", status.Matched, "missed", status.Missed, "failed", status.Failed, "skipped", status.Skipped,
		"error", status.Error, "failed_items", failedItems)
	status.Running = false
	batch.status = status
}

func (s *Server) scrapeBatchItem(ctx context.Context, target catalog.ScrapeTarget, contentType string, providers []catalog.Plugin, options scrapeOptions, onTitle func(string)) (catalog.ScrapeFailure, scrapeOutcome) {
	item := catalog.ScrapeFailure{ScrapeTarget: target}
	work, err := s.catalog.GetWork(ctx, target.WorkID)
	if errors.Is(err, catalog.ErrNotFound) || (err == nil && work.ContentType != contentType) {
		return item, scrapeSkipped
	}
	if err != nil {
		item.Reason = err.Error()
		return item, scrapeFailed
	}
	item.Author = work.Author
	if contentType == catalog.ContentMusic {
		track, err := s.catalog.GetTrack(ctx, target.TrackID)
		if errors.Is(err, catalog.ErrNotFound) || (err == nil && track.WorkID != work.ID) {
			return item, scrapeSkipped
		}
		if err != nil {
			item.Reason = err.Error()
			return item, scrapeFailed
		}
		item.Title, item.File, item.Album = displayTrackTitle(track.FilePath, track.Title), filepath.Base(track.FilePath), work.Title
		onTitle(item.Title)
		result, err := s.scrapeMusic(ctx, track, work, providers, options.nameRules)
		if result.Matched {
			return item, scrapeMatched
		}
		item.Reason = scrapeFailureReason(result.Reason, result.Failures, err)
		if err == nil && len(result.Failures) == 0 {
			return item, scrapeMissed
		}
		return item, scrapeFailed
	}

	setBookFailureName(&item, work, options.nameRules)
	onTitle(item.Title)
	candidates, failures, custom := s.scrapeWorkCandidates(ctx, work, providers, options)
	if len(candidates) == 0 {
		item.Reason = scrapeFailureReason("没有匹配的有声书", failures, nil)
		if len(failures) == 0 {
			return item, scrapeMissed
		}
		return item, scrapeFailed
	}
	latest, err := s.catalog.GetWork(ctx, work.ID)
	if errors.Is(err, catalog.ErrNotFound) || (err == nil && latest.ContentType != contentType) {
		return item, scrapeSkipped
	}
	if err != nil {
		item.Reason = err.Error()
		return item, scrapeFailed
	}
	scoringWork := latest
	best, reason, err := s.settleScrapeCandidate(ctx, scoringWork, providers, candidates, custom)
	if err != nil {
		item.Reason = err.Error()
		return item, scrapeFailed
	}
	if custom != nil && custom.Narrator != "" && strings.TrimSpace(best.Narrator) == "" {
		// 插件普遍不给演播字段，同名多版本时按标题和简介自动挑一部，别再整批卡在人工选择。
		s.logger.Info("候选缺少演播署名，按标题和简介自动选择", "category", "plugin", "work_id", work.ID,
			"title", work.Title, "narrator", custom.Narrator, "candidate", best.Title)
	}
	if reason != "" {
		item.Reason = reason
		if reason == "有多个同名候选，无法核对演播署名，请手动选择" {
			return item, scrapeMissed
		}
		return item, scrapeFailed
	}
	// 应用前再确认作品没有被并发改过。
	current, err := s.catalog.GetWork(ctx, work.ID)
	if errors.Is(err, catalog.ErrNotFound) || (err == nil && current.ContentType != contentType) {
		return item, scrapeSkipped
	}
	if err != nil {
		item.Reason = err.Error()
		return item, scrapeFailed
	}
	if current.Title != work.Title || current.Title != latest.Title || current.Narrator != latest.Narrator || current.Author != latest.Author {
		item.Reason = "作品资料在刮削期间已更新"
		return item, scrapeFailed
	}
	latest = current
	_, err = s.applyWorkScrape(ctx, latest, scrapeWorkUpdate{
		Title: best.Title, Author: best.Author, Narrator: best.Narrator, Summary: best.Summary, CoverURL: best.CoverURL, ReferenceOnly: best.ReferenceOnly,
	}, custom)
	if err != nil {
		item.Reason = err.Error()
		return item, scrapeFailed
	}
	return item, scrapeMatched
}

// settleScrapeCandidate 选出一条最终要应用的候选；reason 非空表示这次不能自动应用。
// 批量刮削和「刮削插件」页签里的单本测试共用这段逻辑，保证两边结论一致。
func (s *Server) settleScrapeCandidate(ctx context.Context, work catalog.Work, providers []catalog.Plugin, candidates []plugin.Candidate, custom *plugin.Query) (plugin.Candidate, string, error) {
	if len(candidates) == 0 {
		return plugin.Candidate{}, "", nil
	}
	scoring := work
	if custom != nil {
		scoring.Title = custom.Title
		if custom.Narrator != "" {
			scoring.Narrator = custom.Narrator
		}
	}
	best := bestWorkScrapeCandidate(scoring, candidates)
	title, credit := audiobookCompatibilityLookup(work.Title, work.Narrator)
	if custom == nil && len(candidates) > 1 && title != strings.TrimSpace(work.Title) &&
		!similarScrapeCredit(normalizeScrapeScore(best.Narrator), normalizeScrapeScore(credit)) {
		for _, p := range providers {
			if !supportsAudiobookCreditLookup(p) ||
				!slices.ContainsFunc(candidates, func(c plugin.Candidate) bool { return c.Plugin == p.Name }) {
				continue
			}
			verified, err := s.scrapeAudiobookByCredit(ctx, work, p, title, credit)
			if err != nil {
				return best, "", err
			}
			if verified == nil {
				return best, "有多个同名候选，无法核对演播署名，请手动选择", nil
			}
			best = *verified
			break
		}
	}
	if custom == nil && !sameScrapeTitle(work.Title, best.Title) {
		return best, "作品资料在刮削期间已更新", nil
	}
	return best, "", nil
}

// 同分时按固定来源优先级挑选：评分只说明像不像，同分时由来源决定谁更可信，
// 不跟着插件返回顺序或响应快慢变化。新插件返回短别名，旧插件仍可能返回原名。
// 这里用转义写法保存，避免源码里直接出现平台名。
var scrapePlatformOrder = []string{
	"\u559c\u9a6c\u62c9\u96c5",
	"\u61d2\u4eba\u542c\u4e66",
	"\u8d77\u70b9\u542c\u4e66",
	"\u873b\u8713 FM",
	"\u732b\u8033 FM",
	"\u6a0a\u767b\u8bb2\u4e66",
	"\u8c46\u74e3\u8bfb\u4e66",
}
var scrapePlatformAliases = []string{
	"\u559c\u5c71",
	"\u61d2\u542c",
	"\u8d77\u5377",
	"\u9752\u8713",
	"\u72f8\u8033",
	"\u6a0a\u8bb2",
	"\u8c46\u8bfb",
}

func scrapePlatformRank(name string) int {
	for i, known := range scrapePlatformOrder {
		if strings.HasPrefix(name, known) || strings.HasPrefix(name, scrapePlatformAliases[i]) {
			return i
		}
	}
	return len(scrapePlatformOrder)
}

func bestWorkScrapeCandidate(work catalog.Work, candidates []plugin.Candidate) plugin.Candidate {
	best := candidates[0]
	score := -1
	rank := len(scrapePlatformOrder) + 1
	for _, c := range candidates {
		points := c.MatchScore
		if points == 0 {
			points = bookMatchScore(work.Title, work.Narrator, c)
		}
		current := scrapePlatformRank(c.Plugin)
		if points > score || (points == score && current < rank) {
			best, score, rank = c, points, current
		}
	}
	return best
}

// mentionsScrapeCredit 判断候选的标题或简介是否提到已知演播账号（narrator 已归一化）。
func mentionsScrapeCredit(c plugin.Candidate, narrator string) bool {
	return narrator != "" && (strings.Contains(normalizeScrapeScore(c.Title), narrator) ||
		strings.Contains(normalizeScrapeScore(c.Summary), narrator))
}

func normalizeScrapeScore(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune("-_·:：,，.。!！?？'\"“”‘’()（）【】[]/\\|", r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

func similarScrapeCredit(a, b string) bool {
	return a != "" && b != "" && (strings.Contains(a, b) || strings.Contains(b, a))
}

func (s *Server) cancelScrapeBatch(w http.ResponseWriter, r *http.Request) {
	s.scrapeMu.Lock()
	defer s.scrapeMu.Unlock()
	for _, b := range s.scrapeBatches {
		if b.snapshot().ID != r.PathValue("batch") {
			continue
		}
		b.mu.Lock()
		if b.status.Running {
			b.status.Cancelled = true
			b.cancel()
		}
		b.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeError(w, 404, "not_found", "scrape batch not found")
}
