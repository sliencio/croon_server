package httpapi_test

import (
	"net/http"
	"testing"
)

type playlistResponse struct {
	Playlist struct {
		ID          int64  `json:"id"`
		Title       string `json:"title"`
		ContentType string `json:"content_type"`
		ItemCount   int    `json:"item_count"`
	} `json:"playlist"`
	Works []struct {
		ID int64 `json:"id"`
	} `json:"works"`
	Songs []struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
	} `json:"songs"`
}

func TestMusicPlaylistFlow(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedMusicLibrary(t, h, token)

	songs := decode[struct {
		Songs []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"songs"`
	}](t, h.doJSON(t, http.MethodGet, "/music/songs", nil, token))
	if len(songs.Songs) < 3 {
		t.Fatalf("expected at least 3 songs, got %d", len(songs.Songs))
	}

	// 建歌单。
	resp := h.doJSON(t, http.MethodPost, "/playlists", map[string]string{
		"title":        "跑步",
		"content_type": "music",
	}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	created := decode[struct {
		ID          int64  `json:"id"`
		Title       string `json:"title"`
		ContentType string `json:"content_type"`
		ItemCount   int    `json:"item_count"`
	}](t, resp)
	if created.ContentType != "music" {
		t.Fatalf("content_type = %q, want music", created.ContentType)
	}
	plID := created.ID

	// 加两首歌。
	for _, song := range songs.Songs[:2] {
		add := h.doJSON(t, http.MethodPut,
			"/playlists/"+itoa(plID)+"/tracks/"+itoa(song.ID), nil, token)
		if add.StatusCode != http.StatusNoContent {
			t.Fatalf("add track status = %d, want 204", add.StatusCode)
		}
	}

	got := decode[playlistResponse](t, h.doJSON(t, http.MethodGet,
		"/playlists/"+itoa(plID), nil, token))
	if got.Playlist.ItemCount != 2 || len(got.Songs) != 2 || got.Works != nil {
		t.Fatalf("playlist = %+v", got.Playlist)
	}
	if got.Songs[0].ID != songs.Songs[0].ID || got.Songs[1].ID != songs.Songs[1].ID {
		t.Fatalf("songs order = %+v", got.Songs)
	}

	// 重排。
	reorder := h.doJSON(t, http.MethodPut,
		"/playlists/"+itoa(plID)+"/tracks/order", map[string]any{
			"track_ids": []int64{songs.Songs[1].ID, songs.Songs[0].ID},
		}, token)
	if reorder.StatusCode != http.StatusNoContent {
		t.Fatalf("reorder status = %d, want 204", reorder.StatusCode)
	}
	got = decode[playlistResponse](t, h.doJSON(t, http.MethodGet,
		"/playlists/"+itoa(plID), nil, token))
	if got.Songs[0].ID != songs.Songs[1].ID || got.Songs[1].ID != songs.Songs[0].ID {
		t.Fatalf("songs order after reorder = %+v", got.Songs)
	}

	// 删掉一首。
	del := h.doJSON(t, http.MethodDelete,
		"/playlists/"+itoa(plID)+"/tracks/"+itoa(songs.Songs[0].ID), nil, token)
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("delete track status = %d, want 204", del.StatusCode)
	}
	got = decode[playlistResponse](t, h.doJSON(t, http.MethodGet,
		"/playlists/"+itoa(plID), nil, token))
	if got.Playlist.ItemCount != 1 || len(got.Songs) != 1 {
		t.Fatalf("after delete = %+v", got.Playlist)
	}

	// 歌单不接受作品条目。
	works := decode[musicWorkList](t, h.doJSON(t, http.MethodGet,
		"/works?content_type=music", nil, token))
	wrong := h.doJSON(t, http.MethodPut,
		"/playlists/"+itoa(plID)+"/items/"+itoa(works.Works[0].ID), nil, token)
	if wrong.StatusCode != http.StatusBadRequest {
		t.Fatalf("add work to music playlist status = %d, want 400", wrong.StatusCode)
	}

	// 按类型筛选歌单。
	musicPl := decode[struct {
		Playlists []struct {
			ContentType string `json:"content_type"`
		} `json:"playlists"`
	}](t, h.doJSON(t, http.MethodGet, "/playlists?content_type=music", nil, token))
	if len(musicPl.Playlists) != 1 || musicPl.Playlists[0].ContentType != "music" {
		t.Fatalf("music playlists = %+v", musicPl.Playlists)
	}
}

func TestPlaylistKindsStaySeparate(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedMusicLibrary(t, h, token)
	seedLibrary(t, h, token) // 一只有声书

	songs := decode[struct {
		Songs []struct {
			ID int64 `json:"id"`
		} `json:"songs"`
	}](t, h.doJSON(t, http.MethodGet, "/music/songs", nil, token))
	musicTrack := songs.Songs[0].ID

	bookList := decode[struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}](t, h.doJSON(t, http.MethodGet, "/works?content_type=audiobook", nil, token))
	bookWork := bookList.Works[0].ID
	bookTracks := decode[struct {
		Tracks []struct {
			ID int64 `json:"id"`
		} `json:"tracks"`
	}](t, h.doJSON(t, http.MethodGet,
		"/works/"+itoa(bookWork)+"/tracks", nil, token))
	bookTrack := bookTracks.Tracks[0].ID

	// 新建书单：能放作品，不能放音轨。
	resp := h.doJSON(t, http.MethodPost, "/playlists", map[string]string{
		"title": "书单",
	}, token)
	bookPl := decode[struct {
		ID          int64  `json:"id"`
		ContentType string `json:"content_type"`
	}](t, resp).ID
	if code := h.doJSON(t, http.MethodPut,
		"/playlists/"+itoa(bookPl)+"/items/"+itoa(bookWork), nil, token).StatusCode; code != http.StatusNoContent {
		t.Fatalf("add work to book playlist status = %d, want 204", code)
	}
	if code := h.doJSON(t, http.MethodPut,
		"/playlists/"+itoa(bookPl)+"/tracks/"+itoa(musicTrack), nil, token).StatusCode; code != http.StatusBadRequest {
		t.Fatalf("add track to book playlist status = %d, want 400", code)
	}

	// 歌单不接受有声书的音轨。
	musicResp := h.doJSON(t, http.MethodPost, "/playlists", map[string]string{
		"title": "歌单", "content_type": "music",
	}, token)
	musicPl := decode[playlistResponse](t, musicResp).Playlist.ID
	if code := h.doJSON(t, http.MethodPut,
		"/playlists/"+itoa(musicPl)+"/tracks/"+itoa(bookTrack), nil, token).StatusCode; code != http.StatusBadRequest {
		t.Fatalf("add audiobook track to music playlist status = %d, want 400", code)
	}

	// 读回来的结构按类型区分：书单有 works，歌单有 songs。
	bookGot := decode[playlistResponse](t, h.doJSON(t, http.MethodGet,
		"/playlists/"+itoa(bookPl), nil, token))
	if bookGot.Playlist.ContentType != "audiobook" || len(bookGot.Works) != 1 || bookGot.Songs != nil {
		t.Fatalf("book playlist = %+v", bookGot)
	}

	// 建歌单时给非法类型要被拒绝。
	if code := h.doJSON(t, http.MethodPost, "/playlists", map[string]string{
		"title": "坏", "content_type": "podcast",
	}, token).StatusCode; code != http.StatusBadRequest {
		t.Fatalf("invalid playlist content_type status = %d, want 400", code)
	}
}

func TestCreateMusicPlaylistFromSongNames(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedMusicLibrary(t, h, token)

	resp := h.doJSON(t, http.MethodPost, "/playlists", map[string]any{
		"title":        "按名字建",
		"content_type": "music",
		"songs":        []string{"02", "01", "不存在的歌", "02"},
	}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	created := decode[struct {
		ID        int64  `json:"id"`
		Title     string `json:"title"`
		ItemCount int    `json:"item_count"`
		Songs     []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"songs"`
		Unmatched []string `json:"unmatched"`
	}](t, resp)
	if created.ItemCount != 2 || len(created.Songs) != 2 {
		t.Fatalf("created = %+v", created)
	}
	if len(created.Unmatched) != 1 || created.Unmatched[0] != "不存在的歌" {
		t.Fatalf("unmatched = %+v", created.Unmatched)
	}

	got := decode[playlistResponse](t, h.doJSON(t, http.MethodGet,
		"/playlists/"+itoa(created.ID), nil, token))
	if len(got.Songs) != 2 || got.Songs[0].Title != created.Songs[0].Title {
		t.Fatalf("playlist songs = %+v", got.Songs)
	}

	for _, path := range []string{"/playlists", "/playlists/" + itoa(created.ID) + "/songs"} {
		again := decode[struct {
			ID    int64
			Added int `json:"added_count"`
			Count int `json:"item_count"`
		}](t, h.doJSON(t, http.MethodPost, path, map[string]any{"title": " 按名字建 ", "songs": []string{"01", "02"}}, token))
		if again.ID != created.ID || again.Added != 0 || again.Count != 2 {
			t.Fatalf("repeat: %+v", again)
		}
	}
	// 一个都匹配不到时不创建空歌单。
	none := h.doJSON(t, http.MethodPost, "/playlists", map[string]any{
		"title":        "空歌单",
		"content_type": "music",
		"songs":        []string{"完全不存在"},
	}, token)
	if none.StatusCode != http.StatusBadRequest {
		t.Fatalf("no match status = %d, want 400", none.StatusCode)
	}
	list := decode[struct {
		Playlists []struct {
			Title string `json:"title"`
		} `json:"playlists"`
	}](t, h.doJSON(t, http.MethodGet, "/playlists?content_type=music", nil, token))
	for _, pl := range list.Playlists {
		if pl.Title == "空歌单" {
			t.Fatal("empty playlist should not be created")
		}
	}
}

func TestAppendSongsByNameToExistingPlaylist(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedMusicLibrary(t, h, token)
	pl := decode[struct{ ID int64 }](t, h.doJSON(t, http.MethodPost, "/playlists", map[string]any{"title": "追加测试", "songs": []string{"01"}}, token))
	path := "/playlists/" + itoa(pl.ID)
	resp := h.doJSON(t, http.MethodPost, path+"/songs", map[string]any{"songs": []string{"01", "02", "02"}}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST %s/songs: got %d, want 200", path, resp.StatusCode)
	}
	result := decode[struct {
		Added int `json:"added_count"`
		Count int `json:"item_count"`
	}](t, resp)
	if result.Added != 1 || result.Count != 2 {
		t.Fatalf("append result: %+v", result)
	}
	got := decode[playlistResponse](t, h.doJSON(t, http.MethodGet, path, nil, token))
	if len(got.Songs) != 2 || got.Songs[0].Title != "01" || got.Songs[1].Title != "02" {
		t.Fatalf("playlist songs: %+v", got.Songs)
	}
}
