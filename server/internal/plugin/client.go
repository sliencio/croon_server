package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"

	"croon/server/internal/catalog"
)

// 插件协议（最小版）：服务端 POST {base_url}/scrape，
// 请求体 {"title","author"}，响应 {"candidates":[{...}]}。
// 插件是独立进程，怎么实现随它，只要满足这个契约。
//
// WASM 插件走另一套进程内协议，见 wasm.go。

type Query struct {
	Title         string `json:"title"`
	Author        string `json:"author,omitempty"`
	ContentType   string `json:"content_type,omitempty"`
	Album         string `json:"album,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	Compatibility bool   `json:"compatibility,omitempty"`
	Narrator      string `json:"narrator,omitempty"`
}

type Candidate struct {
	ReferenceOnly   bool   `json:"reference_only,omitempty"`
	MatchScore      int    `json:"match_score,omitempty"`
	Publisher       string `json:"publisher,omitempty"`
	Plugin          string `json:"plugin"`
	Title           string `json:"title"`
	Author          string `json:"author"`
	Narrator        string `json:"narrator"`
	Summary         string `json:"summary"`
	CoverURL        string `json:"cover_url"`
	ArtistAvatarURL string `json:"artist_avatar_url,omitempty"`
	Album           string `json:"album"`
	AlbumArtist     string `json:"album_artist"`
	AlbumID         string `json:"album_id"`
	Lyrics          string `json:"lyrics"`
	DurationMS      int64  `json:"duration_ms,omitempty"`
	Compatibility   bool   `json:"compatibility,omitempty"`
}

// Source 是一次刮削要用到的插件：HTTP 插件看 Plugin.BaseURL，
// WASM 插件看 Wasm（二进制）。
type Source struct {
	Plugin catalog.Plugin
	Wasm   []byte
}

type Client struct {
	http *http.Client

	// 以下字段由 wasm.go 使用，惰性初始化。
	rtOnce sync.Once
	rt     wazero.Runtime
	rtErr  error

	cacheMu sync.Mutex
	cache   map[int64]compiledEntry
	retired []wazero.CompiledModule

	states sync.Map // 实例名 -> *wasmHost
	seq    atomic.Uint64
}

func NewClient() *Client {
	return &Client{
		http:  &http.Client{Timeout: 15 * time.Second},
		cache: map[int64]compiledEntry{},
	}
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
		// 合并插件会在候选里带上具体平台名，保留它；旧插件没填时退回插件名。
		if payload.Candidates[i].Plugin == "" {
			payload.Candidates[i].Plugin = p.Name
		}
		payload.Candidates[i].MatchScore = 0
	}
	return payload.Candidates, nil
}

// ScrapeSource 按插件类型分发。
func (c *Client) ScrapeSource(ctx context.Context, src Source, q Query) ([]Candidate, error) {
	if src.Plugin.Kind == catalog.PluginKindWasm {
		return c.ScrapeWasm(ctx, src.Plugin, src.Wasm, q)
	}
	return c.Scrape(ctx, src.Plugin, q)
}

// ScrapeAll 并发问所有启用的插件，单个插件失败不影响其它。
func (c *Client) ScrapeAll(ctx context.Context, sources []Source, q Query) ([]Candidate, []string) {
	type result struct {
		items []Candidate
		err   error
		name  string
	}

	results := make(chan result, len(sources))
	for _, src := range sources {
		go func(src Source) {
			items, err := c.ScrapeSource(ctx, src, q)
			results <- result{items: items, err: err, name: src.Plugin.Name}
		}(src)
	}

	all := []Candidate{}
	failures := []string{}
	for range sources {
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
