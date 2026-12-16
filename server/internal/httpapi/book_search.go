package httpapi

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

// 独立平台插件已按书名搜索，避免重复请求。
func bookTitleOnlySource(p catalog.Plugin) bool {
	switch p.OfficialID {
	case "croon-mao\u0065r-scraper", "croon-qingt\u0069ng-scraper", "croon-lanr\u0065n-scraper":
		return true
	}
	return false
}

// 只排除书名之外的解读、衍生节目，保留用户本来就搜索的作品。
func derivedBook(title, candidate string) bool {
	for _, marker := range []string{"深度解析", "解读", "解说", "精讲", "读后感", "同人", "番外", "前传", "续作", "续集"} {
		if strings.Contains(candidate, marker) && !strings.Contains(title, marker) {
			return true
		}
	}
	return false
}

// 作者不参加检索和排序。资料完整度只在匹配程度相近时影响结果。
func bookMatchScore(title, narrator string, c plugin.Candidate) int {
	wanted, voice := normalizeScrapeScore(title), normalizeScrapeScore(narrator)
	heading := c.Title
	if i := strings.IndexAny(heading, "|丨｜（(【"); i > 0 {
		heading = heading[:i]
	}
	points := 40
	switch {
	case normalizeScrapeScore(strings.Trim(strings.TrimSpace(heading), "《》")) == wanted:
		points = 60
	case normalizeScrapeScore(scrapeTitleKey(c.Title)) == wanted || numberedBook.MatchString(title) && matchesBookVolume(title, c.Title):
		points = 55
	case similarScrapeCredit(normalizeScrapeScore(c.Title), wanted):
		points = 50
	}
	actual := normalizeScrapeScore(c.Narrator)
	switch {
	case voice == "":
		points = points * 95 / 60
	case actual == voice:
		points += 35
	case similarScrapeCredit(actual, voice):
		points += 25
	case actual == "" && mentionsScrapeCredit(c, voice):
		points += 20
	}
	if strings.TrimSpace(c.Summary) != "" {
		points += 3
	}
	if strings.TrimSpace(c.CoverURL) != "" {
		points += 2
	}
	// 图书和讲书资料可以补缺，但不应凭封面和简介排在有声书版本之前。
	if c.ReferenceOnly {
		return points * 59 / 100
	}
	return points
}

// 全部来源并行查询，指定插件仍尊重原来的顺序回退。按配置顺序汇总，同分与响应快慢无关。
func (s *Server) scrapeWorkCandidates(ctx context.Context, work catalog.Work, sources []catalog.Plugin, request scrapeOptions) ([]plugin.Candidate, []string, *plugin.Query) {
	if work.ContentType != catalog.ContentAudiobook || len(sources) == 0 {
		return s.lookupWorkCandidates(ctx, work, sources, request)
	}
	type result struct {
		items    []plugin.Candidate
		failures []string
		name     *plugin.Query
	}
	groups := [][]catalog.Plugin{sources}
	if request.PluginID == 0 && len(sources) > 1 {
		groups = nil
		for _, p := range sources {
			groups = append(groups, []catalog.Plugin{p})
		}
	}
	results := make([]result, len(groups))
	s.bookSearchOnce.Do(func() { s.bookSearchSlots = make(chan struct{}, 8) })
	var wg sync.WaitGroup
	for i, group := range groups {
		select {
		case s.bookSearchSlots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, []string{ctx.Err().Error()}, nil
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-s.bookSearchSlots }()
			r := &results[i]
			r.items, r.failures, r.name = s.lookupWorkCandidates(ctx, work, group, request)
		}()
	}
	wg.Wait()
	var failures []string
	type hit struct {
		c    plugin.Candidate
		name *plugin.Query
	}
	var hits []hit
	verified := false
	for _, r := range results {
		failures = append(failures, r.failures...)
		title, voice := work.Title, work.Narrator
		if r.name != nil {
			title, voice = r.name.Title, r.name.Narrator
		}
		for _, c := range r.items {
			if c.MatchScore == 0 {
				c.MatchScore = bookMatchScore(title, voice, c)
			}
			if voice != "" && c.Narrator != "" {
				verified = true
			}
			hits = append(hits, hit{c, r.name})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		if a.c.MatchScore != b.c.MatchScore {
			return cmp.Compare(b.c.MatchScore, a.c.MatchScore)
		}
		// 同分按固定平台优先级排列，和最终选择保持同一套顺序。
		return cmp.Compare(scrapePlatformRank(a.c.Plugin), scrapePlatformRank(b.c.Plugin))
	})
	items := []plugin.Candidate{}
	var name *plugin.Query
	for _, hit := range hits {
		if verified && hit.c.Narrator == "" && !hit.c.ReferenceOnly {
			continue
		}
		if len(items) == 0 {
			name = hit.name
		}
		items = append(items, hit.c)
	}
	return items, failures, name
}
