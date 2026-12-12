package catalog

import (
	"database/sql"
	"errors"
	"testing"
)

func TestListMusicArtistsAndSongs(t *testing.T) {
	r, ctx := testRepo(t)

	music := createTestSource(t, r, ctx, SourceSpec{
		Title: "乐库", Kind: "local", RootPath: "/tmp/music", ContentType: ContentMusic,
	})

	// 两张专辑，两位歌手。
	albumA, err := r.UpsertWorkTyped(ctx, music.ID, "Artist X/Album A", "Album A", music.ContentType)
	if err != nil {
		t.Fatalf("upsert album A: %v", err)
	}
	if _, err := r.UpdateWork(ctx, albumA, WorkPatch{Author: ptrString("Artist X")}); err != nil {
		t.Fatalf("set artist A: %v", err)
	}
	if err := r.SyncTracks(ctx, albumA, []Track{
		{Ordinal: 1, Title: "Song One", FilePath: "Artist X/Album A/01.mp3", DurationMS: 1000},
		{Ordinal: 2, Title: "Song Two", FilePath: "Artist X/Album A/02.mp3", DurationMS: 2000},
	}); err != nil {
		t.Fatalf("sync album A: %v", err)
	}

	albumB, err := r.UpsertWorkTyped(ctx, music.ID, "Artist Y/Album B", "Album B", music.ContentType)
	if err != nil {
		t.Fatalf("upsert album B: %v", err)
	}
	if _, err := r.UpdateWork(ctx, albumB, WorkPatch{Author: ptrString("Artist Y")}); err != nil {
		t.Fatalf("set artist B: %v", err)
	}
	if err := r.SyncTracks(ctx, albumB, []Track{
		{Ordinal: 1, Title: "Song Three", FilePath: "Artist Y/Album B/01.mp3", DurationMS: 3000},
	}); err != nil {
		t.Fatalf("sync album B: %v", err)
	}

	// 有声书不应该出现在音乐列表里。
	book := createTestSource(t, r, ctx, SourceSpec{Title: "书库", Kind: "local", RootPath: "/tmp/books"})
	bookWork, err := r.UpsertWorkTyped(ctx, book.ID, "book", "书", book.ContentType)
	if err != nil {
		t.Fatalf("upsert book: %v", err)
	}
	if err := r.SyncTracks(ctx, bookWork, []Track{
		{Ordinal: 1, Title: "第一章", FilePath: "book/01.mp3"},
	}); err != nil {
		t.Fatalf("sync book: %v", err)
	}

	// 时长本来由后台探测回填，这里直接写库，验证歌手聚合。
	durations := map[string]int64{
		"Artist X/Album A/01.mp3": 1000,
		"Artist X/Album A/02.mp3": 2000,
		"Artist Y/Album B/01.mp3": 3000,
	}
	for path, ms := range durations {
		if _, err := r.db.ExecContext(ctx,
			`UPDATE tracks SET duration_ms = ? WHERE file_path = ?`, ms, path); err != nil {
			t.Fatalf("seed duration for %s: %v", path, err)
		}
	}

	if err := r.SaveMusicArtistAvatar(ctx, "Artist X", "covers/artist-x.jpg", "avatar-hash"); err != nil {
		t.Fatalf("save avatar: %v", err)
	}
	artists, total, err := r.ListMusicArtists(ctx, "", nil, 50, 0)
	if err != nil {
		t.Fatalf("list artists: %v", err)
	}
	if total != 2 || len(artists) != 2 {
		t.Fatalf("artists total=%d len=%d, want 2", total, len(artists))
	}
	if artists[0].Name != "Artist X" || artists[0].AlbumCount != 1 || artists[0].TrackCount != 2 {
		t.Fatalf("artist X = %+v", artists[0])
	}
	if artists[0].TotalMS != 3000 {
		t.Fatalf("artist X total_ms = %d, want 3000", artists[0].TotalMS)
	}
	if artists[1].Name != "Artist Y" || artists[1].TrackCount != 1 {
		t.Fatalf("artist Y = %+v", artists[1])
	}
	if artists[0].AvatarHash != "avatar-hash" || artists[1].AvatarHash != "" {
		t.Fatalf("artist list lost its avatar association: %+v", artists)
	}
	avatar, err := r.MusicArtistAvatar(ctx, "Artist X", []int64{music.ID})
	if err != nil || avatar.Path != "covers/artist-x.jpg" || avatar.Hash != "avatar-hash" {
		t.Fatalf("read avatar: %+v %v", avatar, err)
	}
	if _, err := r.MusicArtistAvatar(ctx, "Artist X", []int64{book.ID}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("avatar was available outside the permitted music source: %v", err)
	}
	if err := r.DeferMusicArtistAvatarLookup(ctx, "Artist Y", 123); err != nil {
		t.Fatalf("defer avatar lookup: %v", err)
	}
	pending, err := r.MusicArtistAvatar(ctx, "Artist Y", []int64{music.ID})
	if err != nil || pending.RetryAfter != 123 || pending.Path != "" {
		t.Fatalf("expected missing avatar with retry information: %+v %v", pending, err)
	}

	// 歌手搜索。
	filtered, total, err := r.ListMusicArtists(ctx, "X", nil, 50, 0)
	if err != nil {
		t.Fatalf("search artists: %v", err)
	}
	if total != 1 || len(filtered) != 1 || filtered[0].Name != "Artist X" {
		t.Fatalf("search X got %+v", filtered)
	}

	// 歌曲：全部 3 首，不含有声书。
	songs, total, err := r.ListMusicSongs(ctx, SongFilter{}, nil, 50, 0)
	if err != nil {
		t.Fatalf("list songs: %v", err)
	}
	if total != 3 || len(songs) != 3 {
		t.Fatalf("songs total=%d len=%d, want 3", total, len(songs))
	}
	for _, s := range songs {
		if s.AlbumTitle == "书" {
			t.Fatalf("audiobook leaked into music songs: %+v", s)
		}
	}

	// 按歌手精确筛。
	byArtist, total, err := r.ListMusicSongs(ctx, SongFilter{Artist: "Artist X"}, nil, 50, 0)
	if err != nil {
		t.Fatalf("songs by artist: %v", err)
	}
	if total != 2 || len(byArtist) != 2 {
		t.Fatalf("artist X songs total=%d len=%d, want 2", total, len(byArtist))
	}
	for _, s := range byArtist {
		if s.Artist != "Artist X" || s.AlbumTitle != "Album A" {
			t.Fatalf("unexpected song: %+v", s)
		}
	}

	// 按专辑筛。
	byAlbum, total, err := r.ListMusicSongs(ctx, SongFilter{AlbumID: albumB}, nil, 50, 0)
	if err != nil {
		t.Fatalf("songs by album: %v", err)
	}
	if total != 1 || len(byAlbum) != 1 || byAlbum[0].Title != "Song Three" {
		t.Fatalf("album B songs = %+v", byAlbum)
	}

	// 关键词同时覆盖歌名与专辑名。
	byQuery, total, err := r.ListMusicSongs(ctx, SongFilter{Query: "Album B"}, nil, 50, 0)
	if err != nil {
		t.Fatalf("songs by query: %v", err)
	}
	if total != 1 || len(byQuery) != 1 || byQuery[0].AlbumTitle != "Album B" {
		t.Fatalf("query Album B = %+v", byQuery)
	}

	// 分页。
	page, total, err := r.ListMusicSongs(ctx, SongFilter{}, nil, 2, 2)
	if err != nil {
		t.Fatalf("songs page: %v", err)
	}
	if total != 3 || len(page) != 1 {
		t.Fatalf("page total=%d len=%d, want 3/1", total, len(page))
	}
}
