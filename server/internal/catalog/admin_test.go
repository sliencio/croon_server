package catalog

import (
	"context"
	"testing"

	"croon/server/internal/store"
)

func testRepo(t *testing.T) (*Repo, context.Context) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewRepo(db), context.Background()
}

// seedWork 建一个最小的库：一个本地源、一本书、若干音轨。
func seedWork(t *testing.T, r *Repo, ctx context.Context, titles ...string) (Source, Work, []Track) {
	t.Helper()

	src, err := r.CreateSource(ctx, SourceSpec{
		Title:    "库",
		Kind:     "local",
		RootPath: "/tmp/library",
	})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	workID, err := r.UpsertWork(ctx, src.ID, "book", "书")
	if err != nil {
		t.Fatalf("upsert work: %v", err)
	}

	tracks := make([]Track, 0, len(titles))
	for i, title := range titles {
		tracks = append(tracks, Track{
			Ordinal:  i + 1,
			Title:    title,
			FilePath: "book/" + title + ".mp3",
		})
	}
	if err := r.SyncTracks(ctx, workID, tracks); err != nil {
		t.Fatalf("sync tracks: %v", err)
	}

	work, err := r.GetWork(ctx, workID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	return src, work, tracks
}

func TestReorderTracks(t *testing.T) {
	r, ctx := testRepo(t)
	_, work, _ := seedWork(t, r, ctx, "01", "02", "03")

	before, err := r.ListTracks(ctx, work.ID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	if len(before) != 3 {
		t.Fatalf("got %d tracks, want 3", len(before))
	}

	// 把第三集提到最前面。
	want := []int64{before[2].ID, before[0].ID, before[1].ID}
	if err := r.ReorderTracks(ctx, work.ID, want); err != nil {
		t.Fatalf("reorder: %v", err)
	}

	after, err := r.ListTracks(ctx, work.ID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	for i, id := range want {
		if after[i].ID != id {
			t.Errorf("position %d: id = %d, want %d", i, after[i].ID, id)
		}
		if after[i].Ordinal != i+1 {
			t.Errorf("position %d: ordinal = %d, want %d", i, after[i].Ordinal, i+1)
		}
	}
}

func TestReorderTracksRejectsInvalidLists(t *testing.T) {
	r, ctx := testRepo(t)
	_, work, _ := seedWork(t, r, ctx, "01", "02", "03")

	tracks, err := r.ListTracks(ctx, work.ID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}

	cases := []struct {
		name  string
		order []int64
	}{
		{"缺一条", []int64{tracks[0].ID, tracks[1].ID}},
		{"重复", []int64{tracks[0].ID, tracks[0].ID, tracks[1].ID}},
		{"外来的 id", []int64{tracks[0].ID, tracks[1].ID, 9999}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := r.ReorderTracks(ctx, work.ID, c.order); err == nil {
				t.Fatalf("expected an error for %v", c.order)
			}
		})
	}

	// 失败之后顺序必须原样不动。
	after, err := r.ListTracks(ctx, work.ID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	for i := range tracks {
		if after[i].ID != tracks[i].ID {
			t.Errorf("position %d changed after rejected reorder", i)
		}
	}
}

func TestRenameTrack(t *testing.T) {
	r, ctx := testRepo(t)
	_, work, _ := seedWork(t, r, ctx, "01", "02")

	tracks, _ := r.ListTracks(ctx, work.ID)
	got, err := r.RenameTrack(ctx, tracks[0].ID, "  第一章  ")
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if got.Title != "第一章" {
		t.Errorf("title = %q, want 第一章", got.Title)
	}

	if _, err := r.RenameTrack(ctx, tracks[0].ID, "   "); err == nil {
		t.Error("expected an error for a blank title")
	}
	if _, err := r.RenameTrack(ctx, 9999, "x"); err != ErrNotFound {
		t.Errorf("missing track: err = %v, want ErrNotFound", err)
	}
}

func TestDeleteWorkThenIgnore(t *testing.T) {
	r, ctx := testRepo(t)
	src, work, _ := seedWork(t, r, ctx, "01")

	deleted, err := r.DeleteWork(ctx, work.ID)
	if err != nil {
		t.Fatalf("delete work: %v", err)
	}
	if deleted.SourceID != src.ID || deleted.RelPath != "book" {
		t.Fatalf("deleted = %+v, want source %d path book", deleted, src.ID)
	}

	if _, err := r.GetWork(ctx, work.ID); err != ErrNotFound {
		t.Errorf("work still readable: err = %v", err)
	}

	if err := r.IgnorePath(ctx, deleted.SourceID, deleted.RelPath); err != nil {
		t.Fatalf("ignore: %v", err)
	}
	// 重复记录同一个路径不应该报错。
	if err := r.IgnorePath(ctx, deleted.SourceID, deleted.RelPath); err != nil {
		t.Fatalf("ignore twice: %v", err)
	}

	list, err := r.ListIgnored(ctx, deleted.SourceID)
	if err != nil {
		t.Fatalf("list ignored: %v", err)
	}
	if len(list) != 1 || list[0] != "book" {
		t.Fatalf("ignored = %v, want [book]", list)
	}

	if err := r.UnignorePath(ctx, deleted.SourceID, "book"); err != nil {
		t.Fatalf("unignore: %v", err)
	}
	list, _ = r.ListIgnored(ctx, deleted.SourceID)
	if len(list) != 0 {
		t.Fatalf("ignored = %v, want empty", list)
	}

	if _, err := r.DeleteWork(ctx, work.ID); err != ErrNotFound {
		t.Errorf("second delete: err = %v, want ErrNotFound", err)
	}
}

func TestUpdateSource(t *testing.T) {
	r, ctx := testRepo(t)
	src, _, _ := seedWork(t, r, ctx, "01")

	title := "新名字"
	layout := "dir"
	enabled := false
	got, err := r.UpdateSource(ctx, src.ID, SourceUpdate{
		Title:   &title,
		Layout:  &layout,
		Enabled: &enabled,
	})
	if err != nil {
		t.Fatalf("update source: %v", err)
	}
	if got.Title != "新名字" || got.Layout != "dir" || got.Enabled {
		t.Fatalf("source = %+v", got)
	}

	blank := "  "
	if _, err := r.UpdateSource(ctx, src.ID, SourceUpdate{Title: &blank}); err == nil {
		t.Error("expected an error for a blank title")
	}

	bad := "nope"
	if _, err := r.UpdateSource(ctx, src.ID, SourceUpdate{Layout: &bad}); err == nil {
		t.Error("expected an error for an unknown layout")
	}

	if _, err := r.UpdateSource(ctx, 9999, SourceUpdate{Title: &title}); err != ErrNotFound {
		t.Errorf("missing source: err = %v, want ErrNotFound", err)
	}
}
