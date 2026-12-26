package catalog

import (
	"context"
	"testing"
)

func seedMember(t *testing.T, r *Repo, ctx context.Context) int64 {
	t.Helper()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO members (handle, secret_hash, display_name, is_admin, created_at)
		 VALUES ('tester', 'x', 'tester', 0, ?)`, nowISO())
	if err != nil {
		t.Fatalf("insert member: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("member id: %v", err)
	}
	return id
}

func TestMusicPlaylistTracks(t *testing.T) {
	r, ctx := testRepo(t)
	memberID := seedMember(t, r, ctx)

	music := createTestSource(t, r, ctx, SourceSpec{
		Title: "乐库", Kind: "local", RootPath: "/tmp/music", ContentType: ContentMusic,
	})
	albumID, err := r.UpsertWorkTyped(ctx, music.ID, "Artist/Album", "Album", music.ContentType)
	if err != nil {
		t.Fatalf("upsert album: %v", err)
	}
	if err := r.SyncTracks(ctx, albumID, []Track{
		{Ordinal: 1, Title: "One", FilePath: "a/01.mp3"},
		{Ordinal: 2, Title: "Two", FilePath: "a/02.mp3"},
		{Ordinal: 3, Title: "Three", FilePath: "a/03.mp3"},
	}); err != nil {
		t.Fatalf("sync tracks: %v", err)
	}
	tracks, err := r.ListTracks(ctx, albumID)
	if err != nil || len(tracks) != 3 {
		t.Fatalf("list tracks: %v len=%d", err, len(tracks))
	}

	pl, err := r.CreatePlaylist(ctx, memberID, "跑步", ContentMusic)
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if pl.ContentType != ContentMusic {
		t.Fatalf("content_type = %q, want music", pl.ContentType)
	}

	// 默认书单接口不能碰歌单。
	if err := r.AddPlaylistItem(ctx, memberID, pl.ID, albumID); err != ErrPlaylistKind {
		t.Fatalf("add work to music playlist err = %v, want ErrPlaylistKind", err)
	}

	if err := r.AddPlaylistTrack(ctx, memberID, pl.ID, tracks[0].ID); err != nil {
		t.Fatalf("add track 1: %v", err)
	}
	if err := r.AddPlaylistTrack(ctx, memberID, pl.ID, tracks[2].ID); err != nil {
		t.Fatalf("add track 3: %v", err)
	}

	got, err := r.PlaylistTracks(ctx, memberID, pl.ID, nil)
	if err != nil {
		t.Fatalf("playlist tracks: %v", err)
	}
	if len(got) != 2 || got[0].Title != "One" || got[1].Title != "Three" {
		t.Fatalf("playlist tracks = %+v", got)
	}

	meta, err := r.GetPlaylist(ctx, memberID, pl.ID)
	if err != nil {
		t.Fatalf("get playlist: %v", err)
	}
	if meta.ItemCount != 2 {
		t.Fatalf("item_count = %d, want 2", meta.ItemCount)
	}

	// 重排。
	if err := r.ReorderPlaylistTracks(ctx, memberID, pl.ID, []int64{tracks[2].ID, tracks[0].ID}); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	got, err = r.PlaylistTracks(ctx, memberID, pl.ID, nil)
	if err != nil {
		t.Fatalf("playlist tracks after reorder: %v", err)
	}
	if got[0].Title != "Three" || got[1].Title != "One" {
		t.Fatalf("order after reorder = %+v", got)
	}

	// 不在歌单里的音轨不能参与排序。
	if err := r.ReorderPlaylistTracks(ctx, memberID, pl.ID, []int64{tracks[1].ID}); err != ErrPlaylistKind {
		t.Fatalf("reorder unknown track err = %v, want ErrPlaylistKind", err)
	}

	// 删除。
	if err := r.RemovePlaylistTrack(ctx, memberID, pl.ID, tracks[0].ID); err != nil {
		t.Fatalf("remove track: %v", err)
	}
	got, err = r.PlaylistTracks(ctx, memberID, pl.ID, nil)
	if err != nil {
		t.Fatalf("playlist tracks after remove: %v", err)
	}
	if len(got) != 1 || got[0].Title != "Three" {
		t.Fatalf("after remove = %+v", got)
	}
}

func TestAudiobookPlaylistStillWorkLevel(t *testing.T) {
	r, ctx := testRepo(t)
	memberID := seedMember(t, r, ctx)

	book := createTestSource(t, r, ctx, SourceSpec{Title: "书库", Kind: "local", RootPath: "/tmp/books"})
	workID, err := r.UpsertWorkTyped(ctx, book.ID, "book", "书", book.ContentType)
	if err != nil {
		t.Fatalf("upsert work: %v", err)
	}
	if err := r.SyncTracks(ctx, workID, []Track{
		{Ordinal: 1, Title: "一", FilePath: "book/01.mp3"},
	}); err != nil {
		t.Fatalf("sync tracks: %v", err)
	}
	tracks, _ := r.ListTracks(ctx, workID)

	pl, err := r.CreatePlaylist(ctx, memberID, "书单", ContentAudiobook)
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if pl.ContentType != ContentAudiobook {
		t.Fatalf("content_type = %q, want audiobook", pl.ContentType)
	}

	if err := r.AddPlaylistItem(ctx, memberID, pl.ID, workID); err != nil {
		t.Fatalf("add work: %v", err)
	}
	works, err := r.PlaylistWorks(ctx, memberID, pl.ID, nil)
	if err != nil {
		t.Fatalf("playlist works: %v", err)
	}
	if len(works) != 1 || works[0].Title != "书" {
		t.Fatalf("playlist works = %+v", works)
	}

	// 书单不吃音轨；有声书的音轨也不能进歌单。
	if err := r.AddPlaylistTrack(ctx, memberID, pl.ID, tracks[0].ID); err != ErrPlaylistKind {
		t.Fatalf("add track to audiobook playlist err = %v, want ErrPlaylistKind", err)
	}

	musicPl, err := r.CreatePlaylist(ctx, memberID, "歌单", ContentMusic)
	if err != nil {
		t.Fatalf("create music playlist: %v", err)
	}
	if err := r.AddPlaylistTrack(ctx, memberID, musicPl.ID, tracks[0].ID); err != ErrPlaylistKind {
		t.Fatalf("add audiobook track to music playlist err = %v, want ErrPlaylistKind", err)
	}
}

func TestPlaylistOwnershipAndKindFilter(t *testing.T) {
	r, ctx := testRepo(t)
	alice := seedMember(t, r, ctx)

	pl, err := r.CreatePlaylist(ctx, alice, "我的歌单", ContentMusic)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if _, err := r.CreatePlaylist(ctx, alice, "坏类型", "podcast"); err == nil {
		t.Fatal("expected error for unknown content type")
	}

	list, err := r.ListPlaylists(ctx, alice, ContentMusic)
	if err != nil || len(list) != 1 {
		t.Fatalf("music playlists = %+v err=%v", list, err)
	}
	list, err = r.ListPlaylists(ctx, alice, ContentAudiobook)
	if err != nil || len(list) != 0 {
		t.Fatalf("audiobook playlists = %+v err=%v", list, err)
	}

	// 别人看不到。
	if _, err := r.GetPlaylist(ctx, alice+1, pl.ID); err != ErrNotFound {
		t.Fatalf("foreign get err = %v, want ErrNotFound", err)
	}
	if err := r.AddPlaylistTrack(ctx, alice+1, pl.ID, 1); err != ErrNotFound {
		t.Fatalf("foreign add err = %v, want ErrNotFound", err)
	}
}

func TestMusicPlaylistTitleIsUniquePerMember(t *testing.T) {
	r, ctx := testRepo(t)
	member := seedMember(t, r, ctx)
	create := func(title, kind string) Playlist {
		t.Helper()
		pl, err := r.CreatePlaylist(ctx, member, title, kind)
		if err != nil {
			t.Fatal(err)
		}
		return pl
	}
	first := create("通勤", ContentMusic)
	if create(" 通勤 ", ContentMusic).ID != first.ID {
		t.Fatal("duplicate music playlist")
	}
	if create("通勤", ContentAudiobook).ID == first.ID {
		t.Fatal("book and music lists must be separate")
	}
	other := create("周末", ContentMusic)
	if err := r.RenamePlaylist(ctx, member, other.ID, "通勤"); err == nil {
		t.Fatal("duplicate rename allowed")
	}
}
