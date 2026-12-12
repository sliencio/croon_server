package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/httpapi"
	"croon/server/internal/wasmtest"
)

func TestOfficialPluginListShowsLatestStableVersionPerPlugin(t *testing.T) {
	const book = "croon-audiobook-scraper"
	const music = "croon-china-music-scraper"
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"tag_name":"v0.3.9","assets":[{"id":1,"name":"croon-audiobook-scraper.croonplugin","size":128}]},
			{"tag_name":"v0.4.0","prerelease":true,"assets":[{"id":2,"name":"croon-audiobook-scraper.croonplugin","size":128}]},
			{"tag_name":"v0.5.0","draft":true,"assets":[{"id":3,"name":"croon-china-music-scraper.croonplugin","size":128}]},
			{"tag_name":"v0.3.10","assets":[{"id":4,"name":"croon-audiobook-scraper.croonplugin","size":128}]},
			{"tag_name":"v0.3.8","assets":[
				{"id":5,"name":"croon-audiobook-scraper.croonplugin","size":128},
				{"id":6,"name":"croon-china-music-scraper.croonplugin","size":128}
			]}
		]`))
	}))
	defer github.Close()

	h := newHarnessConfigured(t, func(opts *httpapi.Options) { opts.OfficialPluginAPI = github.URL })
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	wasm := wasmtest.Static(`{"candidates":[]}`)
	for _, p := range []struct{ id, kind, version string }{
		{book, catalog.ContentAudiobook, "0.3.9"},
		{music, catalog.ContentMusic, "v0.3.9"},
	} {
		if _, err := h.cat.CreateOfficialPlugin(context.Background(), p.id, wasm, "{}", p.kind, p.id, p.version); err != nil {
			t.Fatal(err)
		}
	}

	listed := decode[struct {
		Releases []struct {
			Tag    string `json:"tag"`
			Assets []struct {
				ID     string `json:"id"`
				Update bool   `json:"update_available"`
			} `json:"assets"`
		} `json:"releases"`
	}](t, h.doJSON(t, http.MethodGet, "/plugins/official", nil, token))
	if len(listed.Releases) != 2 {
		t.Fatalf("expected two stable releases, got %+v", listed)
	}
	bookRelease, musicRelease := listed.Releases[0], listed.Releases[1]
	if bookRelease.Tag != "v0.3.10" || len(bookRelease.Assets) != 1 ||
		bookRelease.Assets[0].ID != book || !bookRelease.Assets[0].Update {
		t.Fatalf("expected audiobook update to v0.3.10, got %+v", bookRelease)
	}
	if musicRelease.Tag != "v0.3.8" || len(musicRelease.Assets) != 1 ||
		musicRelease.Assets[0].ID != music || musicRelease.Assets[0].Update {
		t.Fatalf("expected music v0.3.8 without a downgrade action, got %+v", musicRelease)
	}
}

func TestOfficialPluginDownloadAndInstall(t *testing.T) {
	wasm := wasmtest.Static(`{"candidates":[{"title":"三体","author":"刘慈欣"}]}`)
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/sliencio/croon_scraper_releases/releases":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name": "v0.2.0",
				"name":     "Croon 刮削器 v0.2.0",
				"assets": []map[string]any{{
					"id": 7, "name": "croon-audiobook-scraper.croonplugin", "size": len(wasm),
				}},
			}})
		case "/repos/sliencio/croon_scraper_releases/releases/assets/7":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(wasm)
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()

	h := newHarnessConfigured(t, func(opts *httpapi.Options) {
		opts.OfficialPluginAPI = github.URL
	})
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))

	type releaseAsset struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	listed := decode[struct {
		Repo     string `json:"repo"`
		Releases []struct {
			Tag    string         `json:"tag"`
			Assets []releaseAsset `json:"assets"`
		} `json:"releases"`
	}](t, h.doJSON(t, http.MethodGet, "/plugins/official", nil, token))
	if listed.Repo != "sliencio/croon_scraper_releases" || len(listed.Releases) != 1 ||
		listed.Releases[0].Tag != "v0.2.0" || len(listed.Releases[0].Assets) != 1 ||
		listed.Releases[0].Assets[0].ID != "croon-audiobook-scraper" ||
		listed.Releases[0].Assets[0].Size != int64(len(wasm)) {
		t.Fatalf("官方插件列表异常：%+v", listed)
	}

	resp := h.doJSON(t, http.MethodPost, "/plugins/official/install",
		map[string]any{"tag": "v0.2.0", "asset": "croon-audiobook-scraper.croonplugin"}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("安装状态码 %d，%+v", resp.StatusCode, decode[map[string]any](t, resp))
	}
	installed := decode[struct {
		Name     string `json:"name"`
		WasmSize int64  `json:"wasm_size"`
	}](t, resp)
	if installed.Name != "croon-audiobook-scraper" || installed.WasmSize != int64(len(wasm)) {
		t.Fatalf("安装结果异常：%+v", installed)
	}

	if resp := h.doJSON(t, http.MethodPost, "/plugins/official/install",
		map[string]any{"tag": "v0.2.0", "asset": "missing.croonplugin"}, token); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("未知资产状态码 %d", resp.StatusCode)
	}

	reader := h.tokenFor(t, h.seed(t, "reader", "pw", false))
	if resp := h.doJSON(t, http.MethodGet, "/plugins/official", nil, reader); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("普通用户状态码 %d", resp.StatusCode)
	}
}

// TestOfficialPluginInstallStream 验证流式安装接口把下载进度逐行发出来，并以后续事件表示安装完成。
func TestOfficialPluginInstallStream(t *testing.T) {
	wasm := wasmtest.Static(`{"candidates":[{"title":"三体","author":"刘慈欣"}]}`)
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/sliencio/croon_scraper_releases/releases":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name": "v0.2.0",
				"name":     "Croon 刮削器 v0.2.0",
				"assets": []map[string]any{{
					"id": 7, "name": "croon-audiobook-scraper.croonplugin", "size": len(wasm),
				}},
			}})
		case "/repos/sliencio/croon_scraper_releases/releases/assets/7":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(len(wasm)))
			_, _ = w.Write(wasm)
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()

	h := newHarnessConfigured(t, func(opts *httpapi.Options) {
		opts.OfficialPluginAPI = github.URL
	})
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))

	resp := h.doJSON(t, http.MethodPost, "/plugins/official/install/stream",
		map[string]any{"tag": "v0.2.0", "asset": "croon-audiobook-scraper.croonplugin"}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("流式安装状态码 %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("流式安装 Content-Type = %q", ct)
	}

	type event struct {
		Stage    string `json:"stage"`
		Received int64  `json:"received"`
		Total    int64  `json:"total"`
		Done     bool   `json:"done"`
		Error    any    `json:"error"`
	}
	var events []event
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var evt event
		if err := json.Unmarshal([]byte(line), &evt); err != nil {
			t.Fatalf("进度行不是合法 JSON：%q（%v）", line, err)
		}
		events = append(events, evt)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("读取进度流：%v", err)
	}

	var sawDownload, sawInstall, sawDone bool
	for _, evt := range events {
		if evt.Error != nil {
			t.Fatalf("安装过程中报错：%v", evt.Error)
		}
		switch {
		case evt.Stage == "download":
			sawDownload = true
			if evt.Total != int64(len(wasm)) && evt.Total != 0 {
				t.Fatalf("下载总长 %d，期望 %d 或 0", evt.Total, len(wasm))
			}
			if evt.Received < 0 || evt.Received > int64(len(wasm)) {
				t.Fatalf("下载字节数异常：%d", evt.Received)
			}
		case evt.Stage == "install":
			sawInstall = true
		}
		if evt.Done {
			sawDone = true
		}
	}
	if !sawDownload || !sawInstall || !sawDone {
		t.Fatalf("进度事件不完整：download=%v install=%v done=%v，事件：%+v",
			sawDownload, sawInstall, sawDone, events)
	}

	// 最后一行的 done 之后应当能查到已安装的插件。wasmtest 产出的是普通 WASM，
	// 走 CreateWasmPlugin，因此 official_id 为空、名字取自资产名。
	plugins := decode[struct {
		Plugins []struct {
			OfficialID string `json:"official_id"`
			Name       string `json:"name"`
		} `json:"plugins"`
	}](t, h.doJSON(t, http.MethodGet, "/plugins", nil, token))
	if len(plugins.Plugins) != 1 || plugins.Plugins[0].Name != "croon-audiobook-scraper" {
		t.Fatalf("流式安装后插件列表异常：%+v", plugins)
	}

	readerToken := h.tokenFor(t, h.seed(t, "reader", "pw", false))
	if resp := h.doJSON(t, http.MethodPost, "/plugins/official/install/stream",
		map[string]any{"tag": "v0.2.0", "asset": "croon-audiobook-scraper.croonplugin"}, readerToken); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("普通用户流式安装状态码 %d", resp.StatusCode)
	}
}
