package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"croon/server/internal/catalog"
)

// WASM 插件协议（v1）
//
// 服务端把插件放在 wazero 沙箱里跑，除下面这些 host 函数外没有任何系统能力：
//   croon.http_get(url_ptr, url_len) -> i64          返回 (ptr<<32 | len)，0 表示失败
//   croon.http_post(url_ptr, url_len, body_ptr, body_len, ctype_ptr, ctype_len) -> i64
//   croon.http_request(json_ptr, json_len) -> i64    结构化 HTTP 请求与响应
//   croon.http_request_batch(json_ptr, json_len) -> i64
//                                                    并发执行多个 HTTP 请求
//   croon.log(level, ptr, len)                       level: 0 debug 1 info 2 warn 3 error
//   croon.config() -> i64                            插件注册时的配置 JSON
//   croon.last_error() -> i64                        最近一次 host 调用的错误文本
//
// 插件需要导出：
//   memory                     线性内存
//   alloc(size i32) -> i32     在内存里预留 size 字节（也接受 malloc）
//   scrape(ptr i32, len i32) -> i64
//                              收到 {"title","author"}，返回 {"candidates":[...]}
//   _initialize()               可选；Go/TinyGo 的 reactor 模块用它初始化运行时
//
// 插件可以用 Go（GOOS=wasip1 GOARCH=wasm -buildmode=c-shared）、TinyGo
//（-target=wasip1 -buildmode=c-shared）或 Rust（wasm32-wasip1）编写。

const (
	wasmHostModule  = "croon"
	wasmInstanceTag = "plugin"

	// wasmScrapeTimeout 是单次刮削的墙钟上限，插件里死循环不会拖死服务端。
	wasmScrapeTimeout = 30 * time.Second
	// wasmMemoryPages 是插件内存上限（64KiB/页）：256MiB。
	wasmMemoryPages = 4096
	// maxGuestResult / maxFetchBody 防止插件把整站 HTML 或超大 JSON 塞回来。
	maxGuestResult = 4 << 20
	maxFetchBody   = 4 << 20
)

var (
	errGuestMemory = errors.New("plugin does not export linear memory")
	errOutOfBounds = errors.New("plugin read or wrote outside its memory")
)

// compiledEntry 缓存编译结果：同一份二进制只编译一次，升级后按哈希重编。
type compiledEntry struct {
	hash [32]byte
	mod  wazero.CompiledModule
}

// wazeroRuntime 惰性建运行时。WASI 和 host 模块各实例化一次，
// 每次刮削只新实例化插件模块本身，彼此隔离。
func (c *Client) wazeroRuntime(ctx context.Context) (wazero.Runtime, error) {
	c.rtOnce.Do(func() {
		cfg := wazero.NewRuntimeConfig().
			WithMemoryLimitPages(wasmMemoryPages).
			WithCloseOnContextDone(true)

		rt := wazero.NewRuntimeWithConfig(ctx, cfg)
		if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
			_ = rt.Close(ctx)
			c.rtErr = fmt.Errorf("start wasi: %w", err)
			return
		}
		if _, err := rt.NewHostModuleBuilder(wasmHostModule).
			NewFunctionBuilder().WithFunc(c.hostHTTPGet).Export("http_get").
			NewFunctionBuilder().WithFunc(c.hostHTTPPost).Export("http_post").
			NewFunctionBuilder().WithFunc(c.hostHTTPRequest).Export("http_request").
			NewFunctionBuilder().WithFunc(c.hostHTTPRequestBatch).Export("http_request_batch").
			NewFunctionBuilder().WithFunc(c.hostLog).Export("log").
			NewFunctionBuilder().WithFunc(c.hostConfig).Export("config").
			NewFunctionBuilder().WithFunc(c.hostLastError).Export("last_error").
			Instantiate(ctx); err != nil {
			_ = rt.Close(ctx)
			c.rtErr = fmt.Errorf("start host module: %w", err)
			return
		}
		c.rt = rt
	})
	return c.rt, c.rtErr
}

func (c *Client) compiledModule(ctx context.Context, id int64, binary []byte) (wazero.CompiledModule, error) {
	sum := sha256.Sum256(binary)

	c.cacheMu.Lock()
	if e, ok := c.cache[id]; ok && e.hash == sum {
		c.cacheMu.Unlock()
		return e.mod, nil
	}
	c.cacheMu.Unlock()

	rt, err := c.wazeroRuntime(ctx)
	if err != nil {
		return nil, err
	}
	mod, err := rt.CompileModule(ctx, binary)
	if err != nil {
		return nil, err
	}

	c.cacheMu.Lock()
	if old, ok := c.cache[id]; ok && old.mod != nil {
		// 可能还有正在执行的实例在用旧模块，等运行时关闭时一起回收。
		c.retired = append(c.retired, old.mod)
	}
	c.cache[id] = compiledEntry{hash: sum, mod: mod}
	c.cacheMu.Unlock()
	return mod, nil
}

// ScrapeWasm 在沙箱里执行一次刮削。
func (c *Client) ScrapeWasm(ctx context.Context, p catalog.Plugin, binary []byte, q Query) ([]Candidate, error) {
	if len(binary) == 0 {
		return nil, fmt.Errorf("plugin %s has no wasm binary", p.Name)
	}
	if len(binary) > catalog.MaxPluginWasm {
		return nil, fmt.Errorf("plugin %s: wasm module is too large", p.Name)
	}

	mod, err := c.compiledModule(ctx, p.ID, binary)
	if err != nil {
		return nil, fmt.Errorf("plugin %s: compile wasm: %w", p.Name, err)
	}
	rt, err := c.wazeroRuntime(ctx)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, wasmScrapeTimeout)
	defer cancel()

	name := fmt.Sprintf("%s-%d-%d", wasmInstanceTag, p.ID, c.seq.Add(1))
	host := &wasmHost{http: c.http, name: p.Name, config: []byte(p.Config)}
	if len(host.config) == 0 {
		host.config = []byte("{}")
	}
	// host 函数通过调用方模块名找到这次调用的上下文（配置、错误、HTTP 客户端）。
	c.states.Store(name, host)
	defer c.states.Delete(name)

	inst, err := rt.InstantiateModule(ctx, mod, wazero.NewModuleConfig().
		WithName(name).
		WithStartFunctions().
		WithStdout(io.Discard).
		WithStderr(io.Discard))
	if err != nil {
		return nil, fmt.Errorf("plugin %s: instantiate: %w", p.Name, err)
	}
	defer inst.Close(ctx)

	// Go/TinyGo 的 c-shared（reactor）模块用 _initialize 初始化运行时；
	// 普通 wasm 模块没有这个导出，直接跳过。
	if init := inst.ExportedFunction("_initialize"); init != nil {
		if _, err := init.Call(ctx); err != nil {
			return nil, fmt.Errorf("plugin %s: initialize: %w", p.Name, err)
		}
	}

	raw, err := host.callScrape(ctx, inst, q)
	if err != nil {
		return nil, fmt.Errorf("plugin %s: %w", p.Name, err)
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

// ValidateWasm 在注册插件时先编译一遍，确认 ABI 对得上，
// 免得用户上传一个坏文件，等到刮削时才发现。
func (c *Client) ValidateWasm(ctx context.Context, binary []byte) error {
	if len(binary) > catalog.MaxPluginWasm {
		return errors.New("wasm module is too large")
	}
	rt, err := c.wazeroRuntime(ctx)
	if err != nil {
		return err
	}
	mod, err := rt.CompileModule(ctx, binary)
	if err != nil {
		return fmt.Errorf("not a valid wasm module: %w", err)
	}
	defer mod.Close(ctx)

	if _, ok := mod.ExportedMemories()["memory"]; !ok {
		return errors.New(`plugin must export "memory"`)
	}

	scrape, ok := mod.ExportedFunctions()["scrape"]
	if !ok {
		return errors.New(`plugin must export "scrape(ptr, len) -> i64"`)
	}
	if err := checkSignature(scrape,
		[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32},
		[]api.ValueType{api.ValueTypeI64}); err != nil {
		return fmt.Errorf("scrape: %w", err)
	}

	alloc, ok := mod.ExportedFunctions()["alloc"]
	if !ok {
		alloc, ok = mod.ExportedFunctions()["malloc"]
	}
	if !ok {
		return errors.New(`plugin must export "alloc(size) -> ptr"`)
	}
	if err := checkSignature(alloc,
		[]api.ValueType{api.ValueTypeI32},
		[]api.ValueType{api.ValueTypeI32}); err != nil {
		return fmt.Errorf("alloc: %w", err)
	}
	return nil
}

func checkSignature(fn api.FunctionDefinition, params, results []api.ValueType) error {
	gotP, gotR := fn.ParamTypes(), fn.ResultTypes()
	if len(gotP) != len(params) || len(gotR) != len(results) {
		return errors.New("unexpected function signature")
	}
	for i := range params {
		if gotP[i] != params[i] {
			return errors.New("unexpected function signature")
		}
	}
	for i := range results {
		if gotR[i] != results[i] {
			return errors.New("unexpected function signature")
		}
	}
	return nil
}

// Close 释放运行时和所有编译缓存。常驻进程只在退出时调用，测试里用得到。
func (c *Client) Close(ctx context.Context) {
	c.rtOnce.Do(func() {}) // 没建过运行时就不用建了
	if c.rt != nil {
		_ = c.rt.Close(ctx)
		c.rt = nil
	}
	c.cacheMu.Lock()
	c.cache = map[int64]compiledEntry{}
	c.retired = nil
	c.cacheMu.Unlock()
}

// ---------- 单次调用的 host 状态 ----------

type wasmHost struct {
	http   *http.Client
	name   string
	config []byte

	mu      sync.Mutex
	lastErr string
}

func (h *wasmHost) fail(err error) {
	h.mu.Lock()
	h.lastErr = err.Error()
	h.mu.Unlock()
	slog.Warn("wasm plugin call failed", "category", "plugin", "plugin", h.name, "error", err)
}

func (h *wasmHost) lastError() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return []byte(h.lastErr)
}

func (c *Client) hostFor(m api.Module) *wasmHost {
	if m == nil {
		return nil
	}
	v, ok := c.states.Load(m.Name())
	if !ok {
		return nil
	}
	return v.(*wasmHost)
}

func (c *Client) hostHTTPGet(ctx context.Context, m api.Module, ptr, size uint32) uint64 {
	h := c.hostFor(m)
	if h == nil {
		return 0
	}
	raw, err := readGuest(m, ptr, size)
	if err != nil {
		h.fail(err)
		return 0
	}
	body, err := h.fetch(ctx, http.MethodGet, string(raw), nil, "")
	if err != nil {
		h.fail(err)
		return 0
	}
	packed, err := h.writeGuest(ctx, m, body)
	if err != nil {
		h.fail(err)
		return 0
	}
	return packed
}

func (c *Client) hostHTTPPost(ctx context.Context, m api.Module,
	urlPtr, urlLen, bodyPtr, bodyLen, ctypePtr, ctypeLen uint32) uint64 {
	h := c.hostFor(m)
	if h == nil {
		return 0
	}

	rawURL, err := readGuest(m, urlPtr, urlLen)
	if err != nil {
		h.fail(err)
		return 0
	}
	body, err := readGuest(m, bodyPtr, bodyLen)
	if err != nil {
		h.fail(err)
		return 0
	}
	ctype, err := readGuest(m, ctypePtr, ctypeLen)
	if err != nil {
		h.fail(err)
		return 0
	}

	resp, err := h.fetch(ctx, http.MethodPost, string(rawURL), body, string(ctype))
	if err != nil {
		h.fail(err)
		return 0
	}
	packed, err := h.writeGuest(ctx, m, resp)
	if err != nil {
		h.fail(err)
		return 0
	}
	return packed
}

func (c *Client) hostLog(ctx context.Context, m api.Module, level, ptr, size uint32) {
	h := c.hostFor(m)
	if h == nil {
		return
	}
	msg, err := readGuest(m, ptr, size)
	if err != nil {
		return
	}
	attrs := []any{"category", "plugin", "plugin", h.name, "detail", string(msg)}
	switch level {
	case 0:
		slog.Debug("wasm plugin", attrs...)
	case 1:
		slog.Info("wasm plugin", attrs...)
	case 2:
		slog.Warn("wasm plugin", attrs...)
	default:
		slog.Error("wasm plugin", attrs...)
	}
	_ = ctx
}

func (c *Client) hostConfig(ctx context.Context, m api.Module) uint64 {
	h := c.hostFor(m)
	if h == nil {
		return 0
	}
	packed, err := h.writeGuest(ctx, m, h.config)
	if err != nil {
		h.fail(err)
		return 0
	}
	return packed
}

func (c *Client) hostLastError(ctx context.Context, m api.Module) uint64 {
	h := c.hostFor(m)
	if h == nil {
		return 0
	}
	packed, err := h.writeGuest(ctx, m, h.lastError())
	if err != nil {
		return 0
	}
	return packed
}

// ---------- 内存与结果 ----------

func (h *wasmHost) callScrape(ctx context.Context, m api.Module, q Query) ([]byte, error) {
	fn := m.ExportedFunction("scrape")
	if fn == nil {
		return nil, errors.New(`plugin does not export "scrape"`)
	}

	payload, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}

	packed, err := h.writeGuest(ctx, m, payload)
	if err != nil {
		return nil, err
	}
	qPtr, qSize := unpack64(packed)

	res, err := fn.Call(ctx, uint64(qPtr), uint64(qSize))
	if err != nil {
		return nil, err
	}
	rPtr, rSize := unpack64(res[0])
	if rSize == 0 {
		return nil, errors.New("plugin returned an empty result")
	}
	if rSize > maxGuestResult {
		return nil, errors.New("plugin result is too large")
	}
	return readGuest(m, rPtr, rSize)
}

func (h *wasmHost) writeGuest(ctx context.Context, m api.Module, data []byte) (uint64, error) {
	mem := m.Memory()
	if mem == nil {
		return 0, errGuestMemory
	}

	alloc := m.ExportedFunction("alloc")
	if alloc == nil {
		alloc = m.ExportedFunction("malloc")
	}
	if alloc == nil {
		return 0, errors.New(`plugin must export "alloc" (or "malloc")`)
	}

	res, err := alloc.Call(ctx, uint64(len(data)))
	if err != nil {
		return 0, err
	}
	ptr := uint32(res[0])
	if len(data) == 0 {
		return pack64(ptr, 0), nil
	}
	if uint64(ptr) > uint64(mem.Size()) ||
		uint64(ptr)+uint64(len(data)) > uint64(mem.Size()) {
		return 0, errOutOfBounds
	}
	if !mem.Write(ptr, data) {
		return 0, errOutOfBounds
	}
	return pack64(ptr, uint32(len(data))), nil
}

func readGuest(m api.Module, ptr, size uint32) ([]byte, error) {
	mem := m.Memory()
	if mem == nil {
		return nil, errGuestMemory
	}
	if uint64(ptr)+uint64(size) > uint64(mem.Size()) {
		return nil, errOutOfBounds
	}
	data, ok := mem.Read(ptr, size)
	if !ok {
		return nil, errOutOfBounds
	}
	// Read 返回的是内存视图，插件接下来可能继续写，复制一份再交出去。
	out := make([]byte, len(data))
	copy(out, data)
	return out, nil
}

func pack64(ptr, size uint32) uint64 {
	return uint64(ptr)<<32 | uint64(size)
}

func unpack64(v uint64) (ptr, size uint32) {
	return uint32(v >> 32), uint32(v)
}

// ---------- HTTP ----------

func (h *wasmHost) fetch(ctx context.Context, method, rawURL string, body []byte, contentType string) ([]byte, error) {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported url scheme %q", u.Scheme)
	}

	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "croon-server/1")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := h.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFetchBody {
		return nil, fmt.Errorf("response from %s is too large", u.Redacted())
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s returned %d", method, u.Redacted(), resp.StatusCode)
	}
	return data, nil
}
