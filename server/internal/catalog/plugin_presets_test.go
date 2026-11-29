package catalog

import (
	"bytes"
	"testing"

	"croon/server/internal/wasmtest"
)

func TestInstallMusicPluginPresets(t *testing.T) {
	repo, ctx := testRepo(t)
	if err := repo.InstallMusicPluginPresets(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListPlugins(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("presets = %+v, err = %v", list, err)
	}
	lyrics := list[0]
	if lyrics.Name != "LRCLIB 歌曲" || lyrics.Enabled || lyrics.ScrapeDefault ||
		lyrics.ContentType != ContentMusic || lyrics.Kind != PluginKindWasm || lyrics.WasmSize == 0 {
		t.Fatalf("invalid preset: %+v", lyrics)
	}
	enabled := true
	if _, err := repo.UpdatePlugin(ctx, lyrics.ID, PluginPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	replacement := wasmtest.Static(`{"candidates":[]}`)
	if err := repo.ReplacePluginWasm(ctx, lyrics.ID, replacement); err != nil {
		t.Fatal(err)
	}
	if err := repo.InstallMusicPluginPresets(ctx); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListPlugins(ctx)
	if err != nil || len(list) != 1 || list[0].ID != lyrics.ID || !list[0].Enabled {
		t.Fatalf("preset settings changed: %+v, err = %v", list, err)
	}
	binary, err := repo.PluginWasm(ctx, lyrics.ID)
	if err != nil || !bytes.Equal(binary, replacement) {
		t.Fatalf("replacement binary lost: %v", err)
	}
	if err := repo.DeletePlugin(ctx, lyrics.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.InstallMusicPluginPresets(ctx); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListPlugins(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("deleted preset was restored: %+v, err = %v", list, err)
	}
}

func TestMusicPresetsPreserveExistingConfiguration(t *testing.T) {
	repo, ctx := testRepo(t)
	custom, err := repo.CreateWasmPlugin(ctx, "我的音乐源", lrclibWasm, `{"custom":true}`)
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
	if err != nil || len(list) != 1 {
		t.Fatalf("expected existing copy only, got %+v, err = %v", list, err)
	}
	if list[0].ID != custom.ID || !list[0].Enabled || !list[0].ScrapeDefault || list[0].Config != `{"custom":true}` {
		t.Fatalf("existing plugin changed: %+v", list[0])
	}
}
