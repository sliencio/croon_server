package httpapi_test

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"croon/server/internal/httpapi"
	"croon/server/internal/wasmtest"
)

func TestOfficialPluginNativeRoundTrip(t *testing.T) {
	packer := os.Getenv("CROON_TEST_PLUGIN_PACKER")
	if packer == "" || os.Getenv("CROON_PLUGIN_UNPACKER") == "" {
		t.Skip("需要指定测试打包器和原生解包器")
	}
	dir := t.TempDir()
	wasmPath := filepath.Join(dir, "test.wasm")
	wasm := wasmtest.Static(`{"candidates":[{"title":"三体","author":"刘慈欣"}]}`)
	if err := os.WriteFile(wasmPath, wasm, 0600); err != nil {
		t.Fatal(err)
	}
	pack := func(id, version, contentType string) []byte {
		t.Helper()
		out := filepath.Join(dir, id+version+".croonplugin")
		cmd := exec.Command(packer, "-in", wasmPath, "-out", out, "-id", id, "-version", version,
			"-content", contentType, "-key-id", "integration", "-min-server", "v0.2.0")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("打包失败：%v\n%s", err, output)
		}
		pkg, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return pkg
	}
	pkg := pack("croon-integration", "v1.0.0", "audiobook")
	h := newHarnessConfigured(t, func(options *httpapi.Options) {
		options.Version = "v0.1.0"
	})
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	tampered := bytes.Clone(pkg)
	tampered[len(tampered)-1] ^= 1
	if resp := uploadWasmPlugin(t, h, token, "篡改包", "", tampered); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("篡改包状态码 %d", resp.StatusCode)
	}
	resp := uploadWasmPlugin(t, h, token, "官方测试插件", "", pkg)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("安装状态码 %d，%+v", resp.StatusCode, decode[map[string]any](t, resp))
	}
	plugin := decode[struct {
		ID              int64
		OfficialID      string `json:"official_id"`
		OfficialVersion string `json:"official_version"`
	}](t, resp)
	if plugin.OfficialID != "croon-integration" || plugin.OfficialVersion != "v1.0.0" {
		t.Fatalf("官方插件元数据异常：%+v", plugin)
	}
	if resp := uploadWasmPlugin(t, h, token, "重复包", "", pkg); resp.StatusCode != http.StatusConflict {
		t.Fatalf("重复包状态码 %d", resp.StatusCode)
	}
	replace := func(pkg []byte, want int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPut, h.server.URL+"/plugins/"+itoa(plugin.ID)+"/wasm", bytes.NewReader(pkg))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("替换包状态码 %d，应为 %d", resp.StatusCode, want)
		}
	}
	replace(wasm, http.StatusConflict)
	replace(pack("another-plugin", "v1.0.0", "audiobook"), http.StatusConflict)
	nextPkg := pack("croon-integration", "v1.1.0", "audiobook")
	replace(nextPkg, http.StatusOK)
	listed := decode[struct {
		Plugins []struct {
			ID              int64  `json:"id"`
			OfficialVersion string `json:"official_version"`
		} `json:"plugins"`
	}](t, h.doJSON(t, http.MethodGet, "/plugins", nil, token))
	var found bool
	for _, item := range listed.Plugins {
		if item.ID == plugin.ID {
			found = true
			if item.OfficialVersion != "v1.1.0" {
				t.Fatalf("替换后官方版本异常：%q", item.OfficialVersion)
			}
		}
	}
	if !found {
		t.Fatal("插件列表里找不到官方插件")
	}
	stored, err := h.cat.PluginWasm(context.Background(), plugin.ID)
	if err != nil || !bytes.Equal(stored, nextPkg) || bytes.Contains(stored, wasm) {
		t.Fatalf("落盘内容不是加密包：%v", err)
	}
	seedLibrary(t, h, token)
	workID, _ := firstWork(t, h, token)
	resp = h.doJSON(t, http.MethodPost, "/works/"+itoa(workID)+"/scrape", map[string]any{}, token)
	result := decode[struct {
		Candidates []struct{ Title string }
		Failures   []string
	}](t, resp)
	if resp.StatusCode != http.StatusOK || len(result.Failures) != 0 ||
		len(result.Candidates) != 1 || result.Candidates[0].Title != "三体" {
		t.Fatalf("官方刮削结果异常：%+v", result)
	}

	musicWasm := wasmtest.Static(`{"candidates":[{"title":"First","author":"Singer","album":"Test Album"}]}`)
	if err := os.WriteFile(wasmPath, musicWasm, 0600); err != nil {
		t.Fatal(err)
	}
	musicPkg := pack("croon-music-integration", "v1.0.0", "music")
	resp = uploadWasmPlugin(t, h, token, "官方音乐插件", "", musicPkg)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("音乐插件安装状态码 %d", resp.StatusCode)
	}
	musicPlugin := decode[struct{ ID int64 }](t, resp)
	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "Singer - First.mp3"), "first")
	resp = h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title": "Music", "root_path": root, "content_type": "music",
	}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("创建音乐库状态码 %d", resp.StatusCode)
	}
	source := decode[struct{ ID int64 }](t, resp)
	resp = h.doJSON(t, http.MethodPost, "/library/sources/"+itoa(source.ID)+"/scan", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("扫描音乐库状态码 %d", resp.StatusCode)
	}
	songs := decode[struct{ Songs []struct{ ID int64 } }](t, h.doJSON(t, http.MethodGet, "/music/songs", nil, token))
	if len(songs.Songs) != 1 {
		t.Fatalf("歌曲数量异常：%+v", songs)
	}
	resp = h.doJSON(t, http.MethodPost, "/tracks/"+itoa(songs.Songs[0].ID)+"/scrape",
		map[string]any{"plugin_id": musicPlugin.ID}, token)
	music := decode[struct {
		Matched bool
		Plugin  string
	}](t, resp)
	if resp.StatusCode != http.StatusOK || !music.Matched || music.Plugin != "官方音乐插件" {
		t.Fatalf("官方音乐刮削结果异常：%+v", music)
	}
}
