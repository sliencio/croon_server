package catalog

import (
	"bytes"
	"testing"
)

func TestInstallMusicPluginPresets(t *testing.T) {
	repo, ctx := testRepo(t)
	if err := repo.InstallMusicPluginPresets(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListPlugins(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("presets = %+v, err = %v", list, err)
	}
	primary, lyrics := list[0], list[1]
	if primary.Name != "QQ 音乐 + 酷狗" || lyrics.Name != "LRCLIB 歌曲" ||
		!primary.ScrapeDefault || lyrics.ScrapeDefault {
		t.Fatalf("unexpected preset order or default: %+v", list)
	}
	for _, p := range list {
		if !p.Enabled || p.ContentType != ContentMusic || p.Kind != PluginKindWasm || p.WasmSize == 0 {
			t.Fatalf("invalid preset: %+v", p)
		}
	}
	disabled := false
	if _, err := repo.UpdatePlugin(ctx, primary.ID, PluginPatch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReplacePluginWasm(ctx, primary.ID, lrclibWasm); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeletePlugin(ctx, lyrics.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.InstallMusicPluginPresets(ctx); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListPlugins(ctx)
	if err != nil || len(list) != 1 || list[0].ID != primary.ID || list[0].Enabled {
		t.Fatalf("preset settings changed: %+v, err = %v", list, err)
	}
	binary, err := repo.PluginWasm(ctx, primary.ID)
	if err != nil || !bytes.Equal(binary, lrclibWasm) {
		t.Fatalf("replacement binary lost: %v", err)
	}
}

func TestMusicPresetsPreserveExistingConfiguration(t *testing.T) {
	repo, ctx := testRepo(t)
	custom, err := repo.CreateWasmPlugin(ctx, "我的音乐源", chinaMusicWasm, `{"custom":true}`)
	if err != nil {
		t.Fatal(err)
	}
	music, preferred := ContentMusic, true
	if _, err := repo.UpdatePlugin(ctx, custom.ID, PluginPatch{ContentType: &music, ScrapeDefault: &preferred}); err != nil {
		t.Fatal(err)
	}
	if err := repo.InstallMusicPluginPresets(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListPlugins(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected one custom and one preinstalled plugin, got %+v, err = %v", list, err)
	}
	if list[0].ID != custom.ID || !list[0].Enabled || !list[0].ScrapeDefault || list[0].Config != `{"custom":true}` {
		t.Fatalf("existing plugin changed: %+v", list[0])
	}
	if list[1].Name != "LRCLIB 歌曲" || list[1].Enabled || list[1].ScrapeDefault || list[1].ContentType != ContentMusic {
		t.Fatalf("unexpected supplementary preset: %+v", list[1])
	}
}
