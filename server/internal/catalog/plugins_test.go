package catalog

import (
	"errors"
	"testing"
)

const wasmHeader = "\x00asm\x01\x00\x00\x00"

func TestOfficialPluginMetadata(t *testing.T) {
	r, ctx := testRepo(t)

	custom, err := r.CreateWasmPlugin(ctx, "自建插件", []byte(wasmHeader), "")
	if err != nil {
		t.Fatalf("创建自建插件：%v", err)
	}
	if custom.OfficialID != "" || custom.OfficialVersion != "" {
		t.Fatalf("自建插件不应带官方元数据：%+v", custom)
	}

	pkg := []byte("CROONPK\x01opaque-package")
	p, err := r.CreateOfficialPlugin(ctx, "官方插件", pkg, "", ContentMusic, "croon-china-music-scraper", "v1.2.0")
	if err != nil {
		t.Fatalf("创建官方插件：%v", err)
	}
	if p.OfficialID != "croon-china-music-scraper" || p.OfficialVersion != "v1.2.0" {
		t.Fatalf("返回值缺少官方元数据：%+v", p)
	}
	got, err := r.GetPlugin(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.OfficialID != p.OfficialID || got.OfficialVersion != p.OfficialVersion {
		t.Fatalf("读取到的官方元数据不符：%+v", got)
	}

	list, err := r.ListPlugins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var listed bool
	for _, item := range list {
		if item.ID == p.ID {
			listed = true
			if item.OfficialVersion != "v1.2.0" {
				t.Fatalf("列表缺少官方版本：%+v", item)
			}
		}
	}
	if !listed {
		t.Fatal("列表里没有官方插件")
	}

	upgraded := []byte("CROONPK\x01opaque-package-v2")
	if err := r.ReplaceOfficialPlugin(ctx, p.ID, upgraded, "croon-china-music-scraper", "v1.3.0"); err != nil {
		t.Fatalf("升级官方插件：%v", err)
	}
	got, err = r.GetPlugin(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.OfficialVersion != "v1.3.0" || got.WasmSize != int64(len(upgraded)) {
		t.Fatalf("升级后元数据不符：%+v", got)
	}

	if err := r.ReplaceOfficialPlugin(ctx, p.ID, upgraded, "croon-other-scraper", "v1.4.0"); !errors.Is(err, ErrOfficialPluginIdentity) {
		t.Fatalf("不同标识的官方包应被拒绝，得到 %v", err)
	}
	if err := r.ReplacePluginWasm(ctx, p.ID, []byte(wasmHeader)); !errors.Is(err, ErrOfficialPluginIdentity) {
		t.Fatalf("自建 WASM 不应覆盖官方包，得到 %v", err)
	}

	music := ContentMusic
	if _, err := r.UpdatePlugin(ctx, p.ID, PluginPatch{ContentType: &music}); err != nil {
		t.Fatalf("相同类型应允许：%v", err)
	}
	audiobook := ContentAudiobook
	if _, err := r.UpdatePlugin(ctx, p.ID, PluginPatch{ContentType: &audiobook}); !errors.Is(err, ErrOfficialContentType) {
		t.Fatalf("官方插件不应允许改适用类型，得到 %v", err)
	}
}

func TestCreateOfficialPluginRequiresMetadata(t *testing.T) {
	r, ctx := testRepo(t)
	pkg := []byte("CROONPK\x01opaque-package")
	cases := []struct {
		name        string
		contentType string
		officialID  string
		version     string
	}{
		{"缺标识", ContentMusic, "", "v1.0.0"},
		{"缺版本", ContentMusic, "croon-x", ""},
		{"类型无效", "film", "croon-x", "v1.0.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := r.CreateOfficialPlugin(ctx, "官方插件", pkg, "", tc.contentType, tc.officialID, tc.version); !errors.Is(err, ErrOfficialPluginIdentity) {
				t.Fatalf("应拒绝：%v", err)
			}
		})
	}
}
