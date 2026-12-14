package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

type scrapeNameBlock struct {
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
}

type scrapeNameRule []scrapeNameBlock

type compiledScrapeNameRule struct {
	pattern       *regexp.Regexp
	fields        []string
	withoutAuthor *compiledScrapeNameRule
}

func compileScrapeNameRules(contentType string, rules []scrapeNameRule) ([]compiledScrapeNameRule, error) {
	if len(rules) > 20 {
		return nil, errors.New("每种媒体最多保存 20 条匹配规则")
	}
	compiled := make([]compiledScrapeNameRule, 0, len(rules))
	for i, rule := range rules {
		matcher, err := compileScrapeNameRule(contentType, rule)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条规则：%w", i+1, err)
		}
		// 允许「书名-作者-演播者」中的作者和一个分隔符一起省略。
		if contentType == catalog.ContentAudiobook && len(rule) == 5 && rule[0].Kind == "title" &&
			rule[1].Kind == "literal" && rule[2].Kind == "author" && rule[3] == rule[1] && rule[4].Kind == "narrator" {
			shorter, err := compileScrapeNameRule(contentType, scrapeNameRule{rule[0], rule[1], rule[4]})
			if err != nil {
				return nil, err
			}
			matcher.withoutAuthor = &shorter
		}
		compiled = append(compiled, matcher)
	}
	return compiled, nil
}

func compileScrapeNameRule(contentType string, rule scrapeNameRule) (compiledScrapeNameRule, error) {
	var matcher compiledScrapeNameRule
	if len(rule) > 24 {
		return matcher, errors.New("每条规则最多包含 24 个匹配字段")
	}
	var pattern strings.Builder
	pattern.WriteString("(?s)^")
	seen := make(map[string]bool)
	needsSeparator := false
	for _, block := range rule {
		if block.Kind == "literal" {
			if block.Text == "" || len([]rune(block.Text)) > 80 {
				return matcher, errors.New("分隔文本须包含 1 到 80 个字符")
			}
			if contentType == catalog.ContentAudiobook && strings.TrimSpace(block.Text) == "-" {
				// 目录名里的连接符两侧可能有空格，也可能完全没有。
				pattern.WriteString(`\s*[-–—]\s*`)
			} else {
				pattern.WriteString(regexp.QuoteMeta(block.Text))
			}
			needsSeparator = false
			continue
		}
		if needsSeparator {
			return matcher, errors.New("两个字段或通配符之间需要添加分隔文本")
		}
		needsSeparator = true
		if block.Kind == "wildcard" {
			pattern.WriteString(".*?")
			continue
		}
		if block.Kind != "title" &&
			!(contentType == catalog.ContentAudiobook && (block.Kind == "author" || block.Kind == "narrator")) &&
			!(contentType == catalog.ContentMusic && block.Kind == "artist") {
			return matcher, errors.New("规则包含不适用于该媒体类型的匹配字段")
		}
		if seen[block.Kind] && block.Kind != "artist" {
			return matcher, errors.New("标题、作者和演播者各只能使用一次")
		}
		seen[block.Kind] = true
		if block.Kind == "author" {
			// 作者只用于补全资料，允许文件名里留空。
			pattern.WriteString("(.*?)")
		} else {
			pattern.WriteString("(.+?)")
		}
		matcher.fields = append(matcher.fields, block.Kind)
	}
	if !seen["title"] {
		return matcher, errors.New("规则必须包含书名或歌名")
	}
	pattern.WriteString("$")
	var err error
	matcher.pattern, err = regexp.Compile(pattern.String())
	return matcher, err
}

// 目录名常在字段两侧混用括号和连接符，拆出来的值要清掉这些残留。
func cleanScrapeField(value string) string {
	return strings.TrimSpace(strings.Trim(value, " \t\r\n-–—_·:：,，.。;；、|｜丨()（）[]【】<>《》\"“”'‘’"))
}

func (rule compiledScrapeNameRule) match(name string) (plugin.Query, bool) {
	var query plugin.Query
	match := rule.pattern.FindStringSubmatch(strings.TrimSpace(name))
	if match == nil {
		return query, false
	}
	var artists []string
	for i, field := range rule.fields {
		value := cleanScrapeField(match[i+1])
		if value == "" && field != "author" {
			return plugin.Query{}, false
		}
		switch field {
		case "title":
			query.Title = value
		case "author":
			query.Author = value
		case "narrator":
			query.Narrator = value
		case "artist":
			artists = append(artists, value)
		}
	}
	if len(artists) > 0 {
		query.Author = musicCreditForQuery(strings.Join(artists, " & "))
	}
	return query, true
}

func scrapeNameQueries(rules []compiledScrapeNameRule, names ...string) []plugin.Query {
	if len(rules) == 0 {
		return nil
	}
	var queries []plugin.Query
	seen := make(map[plugin.Query]bool)
	for _, rule := range rules {
		for _, name := range names {
			query, ok := rule.match(name)
			if ok && !seen[query] {
				queries = append(queries, query)
				seen[query] = true
			}
		}
	}
	return queries
}

// 预览和失败列表也按规则拆分原始目录名，不在读取资料时写库。
func (s *Server) displayBookName(title, author, narrator string) (string, string, string) {
	var rules []compiledScrapeNameRule
	if current := s.bookNameRules.Load(); current != nil {
		rules = *current
	}
	names := workScrapeNameQueries(catalog.Work{Title: title, Author: author, Narrator: narrator, ContentType: catalog.ContentAudiobook}, rules)
	if len(names) == 0 {
		return title, author, narrator
	}
	name := names[0]
	if author == "" {
		author = name.Author
	}
	if narrator == "" {
		narrator = name.Narrator
	}
	return name.Title, author, narrator
}

var (
	bookNameSuffix     = regexp.MustCompile(`^(.+?)\s*[-–—]\s*([\p{Han}]{2,5})$`)
	bookEditionSuffix  = regexp.MustCompile(`完结|全集|更新|尊享|会员|双播|多人剧|广播剧|有声书|系列|番外|结局|前传|后传|续集|终章|第.+[季卷部集章]|[季卷部册集篇版]$`)
	bookSubtitlePrefix = regexp.MustCompile(`[0-9]$`)
)

// 无规则时只推断短中文署名，保留卷号、版本和数字后的分卷标题。
func inferredBookName(work catalog.Work) (plugin.Query, bool) {
	m := bookNameSuffix.FindStringSubmatch(strings.TrimSpace(work.Title))
	if m == nil || bookEditionSuffix.MatchString(m[2]) || m[2] == strings.TrimSpace(work.Author) {
		return plugin.Query{}, false
	}
	title := strings.TrimSpace(m[1])
	if !strings.ContainsFunc(title, func(r rune) bool { return unicode.Is(unicode.Han, r) }) ||
		(bookSubtitlePrefix.MatchString(title) && work.Narrator != m[2]) ||
		(work.Narrator != "" && !strings.HasSuffix(work.Narrator, m[2])) {
		return plugin.Query{}, false
	}
	return plugin.Query{Title: title, Narrator: m[2]}, true
}

func workScrapeNameQueries(work catalog.Work, rules []compiledScrapeNameRule) []plugin.Query {
	names := []string{work.Title}
	folder := filepath.Base(work.RelPath)
	if folder != "." && folder != string(filepath.Separator) && folder != work.Title {
		names = append(names, folder)
	}
	queries := scrapeNameQueries(rules, names...)
	// 多条规则同时命中时，不让宽泛规则把已经识别的作者拼回书名或演播账号。
	if len(queries) > 1 && work.ContentType == catalog.ContentAudiobook {
		for _, parsed := range queries {
			if parsed.Author == "" || parsed.Narrator == "" {
				continue
			}
			queries = slices.DeleteFunc(queries, func(q plugin.Query) bool {
				if q.Author != "" {
					return false
				}
				return (q.Title != parsed.Title && strings.Contains(q.Title, parsed.Author)) ||
					(q.Narrator != parsed.Narrator && strings.Contains(q.Narrator, parsed.Author))
			})
			break
		}
	}
	// 仅在显式规则都不匹配时尝试省略作者，避免把后两段当成一个账号。
	if len(queries) == 0 {
		for _, rule := range rules {
			if rule.withoutAuthor != nil {
				if fallback := scrapeNameQueries([]compiledScrapeNameRule{*rule.withoutAuthor}, names...); len(fallback) > 0 {
					return fallback
				}
			}
		}
	}
	if work.ContentType != catalog.ContentAudiobook || len(queries) > 0 {
		return queries
	}
	// 未配置规则时，也能识别常见的「书名 - 作者 - 演播者」，避免把后两段当成一个账号。
	parts := strings.Split(work.Title, " - ")
	if len(parts) == 3 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[2]) != "" {
		return []plugin.Query{{Title: strings.TrimSpace(parts[0]), Author: strings.TrimSpace(parts[1]), Narrator: strings.TrimSpace(parts[2])}}
	}
	if inferred, ok := inferredBookName(work); ok {
		return []plugin.Query{inferred}
	}
	return nil
}

func (s *Server) loadScrapeNameRules(ctx context.Context, contentType string) ([]scrapeNameRule, error) {
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT rules FROM scrape_name_rules WHERE content_type = ?", contentType).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return []scrapeNameRule{}, nil
	}
	if err != nil {
		return nil, err
	}
	var rules []scrapeNameRule
	err = json.Unmarshal([]byte(data), &rules)
	return rules, err
}

func (s *Server) readScrapeNameRules(w http.ResponseWriter, r *http.Request, contentType string) ([]compiledScrapeNameRule, bool) {
	rules, err := s.loadScrapeNameRules(r.Context(), contentType)
	if err == nil {
		var compiled []compiledScrapeNameRule
		compiled, err = compileScrapeNameRules(contentType, rules)
		if err == nil {
			return compiled, true
		}
	}
	s.logger.Error("读取刮削匹配规则失败", "content_type", contentType, "err", err)
	writeError(w, 500, "internal_error", "could not load scrape name rules")
	return nil, false
}

func (s *Server) scrapeNameRules(w http.ResponseWriter, r *http.Request) {
	kind, ok := catalog.ParseContentType(r.PathValue("type"))
	if !ok {
		writeError(w, 400, "bad_request", "invalid content type")
		return
	}
	type payload struct {
		Rules []scrapeNameRule `json:"rules"`
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		rules, err := s.loadScrapeNameRules(ctx, kind)
		if err != nil {
			writeError(w, 500, "internal_error", "could not load scrape name rules")
			return
		}
		writeJSON(w, 200, payload{Rules: rules})
		return
	}

	var body payload
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Rules == nil {
		writeError(w, 400, "bad_request", "rules must be an array")
		return
	}
	compiled, err := compileScrapeNameRules(kind, body.Rules)
	if err != nil {
		writeError(w, 400, "invalid_scrape_name_rule", err.Error())
		return
	}
	data, err := json.Marshal(body.Rules)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `INSERT INTO scrape_name_rules(content_type, rules) VALUES (?, ?)
			ON CONFLICT(content_type) DO UPDATE SET rules = excluded.rules`, kind, string(data))
	}
	if err != nil {
		writeError(w, 500, "internal_error", "could not save scrape name rules")
		return
	}
	if kind == catalog.ContentAudiobook {
		s.bookNameRules.Store(&compiled)
	}
	writeJSON(w, 200, body)
}
