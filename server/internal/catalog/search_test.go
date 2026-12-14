package catalog

import "testing"

func TestPinyinSearch(t *testing.T) {
	r, ctx := testRepo(t)
	src := createTestSource(t, r, ctx, SourceSpec{Title: "乐库", Kind: "local", RootPath: "/tmp/music", ContentType: ContentMusic})
	id, err := r.UpsertWorkTyped(ctx, src.ID, "album", "七里香", ContentMusic)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.UpdateWork(ctx, id, WorkPatch{Author: ptrString("周杰伦")}); err != nil {
		t.Fatal(err)
	}
	if err = r.SyncTracks(ctx, id, []Track{{Ordinal: 1, Title: "晴天", FilePath: "album/01.mp3"}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"七里香", "qi li xiang", "QLX", "qilixiang", "qilixianh", "qilixang", "qiliixiang", "qilixaing", "qlz", "qt", "zhoujielun"} {
		rows, n, err := r.ListMusicSongs(ctx, SongFilter{Query: q}, []int64{src.ID}, 1, 0)
		if err != nil || n != 1 || len(rows) != 1 {
			t.Errorf("%s: %v %d %v", q, rows, n, err)
		}
	}
	for _, q := range []string{"qilixzzng", "qzz", "xyz"} {
		if pinyinMatch("七里香", q) {
			t.Errorf("误匹配 %s", q)
		}
	}
	if _, n, err := r.ListMusicArtists(ctx, "zjl", nil, 5, 0); err != nil || n != 1 {
		t.Fatalf("歌手 %d %v", n, err)
	}
	if _, n, err := r.WorksList(ctx, "qlx", nil, ContentMusic, 5, 0, nil); err != nil || n != 1 {
		t.Fatalf("专辑 %d %v", n, err)
	}
	if _, n, err := r.ListWorks(ctx, "qlx", 5, 0); err != nil || n != 1 {
		t.Fatalf("作品 %d %v", n, err)
	}
	if _, n, err := r.ListMusicSongs(ctx, SongFilter{Query: "qlx"}, []int64{src.ID + 1}, 1, 0); err != nil || n != 0 {
		t.Fatalf("媒体源 %d %v", n, err)
	}
}
