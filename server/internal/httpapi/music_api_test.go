package httpapi_test

import (
	"net/http"
	"testing"
	"time"
)

type musicWorkList struct {
	Works []struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
	} `json:"works"`
}

func TestMusicBrowsingEndpoints(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	source := seedMusicLibrary(t, h, token)

	// 扫描只能拿到目录名，歌手先用管理员接口补上。
	works := decode[musicWorkList](t, h.doJSON(t, http.MethodGet,
		"/works?content_type=music", nil, token))
	byTitle := map[string]int64{}
	for _, w := range works.Works {
		byTitle[w.Title] = w.ID
	}
	artists := map[string]string{"Album A": "Artist X", "Album B": "Artist Y"}
	for title, artist := range artists {
		id := byTitle[title]
		if id == 0 {
			t.Fatalf("album %q not found in %+v", title, byTitle)
		}
		resp := h.doJSON(t, http.MethodPatch, "/works/"+itoa(id), map[string]string{
			"author": artist,
		}, token)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("patch artist status = %d, want 200", resp.StatusCode)
		}
	}

	// 歌手列表。
	type artistList struct {
		Artists []struct {
			Name       string `json:"name"`
			AlbumCount int    `json:"album_count"`
			TrackCount int    `json:"track_count"`
			TotalMS    int64  `json:"total_ms"`
		} `json:"artists"`
		Total int `json:"total"`
	}
	al := decode[artistList](t, h.doJSON(t, http.MethodGet, "/music/artists", nil, token))
	if al.Total != 2 || len(al.Artists) != 2 {
		t.Fatalf("artists total=%d len=%d, want 2", al.Total, len(al.Artists))
	}
	if al.Artists[0].Name != "Artist X" || al.Artists[0].AlbumCount != 1 || al.Artists[0].TrackCount != 2 {
		t.Fatalf("artist X = %+v", al.Artists[0])
	}

	// 歌曲列表。
	type songList struct {
		Songs []struct {
			ID         int64  `json:"id"`
			WorkID     int64  `json:"work_id"`
			Title      string `json:"title"`
			AlbumTitle string `json:"album_title"`
			Artist     string `json:"artist"`
			DurationMS int64  `json:"duration_ms"`
		} `json:"songs"`
		Total int `json:"total"`
	}
	all := decode[songList](t, h.doJSON(t, http.MethodGet, "/music/songs", nil, token))
	if all.Total != 3 || len(all.Songs) != 3 {
		t.Fatalf("songs total=%d len=%d, want 3", all.Total, len(all.Songs))
	}
	for _, song := range all.Songs {
		if song.AlbumTitle == "" || song.Artist == "" {
			t.Fatalf("song missing album/artist: %+v", song)
		}
	}
	sourceQuery := "?source_id=" + itoa(source)
	sourceSongs := decode[songList](t, h.doJSON(t, http.MethodGet, "/music/songs"+sourceQuery, nil, token))
	missing := decode[songList](t, h.doJSON(t, http.MethodGet, "/music/songs?source_id=999999", nil, token))
	if sourceSongs.Total != all.Total || missing.Total != 0 {
		t.Fatalf("source filter totals = %d/%d, want %d/0", sourceSongs.Total, missing.Total, all.Total)
	}

	byArtist := decode[songList](t, h.doJSON(t, http.MethodGet,
		"/music/songs?artist=Artist%20X", nil, token))
	if byArtist.Total != 2 || len(byArtist.Songs) != 2 {
		t.Fatalf("artist songs total=%d len=%d, want 2", byArtist.Total, len(byArtist.Songs))
	}
	for _, song := range byArtist.Songs {
		if song.Artist != "Artist X" || song.AlbumTitle != "Album A" {
			t.Fatalf("unexpected song: %+v", song)
		}
	}

	type revision struct {
		Revision int `json:"revision"`
	}
	current := revision{}
	platforms := []string{"Android", "Windows"}
	clients := []string{"croon", "vscode"}
	for i, track := range byArtist.Songs {
		resp := h.doJSON(t, http.MethodPut, "/works/"+itoa(track.WorkID)+"/position",
			map[string]any{"track_id": track.ID, "offset_ms": 0, "revision": current.Revision, "platform": platforms[i], "client_type": clients[i]}, token)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("save song position: %d", resp.StatusCode)
		}
		current = decode[revision](t, resp)
	}
	type recent struct {
		Items []struct {
			Song struct {
				ID     int64  `json:"id"`
				Title  string `json:"title"`
				Artist string `json:"artist"`
			} `json:"song"`
			Position struct {
				Platform   string `json:"platform"`
				ClientType string `json:"client_type"`
			} `json:"position"`
		} `json:"items"`
		Total int `json:"total"`
	}
	for i := range 2 {
		history := decode[recent](t, h.doJSON(t, http.MethodGet,
			"/recent?content_type=music&limit=1&offset="+itoa(int64(i)), nil, token))
		expected := byArtist.Songs[1-i]
		if history.Total != 2 || len(history.Items) != 1 ||
			history.Items[0].Song.ID != expected.ID || history.Items[0].Song.Title != expected.Title ||
			history.Items[0].Song.Artist != expected.Artist ||
			history.Items[0].Position.Platform != platforms[1-i] || history.Items[0].Position.ClientType != clients[1-i] {
			t.Fatalf("history page %d: %+v", i, history)
		}
	}

	filtered := decode[recent](t, h.doJSON(t, http.MethodGet,
		"/recent?content_type=music&limit=1&track_id="+itoa(byArtist.Songs[0].ID), nil, token))
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].Song.ID != byArtist.Songs[0].ID {
		t.Fatalf("filtered history: %+v", filtered)
	}

	// Detailed music history keeps the app independently from the platform.
	track := byArtist.Songs[1]
	now := time.Now().UTC()
	resp := h.doJSON(t, http.MethodPut, "/history/activity/30000000000000000000000000000001", map[string]any{
		"work_id": track.WorkID, "track_id": track.ID, "platform": "Windows",
		"client_type": "vscode", "device_name": "VS Code",
		"started_at": now.Add(-time.Second), "touched_at": now, "listened_ms": 1000,
	}, token)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("record song activity: %d", resp.StatusCode)
	}
	history := decode[recent](t, h.doJSON(t, http.MethodGet, "/history/activity?content_type=music", nil, token))
	if history.Total != 2 || len(history.Items) != 2 || history.Items[0].Song.ID != track.ID ||
		history.Items[0].Position.Platform != "Windows" || history.Items[0].Position.ClientType != "vscode" ||
		history.Items[1].Position.Platform != "Android" || history.Items[1].Position.ClientType != "croon" {
		t.Fatalf("detailed music history sources: %+v", history)
	}

	chapterPage := decode[struct {
		Tracks []struct {
			ID int64 `json:"id"`
		} `json:"tracks"`
		Total int `json:"total"`
	}](t, h.doJSON(t, http.MethodGet,
		"/works/"+itoa(byTitle["Album A"])+"/tracks?limit=1&offset=1", nil, token))
	if chapterPage.Total != 2 || len(chapterPage.Tracks) != 1 ||
		chapterPage.Tracks[0].ID != byArtist.Songs[1].ID {
		t.Fatalf("track page: %+v", chapterPage)
	}

	stats := decode[map[string]any](t, h.doJSON(t, http.MethodGet, "/stats", nil, token))
	if stats["music_artists"] != float64(2) || stats["music_sources"] != float64(1) {
		t.Fatalf("music stats: %+v", stats)
	}

	byAlbum := decode[songList](t, h.doJSON(t, http.MethodGet,
		"/music/songs?album_id="+itoa(byTitle["Album B"]), nil, token))
	if byAlbum.Total != 1 || len(byAlbum.Songs) != 1 || byAlbum.Songs[0].AlbumTitle != "Album B" {
		t.Fatalf("album B songs = %+v", byAlbum)
	}

	byQuery := decode[songList](t, h.doJSON(t, http.MethodGet,
		"/music/songs?q=Album%20B", nil, token))
	if byQuery.Total != 1 {
		t.Fatalf("query Album B total = %d, want 1", byQuery.Total)
	}

	page := decode[songList](t, h.doJSON(t, http.MethodGet,
		"/music/songs?limit=2&offset=2", nil, token))
	if page.Total != 3 || len(page.Songs) != 1 {
		t.Fatalf("page total=%d len=%d, want 3/1", page.Total, len(page.Songs))
	}

	// 没有音乐访问权限的账号看不到任何歌手/歌曲。
	create := h.doJSON(t, http.MethodPost, "/members", map[string]any{
		"handle": "limited", "secret": "secret123",
		"allowed_sources": []int64{999999},
	}, token)
	if create.StatusCode != http.StatusCreated {
		t.Fatalf("create member status = %d", create.StatusCode)
	}
	login := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "limited", "secret": "secret123",
	}, "")
	userToken := decode[struct {
		Token string `json:"token"`
	}](t, login).Token

	emptySongs := decode[songList](t, h.doJSON(t, http.MethodGet, "/music/songs"+sourceQuery, nil, userToken))
	if emptySongs.Total != 0 || len(emptySongs.Songs) != 0 {
		t.Fatalf("limited user songs = %+v", emptySongs)
	}
	emptyArtists := decode[artistList](t, h.doJSON(t, http.MethodGet, "/music/artists"+sourceQuery, nil, userToken))
	if emptyArtists.Total != 0 || len(emptyArtists.Artists) != 0 {
		t.Fatalf("limited user artists = %+v", emptyArtists)
	}
}
