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
		points = 56
	case similarScrapeCredit(normalizeScrapeScore(c.Title), wanted):
		points = 52
	}
	actual := normalizeScrapeScore(c.Narrator)
	publisher := normalizeScrapeScore(c.Publisher)
	// 发布账号和演播者一致时，服务端会据此补全演播署名，排序也要按同一规则计分。
	// 标题里提取出的演播名（如“周帅领衔”）不能挡住账号本身与演播署名一致。
	if voice != "" && publisher == voice && actual != voice {
		actual = voice
	}
	switch {
	case voice == "":
		// 未指定演播时把演播权重让给书名，最高仍为 100。
		points = points * 79 / 60
	case actual == voice:
		points += 19
	case similarScrapeCredit(actual, voice):
		points += 11
	case actual == "" && mentionsScrapeCredit(c, voice):
		points += 7
	}
	if strings.TrimSpace(c.Summary) != "" {
		points += 2
	}
	// 封面与演播署名同等重要：缺封面的结果不能压过有封面的完整结果。
	if strings.TrimSpace(c.CoverURL) != "" {
		points += 19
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
		c     plugin.Candidate
		name  *plugin.Query
		voice string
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
			hits = append(hits, hit{c, r.name, voice})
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
		// 演播字段为空不等于署名不符：发布账号或标题已经点明这位演播者的候选要保留，
		// 后续 matchNamedCandidates 会据此补全演播署名。
		if verified && hit.c.Narrator == "" && !hit.c.ReferenceOnly &&
			!candidateCreditsVoice(hit.c, hit.voice) {
			continue
		}
		if len(items) == 0 {
			name = hit.name
		}
		items = append(items, hit.c)
	}
	return items, failures, name
}

// candidateCreditsVoice 判断演播字段为空的候选是否能通过发布账号或标题确认演播者。
// 规则与 bookMatchScore 一致：发布账号和演播署名相同就按同一位演播者处理。
func candidateCreditsVoice(c plugin.Candidate, voice string) bool {
	if voice == "" {
		return false
	}
	if normalizeScrapeScore(c.Publisher) == normalizeScrapeScore(voice) {
		return true
	}
	return titleNamesCredit(c.Title, voice)
}
