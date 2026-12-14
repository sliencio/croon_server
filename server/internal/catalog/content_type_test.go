package catalog

import (
	"context"
	"testing"
)

func ptrString(v string) *string { return &v }

func createTestSource(t *testing.T, r *Repo, ctx context.Context, spec SourceSpec) Source {
	t.Helper()
	src, err := r.CreateSource(ctx, spec)
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	return src
}

func TestCreateSourceContentTypeDefaults(t *testing.T) {
	r, ctx := testRepo(t)

	// 不传内容类型：有声书，沿用原来的 book 分组。
	book := createTestSource(t, r, ctx, SourceSpec{Title: "书库", Kind: "local", RootPath: "/tmp/books"})
	if book.ContentType != ContentAudiobook {
		t.Fatalf("content_type = %q, want %q", book.ContentType, ContentAudiobook)
	}
	if book.Layout != "book" {
		t.Fatalf("layout = %q, want book", book.Layout)
	}

	// 音乐：默认按目录切专辑。
	music := createTestSource(t, r, ctx, SourceSpec{
		Title: "乐库", Kind: "local", RootPath: "/tmp/music", ContentType: ContentMusic,
	})
	if music.ContentType != ContentMusic {
		t.Fatalf("content_type = %q, want %q", music.ContentType, ContentMusic)
	}
	if music.Layout != "dir" {
		t.Fatalf("layout = %q, want dir", music.Layout)
	}
}

func TestCreateSourceRejectsInvalidContentType(t *testing.T) {
	r, ctx := testRepo(t)

	if _, err := r.CreateSource(ctx, SourceSpec{
		Title: "x", Kind: "local", RootPath: "/tmp/x", ContentType: "podcast",
	}); err == nil {
		t.Fatal("expected error for unknown content type")
	}

	// 音乐源不能用 book 分组，否则一位歌手的整张碟会被合并。
	if _, err := r.CreateSource(ctx, SourceSpec{
		Title: "x", Kind: "local", RootPath: "/tmp/x",
		ContentType: ContentMusic, Layout: "book",
	}); err == nil {
		t.Fatal("expected error for music source with book layout")
	}
}

func TestWorkInheritsSourceContentTypeAndFilters(t *testing.T) {
	r, ctx := testRepo(t)

	music := createTestSource(t, r, ctx, SourceSpec{
		Title: "乐库", Kind: "local", RootPath: "/tmp/music", ContentType: ContentMusic,
	})
	book := createTestSource(t, r, ctx, SourceSpec{
		Title: "书库", Kind: "local", RootPath: "/tmp/books",
	})

	if _, err := r.UpsertWorkTyped(ctx, music.ID, "Artist/Album", "Album", music.ContentType); err != nil {
		t.Fatalf("upsert music work: %v", err)
	}
	if _, err := r.UpsertWorkTyped(ctx, book.ID, "book", "书", book.ContentType); err != nil {
		t.Fatalf("upsert book work: %v", err)
	}

	cases := []struct {
		contentType string
		want        int
	}{
		{"", 2},
		{ContentAudiobook, 1},
		{ContentMusic, 1},
	}
	for _, tc := range cases {
		works, total, err := r.WorksList(ctx, "", nil, tc.contentType, 50, 0, nil)
		if err != nil {
			t.Fatalf("list %q: %v", tc.contentType, err)
		}
		if total != tc.want || len(works) != tc.want {
			t.Fatalf("content_type=%q total=%d len=%d, want %d",
				tc.contentType, total, len(works), tc.want)
		}
		for _, w := range works {
			if tc.contentType != "" && w.ContentType != tc.contentType {
				t.Fatalf("work %d content_type = %q, want %q",
					w.ID, w.ContentType, tc.contentType)
			}
		}
	}
}

func TestUpdateSourceContentTypeCascadesToWorks(t *testing.T) {
	r, ctx := testRepo(t)

	src := createTestSource(t, r, ctx, SourceSpec{Title: "库", Kind: "local", RootPath: "/tmp/lib"})
	workID, err := r.UpsertWorkTyped(ctx, src.ID, "book", "书", src.ContentType)
	if err != nil {
		t.Fatalf("upsert work: %v", err)
	}

	music := ContentMusic
	if _, err := r.UpdateSource(ctx, src.ID, SourceUpdate{ContentType: &music}); err != nil {
		t.Fatalf("update source: %v", err)
	}

	work, err := r.GetWork(ctx, workID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if work.ContentType != ContentMusic {
		t.Fatalf("work content_type = %q, want %q", work.ContentType, ContentMusic)
	}

	bad := "podcast"
	if _, err := r.UpdateSource(ctx, src.ID, SourceUpdate{ContentType: &bad}); err == nil {
		t.Fatal("expected error for unknown content type")
	}
}

func TestUpdateWorkContentTypeOverride(t *testing.T) {
	r, ctx := testRepo(t)

	src := createTestSource(t, r, ctx, SourceSpec{Title: "库", Kind: "local", RootPath: "/tmp/lib"})
	workID, err := r.UpsertWorkTyped(ctx, src.ID, "x", "X", src.ContentType)
	if err != nil {
		t.Fatalf("upsert work: %v", err)
	}

	music := ContentMusic
	work, err := r.UpdateWork(ctx, workID, WorkPatch{ContentType: &music})
	if err != nil {
		t.Fatalf("update work: %v", err)
	}
	if work.ContentType != ContentMusic {
		t.Fatalf("content_type = %q, want %q", work.ContentType, ContentMusic)
	}

	bad := "podcast"
	if _, err := r.UpdateWork(ctx, workID, WorkPatch{ContentType: &bad}); err == nil {
		t.Fatal("expected error for unknown content type")
	}
}

func TestStatsContentTypeBreakdown(t *testing.T) {
	r, ctx := testRepo(t)

	music := createTestSource(t, r, ctx, SourceSpec{
		Title: "乐库", Kind: "local", RootPath: "/tmp/music", ContentType: ContentMusic,
	})
	albumID, err := r.UpsertWorkTyped(ctx, music.ID, "album", "Album", music.ContentType)
	if err != nil {
		t.Fatalf("upsert album: %v", err)
	}
	if err := r.SyncTracks(ctx, albumID, []Track{
		{Ordinal: 1, Title: "song 1", FilePath: "album/01.mp3"},
		{Ordinal: 2, Title: "song 2", FilePath: "album/02.mp3"},
	}); err != nil {
		t.Fatalf("sync tracks: %v", err)
	}

	_, _, _ = seedWork(t, r, ctx, "01", "02", "03") // 一只有声书，3 条音轨

	st, err := r.Stats(ctx)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if st.MusicAlbums != 1 || st.AudiobookWorks != 1 {
		t.Fatalf("albums=%d audiobooks=%d, want 1/1", st.MusicAlbums, st.AudiobookWorks)
	}
	if st.MusicTracks != 2 || st.AudiobookTracks != 3 {
		t.Fatalf("music tracks=%d audiobook tracks=%d, want 2/3", st.MusicTracks, st.AudiobookTracks)
	}
	if st.Works != 2 || st.Tracks != 5 {
		t.Fatalf("works=%d tracks=%d, want 2/5", st.Works, st.Tracks)
	}
}

func TestStatsLocalDurationExcludesWebDAVAndSTRM(t *testing.T) {
	r, ctx := testRepo(t)
	for _, fixture := range []struct {
		kind, root string
		tracks     []Track
	}{
		{"local", "/media", []Track{
			{Ordinal: 1, Title: "Local", FilePath: "/media/one.mp3", DurationMS: 1200},
			{Ordinal: 2, Title: "Pointer", FilePath: "strm:/media/two.strm", DurationMS: 3400},
		}},
		{"webdav", "https://example.test/dav", []Track{
			{Ordinal: 1, Title: "Remote", FilePath: "dav:one.mp3", DurationMS: 5600},
		}},
	} {
		src := createTestSource(t, r, ctx, SourceSpec{
			Title: fixture.kind, Kind: fixture.kind, RootPath: fixture.root,
		})
		workID, err := r.UpsertWork(ctx, src.ID, "work", "Work")
		if err != nil {
			t.Fatal(err)
		}
		if err := r.ReplaceTracks(ctx, workID, fixture.tracks); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := r.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.LocalTotalMS != 1200 || stats.TotalMS != 10200 || stats.Tracks != 3 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
