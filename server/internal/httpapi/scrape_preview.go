package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

// scrapeTestWork 按正式刮削流程试刮一本书：只是返回候选和最终选择，不写入任何资料。
// 「刮削插件」页签里的单本测试用它，目的是能和刮削测试工具逐本对比。
func (s *Server) scrapeTestWork(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title    string `json:"title"`
		Author   string `json:"author"`
		Narrator string `json:"narrator"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "title is required")
		return
	}
	// 与扫描结果一致：Title 就是目录名，作者和演播可以为空。
	work := catalog.Work{
		Title:       title,
		Author:      strings.TrimSpace(body.Author),
		Narrator:    strings.TrimSpace(body.Narrator),
		ContentType: catalog.ContentAudiobook,
	}

	plugins, err := s.catalog.EnabledPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load plugins")
		return
	}
	options := scrapeOptions{Fallback: true}
	providers := workScrapePlugins(plugins, work.ContentType, options)
	if len(providers) == 0 {
		writeError(w, http.StatusConflict, "no_scrape_plugin", "没有适用的刮削插件")
		return
	}
	rules, err := s.loadScrapeNameRules(r.Context(), work.ContentType)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load scrape name rules")
		return
	}
	options.nameRules, err = compileScrapeNameRules(work.ContentType, rules)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_scrape_name_rule", err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	start := time.Now()
	candidates, failures, custom := s.scrapeWorkCandidates(ctx, work, providers, options)
	query := work
	if custom != nil {
		query.Title = custom.Title
		if custom.Narrator != "" {
			query.Narrator = custom.Narrator
		}
	}

	outcome, reason := "matched", ""
	best := plugin.Candidate{}
	if len(candidates) == 0 {
		reason = scrapeFailureReason("没有匹配的有声书", failures, nil)
		outcome = "missed"
		if len(failures) > 0 {
			outcome = "failed"
		}
	} else {
		best, reason, err = s.settleScrapeCandidate(ctx, work, providers, candidates, custom)
		if err != nil {
			outcome, reason = "failed", err.Error()
		} else if reason != "" {
			outcome = "missed"
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"title":      query.Title,
		"narrator":   query.Narrator,
		"candidates": candidates,
		"failures":   failures,
		"outcome":    outcome,
		"reason":     reason,
		"best":       best,
		"ms":         time.Since(start).Milliseconds(),
	})
}
