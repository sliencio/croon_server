package catalog

import "testing"

func targetIDs(targets []ScrapeTarget) map[int64]bool {
	out := make(map[int64]bool, len(targets))
	for _, target := range targets {
		out[target.WorkID] = true
	}
	return out
}

func TestScrapeTargetsIncrementalBooks(t *testing.T) {
	r, ctx := testRepo(t)
	src := createTestSource(t, r, ctx, SourceSpec{Title: "书库", Kind: "local", RootPath: "/tmp/books"})
	mk := func(rel, title string) int64 {
		t.Helper()
		id, err := r.UpsertWorkTyped(ctx, src.ID, rel, title, ContentAudiobook)
		if err != nil {
			t.Fatalf("upsert %s: %v", rel, err)
		}
		return id
	}
	fresh := mk("fresh", "新书")
	done := mk("done", "刮削成功")
	failed := mk("failed", "上次失败")

	if err := r.SaveScrapeResult(ctx, ScrapeTarget{WorkID: done}, ""); err != nil {
		t.Fatalf("save success: %v", err)
	}
	if err := r.SaveScrapeResult(ctx, ScrapeTarget{WorkID: failed}, "没有匹配的有声书"); err != nil {
		t.Fatalf("save failure: %v", err)
	}

	all, err := r.ScrapeTargets(ctx, ContentAudiobook, 0, false)
	if err != nil {
		t.Fatalf("all targets: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("full targets = %d, want 3", len(all))
	}

	got, err := r.ScrapeTargets(ctx, ContentAudiobook, 0, true)
	if err != nil {
		t.Fatalf("incremental targets: %v", err)
	}
	ids := targetIDs(got)
	if len(got) != 2 || !ids[fresh] || !ids[failed] || ids[done] {
		t.Fatalf("incremental targets = %+v, want only the new and failed works", got)
	}

	// 失败条目重试成功后不再进入增量批次。
	if err := r.SaveScrapeResult(ctx, ScrapeTarget{WorkID: failed}, ""); err != nil {
		t.Fatalf("retry success: %v", err)
	}
	got, err = r.ScrapeTargets(ctx, ContentAudiobook, 0, true)
	if err != nil {
		t.Fatalf("incremental targets after retry: %v", err)
	}
	if ids := targetIDs(got); len(got) != 1 || !ids[fresh] {
		t.Fatalf("incremental targets after retry = %+v, want only the new work", got)
	}
}

func TestScrapeTargetsIncrementalMusic(t *testing.T) {
	r, ctx := testRepo(t)
	src := createTestSource(t, r, ctx, SourceSpec{Title: "曲库", Kind: "local", RootPath: "/tmp/music", ContentType: ContentMusic})
	album, err := r.UpsertWorkTyped(ctx, src.ID, "Singer/Album", "Album", ContentMusic)
	if err != nil {
		t.Fatalf("upsert album: %v", err)
	}
	if err := r.SyncTracks(ctx, album, []Track{
		{Ordinal: 1, Title: "One", FilePath: "Singer/Album/01.mp3"},
		{Ordinal: 2, Title: "Two", FilePath: "Singer/Album/02.mp3"},
	}); err != nil {
		t.Fatalf("sync tracks: %v", err)
	}
	all, err := r.ScrapeTargets(ctx, ContentMusic, 0, false)
	if err != nil || len(all) != 2 {
		t.Fatalf("full targets = %+v, %v", all, err)
	}

	if err := r.SaveScrapeResult(ctx, all[0], ""); err != nil {
		t.Fatalf("save success: %v", err)
	}
	got, err := r.ScrapeTargets(ctx, ContentMusic, 0, true)
	if err != nil {
		t.Fatalf("incremental targets: %v", err)
	}
	if len(got) != 1 || got[0].TrackID != all[1].TrackID {
		t.Fatalf("incremental targets = %+v, want only the never-scraped track", got)
	}

	// 失败的歌曲即使在增量模式下也要保留。
	if err := r.SaveScrapeResult(ctx, all[1], "未匹配"); err != nil {
		t.Fatalf("save failure: %v", err)
	}
	got, err = r.ScrapeTargets(ctx, ContentMusic, 0, true)
	if err != nil {
		t.Fatalf("incremental targets with failure: %v", err)
	}
	if len(got) != 1 || got[0].TrackID != all[1].TrackID {
		t.Fatalf("failed track dropped from incremental batch: %+v", got)
	}
	if err := r.SaveScrapeResult(ctx, all[1], ""); err != nil {
		t.Fatalf("retry success: %v", err)
	}
	got, err = r.ScrapeTargets(ctx, ContentMusic, 0, true)
	if err != nil {
		t.Fatalf("incremental targets after retry: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("successful tracks still selected: %+v", got)
	}
}
