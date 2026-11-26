package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"croon/server/internal/catalog"
)

// 插件协议（最小版）：服务端 POST {base_url}/scrape，
// 请求体 {"title","author"}，响应 {"candidates":[{...}]}。
// 插件是独立进程，怎么实现随它，只要满足这个契约。

type Query struct {
	Title  string `json:"title"`
	Author string `json:"author"`
}

type Candidate struct {
	Plugin   string `json:"plugin"`
	Title    string `json:"title"`
	Author   string `json:"author"`
	Narrator string `json:"narrator"`
	Summary  string `json:"summary"`
	CoverURL string `json:"cover_url"`
}

type Client struct {
	http *http.Client
}

func NewClient() *Client {
	return &Client{http: &http.Client{Timeout: 15 * time.Second}}
}

func (c *Client) Scrape(ctx context.Context, p catalog.Plugin, q Query) ([]Candidate, error) {
	body, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.BaseURL+"/scrape", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "croon-server/1")
	if p.Token != "" {
		req.Header.Set("Authorization", "Bearer "+p.Token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("plugin %s returned %d", p.Name, resp.StatusCode)
	}

	var payload struct {
		Candidates []Candidate `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("plugin %s returned invalid JSON: %w", p.Name, err)
	}

	for i := range payload.Candidates {
		payload.Candidates[i].Plugin = p.Name
	}
	return payload.Candidates, nil
}

// ScrapeAll 并发问所有启用的插件，单个插件失败不影响其它。
func (c *Client) ScrapeAll(ctx context.Context, plugins []catalog.Plugin, q Query) ([]Candidate, []string) {
	type result struct {
		items []Candidate
		err   error
		name  string
	}

	results := make(chan result, len(plugins))
	for _, p := range plugins {
		go func(p catalog.Plugin) {
			items, err := c.Scrape(ctx, p, q)
			results <- result{items: items, err: err, name: p.Name}
		}(p)
	}

	all := []Candidate{}
	failures := []string{}
	for range plugins {
		r := <-results
		if r.err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", r.name, r.err))
			continue
		}
		all = append(all, r.items...)
	}
	return all, failures
}

var ErrNoPlugins = errors.New("no scrape plugins are enabled")
