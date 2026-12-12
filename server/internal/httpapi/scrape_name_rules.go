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
	"strings"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

type scrapeNameBlock struct {
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
}

type scrapeNameRule []scrapeNameBlock

type compiledScrapeNameRule struct {
	pattern *regexp.Regexp
	fields  []string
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
			pattern.WriteString(regexp.QuoteMeta(block.Text))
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
		pattern.WriteString("(.+?)")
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

func (rule compiledScrapeNameRule) match(name string) (plugin.Query, bool) {
	var query plugin.Query
	match := rule.pattern.FindStringSubmatch(strings.TrimSpace(name))
	if match == nil {
		return query, false
	}
	var artists []string
	for i, field := range rule.fields {
		value := strings.TrimSpace(match[i+1])
		if value == "" {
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

func workScrapeNameQueries(work catalog.Work, rules []compiledScrapeNameRule) []plugin.Query {
	if len(rules) == 0 {
		return nil
	}
	folder := filepath.Base(work.RelPath)
	if folder == "." || folder == string(filepath.Separator) || folder == work.Title {
		return scrapeNameQueries(rules, work.Title)
	}
	return scrapeNameQueries(rules, work.Title, folder)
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
	if _, err := compileScrapeNameRules(kind, body.Rules); err != nil {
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
	writeJSON(w, 200, body)
}
