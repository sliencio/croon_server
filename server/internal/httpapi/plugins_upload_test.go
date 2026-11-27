package httpapi_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"testing"

	"croon/server/internal/wasmtest"
)

func uploadWasmPlugin(t *testing.T, h *harness, token, name, config string, binary []byte) *http.Response {
	t.Helper()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if name != "" {
		_ = mw.WriteField("name", name)
	}
	if config != "" {
		_ = mw.WriteField("config", config)
	}
	fw, err := mw.CreateFormFile("file", "plugin.wasm")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(binary); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, h.server.URL+"/plugins/wasm", &buf)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload wasm plugin: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestWasmPluginUploadAndScrape(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	payload := `{"candidates":[{"title":"三体","author":"刘慈欣","summary":"沙箱里跑出来的"}]}`
	resp := uploadWasmPlugin(t, h, token, "本地刮削", `{"mirror":"https://example.com"}`,
		wasmtest.Static(payload))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload status = %d, want 201", resp.StatusCode)
	}

	created := decode[struct {
		ID       int64           `json:"id"`
		Kind     string          `json:"kind"`
		Config   json.RawMessage `json:"config"`
		WasmSize int64           `json:"wasm_size"`
		Enabled  bool            `json:"enabled"`
	}](t, resp)
	if created.Kind != "wasm" || created.WasmSize == 0 || !created.Enabled {
		t.Fatalf("unexpected plugin view: %+v", created)
	}
	var cfg map[string]string
	if err := json.Unmarshal(created.Config, &cfg); err != nil || cfg["mirror"] != "https://example.com" {
		t.Fatalf("config = %s (err=%v)", created.Config, err)
	}

	// 列表里能看到这个插件，且不需要读出二进制。
	resp = h.doJSON(t, http.MethodGet, "/plugins", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list plugins status = %d", resp.StatusCode)
	}
	list := decode[struct {
		Plugins []struct {
			ID       int64  `json:"id"`
			Kind     string `json:"kind"`
			WasmSize int64  `json:"wasm_size"`
		} `json:"plugins"`
	}](t, resp)
	if len(list.Plugins) != 1 || list.Plugins[0].Kind != "wasm" || list.Plugins[0].WasmSize == 0 {
		t.Fatalf("unexpected plugin list: %+v", list.Plugins)
	}

	// 端到端：扫描出书，然后让 wasm 插件刮削。
	seedLibrary(t, h, token)
	workID, _ := firstWork(t, h, token)

	resp = h.doJSON(t, http.MethodPost, "/works/"+itoa(workID)+"/scrape", map[string]any{}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("scrape status = %d, want 200", resp.StatusCode)
	}
	result := decode[struct {
		Candidates []struct {
			Plugin string `json:"plugin"`
			Title  string `json:"title"`
			Author string `json:"author"`
		} `json:"candidates"`
		Failures []string `json:"failures"`
	}](t, resp)
	if len(result.Failures) != 0 {
		t.Fatalf("scrape failures: %v", result.Failures)
	}
	if len(result.Candidates) != 1 {
		t.Fatalf("got %d candidates, want 1", len(result.Candidates))
	}
	if result.Candidates[0].Plugin != "本地刮削" || result.Candidates[0].Title != "三体" {
		t.Fatalf("unexpected candidate: %+v", result.Candidates[0])
	}
}

func TestWasmPluginRejectsInvalidBinary(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	resp := uploadWasmPlugin(t, h, token, "坏插件", "",
		append([]byte{0x00, 0x61, 0x73, 0x6D, 0x01, 0x00, 0x00, 0x00}, 0xFF))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	body := decode[struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}](t, resp)
	if body.Error.Code != "invalid_wasm" {
		t.Fatalf("error code = %q, want invalid_wasm", body.Error.Code)
	}

	// 缺 scrape 导出的模块也要在注册时被拦下。
	resp = uploadWasmPlugin(t, h, token, "没有入口", "", wasmtest.NoScrape())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no-scrape status = %d, want 400", resp.StatusCode)
	}
}

func TestPluginConfigPatch(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	resp := uploadWasmPlugin(t, h, token, "可配置", "", wasmtest.Static(`{"candidates":[]}`))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload status = %d", resp.StatusCode)
	}
	created := decode[struct {
		ID int64 `json:"id"`
	}](t, resp)

	resp = h.doJSON(t, http.MethodPatch, "/plugins/"+itoa(created.ID),
		map[string]any{"enabled": false, "config": map[string]any{"base": "https://x"}}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch status = %d, want 200", resp.StatusCode)
	}
	updated := decode[struct {
		Enabled bool            `json:"enabled"`
		Config  json.RawMessage `json:"config"`
	}](t, resp)
	if updated.Enabled {
		t.Fatal("plugin should be disabled")
	}
	var cfg map[string]string
	if err := json.Unmarshal(updated.Config, &cfg); err != nil || cfg["base"] != "https://x" {
		t.Fatalf("config = %s (err=%v)", updated.Config, err)
	}
}
