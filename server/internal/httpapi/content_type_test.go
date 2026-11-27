package httpapi_test

import (
	"net/http"
	"path/filepath"
	"testing"
)

// seedMusicLibrary 建一个音乐库（目录 = 专辑），扫描后返回 source id。
func seedMusicLibrary(t *testing.T, h *harness, token string) int64 {
	t.Helper()

	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "Album A", "01.mp3"), "song-one")
	writeAudio(t, filepath.Join(root, "Album A", "02.mp3"), "song-two")
	writeAudio(t, filepath.Join(root, "Album B", "01.mp3"), "song-three")

	resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title":        "音乐库",
		"root_path":    root,
		"content_type": "music",
	}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create source status = %d, want 201", resp.StatusCode)
	}
	src := decode[struct {
		ID          int64  `json:"id"`
		ContentType string `json:"content_type"`
		Layout      string `json:"layout"`
	}](t, resp)
	if src.ContentType != "music" {
		t.Fatalf("content_type = %q, want music", src.ContentType)
	}
	if src.Layout != "dir" {
		t.Fatalf("layout = %q, want dir", src.Layout)
	}

	scanResp := h.doJSON(t, http.MethodPost,
		"/library/sources/"+itoa(src.ID)+"/scan", nil, token)
	if scanResp.StatusCode != http.StatusOK {
		t.Fatalf("scan status = %d, want 200", scanResp.StatusCode)
	}
	return src.ID
}

func TestMusicSourceAndContentTypeFilter(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	seedMusicLibrary(t, h, token)
	seedLibrary(t, h, token) // 一只有声书，作品名「三体」

	type workList struct {
		Works []struct {
			ID          int64  `json:"id"`
			Title       string `json:"title"`
			ContentType string `json:"content_type"`
		} `json:"works"`
		Total int `json:"total"`
	}

	// 音乐：两个专辑目录。
	music := decode[workList](t, h.doJSON(t, http.MethodGet,
		"/works?content_type=music", nil, token))
	if music.Total != 2 {
		t.Fatalf("music total = %d, want 2", music.Total)
	}
	for _, w := range music.Works {
		if w.ContentType != "music" {
			t.Fatalf("work %d content_type = %q, want music", w.ID, w.ContentType)
		}
	}

	// 有声书：只有「三体」。
	books := decode[workList](t, h.doJSON(t, http.MethodGet,
		"/works?content_type=audiobook", nil, token))
	if books.Total != 1 {
		t.Fatalf("audiobook total = %d, want 1", books.Total)
	}
	if books.Works[0].Title != "三体" || books.Works[0].ContentType != "audiobook" {
		t.Fatalf("unexpected audiobook: %+v", books.Works[0])
	}

	// 不带筛选：全部 3 部。
	all := decode[workList](t, h.doJSON(t, http.MethodGet, "/works", nil, token))
	if all.Total != 3 {
		t.Fatalf("all total = %d, want 3", all.Total)
	}

	// 非法类型直接拒绝，而不是静默返回空。
	bad := h.doJSON(t, http.MethodGet, "/works?content_type=podcast", nil, token)
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid filter status = %d, want 400", bad.StatusCode)
	}
}

func TestWorkDetailReportsContentType(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedMusicLibrary(t, h, token)

	list := decode[struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}](t, h.doJSON(t, http.MethodGet, "/works?content_type=music", nil, token))
	if len(list.Works) == 0 {
		t.Fatal("no music works")
	}

	detail := decode[struct {
		Work struct {
			ContentType string `json:"content_type"`
		} `json:"work"`
	}](t, h.doJSON(t, http.MethodGet,
		"/works/"+itoa(list.Works[0].ID), nil, token))
	if detail.Work.ContentType != "music" {
		t.Fatalf("detail content_type = %q, want music", detail.Work.ContentType)
	}
}

func TestPatchWorkContentType(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	list := decode[struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}](t, h.doJSON(t, http.MethodGet, "/works", nil, token))
	if len(list.Works) == 0 {
		t.Fatal("no works")
	}
	workID := list.Works[0].ID

	resp := h.doJSON(t, http.MethodPatch, "/works/"+itoa(workID), map[string]string{
		"content_type": "music",
	}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch status = %d, want 200", resp.StatusCode)
	}
	patched := decode[struct {
		ContentType string `json:"content_type"`
	}](t, resp)
	if patched.ContentType != "music" {
		t.Fatalf("content_type = %q, want music", patched.ContentType)
	}

	// 非法的类型不能落库。
	bad := h.doJSON(t, http.MethodPatch, "/works/"+itoa(workID), map[string]string{
		"content_type": "podcast",
	}, token)
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid patch status = %d, want 400", bad.StatusCode)
	}
}

func TestSourcePatchContentTypeCascades(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	sourceID := seedLibrary(t, h, token)

	resp := h.doJSON(t, http.MethodPatch, "/library/sources/"+itoa(sourceID), map[string]string{
		"content_type": "music",
		"layout":       "dir",
	}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch source status = %d, want 200", resp.StatusCode)
	}

	works := decode[struct {
		Total int `json:"total"`
	}](t, h.doJSON(t, http.MethodGet, "/works?content_type=music", nil, token))
	if works.Total != 1 {
		t.Fatalf("music total after cascade = %d, want 1", works.Total)
	}

	// 音乐源不能改成 book 分组。
	bad := h.doJSON(t, http.MethodPatch, "/library/sources/"+itoa(sourceID), map[string]string{
		"layout": "book",
	}, token)
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("music + book layout status = %d, want 400", bad.StatusCode)
	}
}

func TestMusicSourceRejectsBookLayout(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title":        "音乐库",
		"root_path":    t.TempDir(),
		"content_type": "music",
		"layout":       "book",
	}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}

	bad := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title":        "音乐库",
		"root_path":    t.TempDir(),
		"content_type": "podcast",
	}, token)
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid content_type status = %d, want 400", bad.StatusCode)
	}
}

func TestStatsReportsContentTypeBreakdown(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedMusicLibrary(t, h, token)
	seedLibrary(t, h, token)

	st := decode[struct {
		Works           int `json:"works"`
		Tracks          int `json:"tracks"`
		MusicAlbums     int `json:"music_albums"`
		MusicTracks     int `json:"music_tracks"`
		AudiobookWorks  int `json:"audiobook_works"`
		AudiobookTracks int `json:"audiobook_tracks"`
	}](t, h.doJSON(t, http.MethodGet, "/stats", nil, token))

	if st.MusicAlbums != 2 || st.AudiobookWorks != 1 {
		t.Fatalf("albums=%d audiobooks=%d, want 2/1", st.MusicAlbums, st.AudiobookWorks)
	}
	if st.MusicTracks != 3 || st.AudiobookTracks != 2 {
		t.Fatalf("music tracks=%d audiobook tracks=%d, want 3/2", st.MusicTracks, st.AudiobookTracks)
	}
	if st.Works != 3 || st.Tracks != 5 {
		t.Fatalf("works=%d tracks=%d, want 3/5", st.Works, st.Tracks)
	}
}
