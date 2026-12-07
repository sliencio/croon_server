package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"croon/server/internal/httpapi"
	"croon/server/internal/wasmtest"
)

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
