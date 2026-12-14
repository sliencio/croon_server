package httpapi_test

import (
	"croon/server/internal/catalog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeAudio(t *testing.T, path string, payload string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(payload), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

// seedLibrary 建目录 → 建媒体源 → 扫描，返回 source id 与作品列表。
func seedLibrary(t *testing.T, h *harness, token string) int64 {
	t.Helper()

	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "三体", "01.mp3"), "chapter-one-content")
	writeAudio(t, filepath.Join(root, "三体", "02.mp3"), "chapter-two-content")

	resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title":     "测试库",
		"root_path": root,
	}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create source status = %d, want 201", resp.StatusCode)
	}
	src := decode[struct {
		ID int64 `json:"id"`
	}](t, resp)

	scanResp := h.doJSON(t, http.MethodPost,
		"/library/sources/"+itoa(src.ID)+"/scan", nil, token)
	if scanResp.StatusCode != http.StatusOK {
		t.Fatalf("scan status = %d, want 200", scanResp.StatusCode)
	}
	return src.ID
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestCreateSourceRequiresAdmin(t *testing.T) {
	h := newHarness(t)
	user := h.seed(t, "reader", "pw", false)
	token := h.tokenFor(t, user)

	resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title":     "x",
		"root_path": t.TempDir(),
	}, token)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

func TestCreateSourceRejectsMissingRoot(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title":     "不存在",
		"root_path": filepath.Join(t.TempDir(), "nope"),
	}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestCreateWebDAVSourceEncryptsCredential(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title":    "远程库",
		"kind":     "webdav",
		"url":      "https://dav.example.com/books",
		"username": "reader",
		"password": "super-secret-password",
	}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	src := decode[struct {
		ID   int64  `json:"id"`
		Kind string `json:"kind"`
	}](t, resp)
	if src.Kind != "webdav" {
		t.Fatalf("kind = %q, want webdav", src.Kind)
	}

	// 库里存的必须是密文，不能出现明文口令。
	var cfg string
	if err := h.db.QueryRow(`SELECT config FROM sources WHERE id = ?`, src.ID).Scan(&cfg); err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(cfg, "super-secret-password") {
		t.Fatalf("password stored in plaintext: %s", cfg)
	}
	if !strings.Contains(cfg, "password_enc") {
		t.Fatalf("config missing encrypted field: %s", cfg)
	}
}

func TestCreateWebDAVSourceRequiresURL(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title": "缺地址",
		"kind":  "webdav",
	}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestManualScanModes(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	src := seedLibrary(t, h, token)
	url := "/library/sources/" + itoa(src) + "/scan"
	tracks := func() []catalog.Track {
		works, _, err := h.cat.ListWorks(t.Context(), "", 10, 0)
		if err != nil || len(works) != 1 {
			t.Fatal(works, err)
		}
		items, err := h.cat.ListTracks(t.Context(), works[0].ID)
		if err != nil || len(items) != 2 {
			t.Fatal(items, err)
		}
		return items
	}
	before := tracks()
	for _, tc := range []struct {
		query string
		skip  int
	}{{"", 1}, {"?mode=full", 0}, {"?mode=incremental", 1}} {
		result := decode[struct{ Skipped, Tracks, Works int }](t, h.doJSON(t, "POST", url+tc.query, nil, token))
		if result.Skipped != tc.skip || result.Tracks != 2 || result.Works != 1 {
			t.Fatal(tc.query, result)
		}
	}
	after := tracks()
	if after[0].ID != before[0].ID || after[1].ID != before[1].ID {
		t.Fatal("全量扫描改变了音轨编号")
	}
	if resp := h.doJSON(t, "POST", url+"?mode=bad", nil, token); resp.StatusCode != 400 {
		t.Fatal(resp.StatusCode)
	}
}

func TestScanThenBrowseWorks(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	seedLibrary(t, h, token)

	listResp := h.doJSON(t, http.MethodGet, "/works", nil, token)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list works status = %d", listResp.StatusCode)
	}
	list := decode[struct {
		Works []struct {
			ID         int64  `json:"id"`
			Title      string `json:"title"`
			TrackCount int    `json:"track_count"`
		} `json:"works"`
		Total int `json:"total"`
	}](t, listResp)

	if list.Total != 1 || len(list.Works) != 1 {
		t.Fatalf("works total = %d, len = %d, want 1", list.Total, len(list.Works))
	}
	if list.Works[0].Title != "三体" {
		t.Fatalf("title = %q, want 三体", list.Works[0].Title)
	}
	if list.Works[0].TrackCount != 2 {
		t.Fatalf("track_count = %d, want 2", list.Works[0].TrackCount)
	}

	workID := list.Works[0].ID
	trackResp := h.doJSON(t, http.MethodGet, "/works/"+itoa(workID)+"/tracks", nil, token)
	if trackResp.StatusCode != http.StatusOK {
		t.Fatalf("tracks status = %d", trackResp.StatusCode)
	}
	tracks := decode[struct {
		Tracks []struct {
			ID      int64  `json:"id"`
			Ordinal int    `json:"ordinal"`
			Title   string `json:"title"`
		} `json:"tracks"`
	}](t, trackResp)

	if len(tracks.Tracks) != 2 {
		t.Fatalf("tracks = %d, want 2", len(tracks.Tracks))
	}
	if tracks.Tracks[0].Ordinal != 1 || tracks.Tracks[1].Ordinal != 2 {
		t.Fatalf("ordinals = %d,%d", tracks.Tracks[0].Ordinal, tracks.Tracks[1].Ordinal)
	}
}

func TestStreamTrackSupportsRange(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	workResp := h.doJSON(t, http.MethodGet, "/works", nil, token)
	work := decode[struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}](t, workResp)

	trackResp := h.doJSON(t, http.MethodGet, "/works/"+itoa(work.Works[0].ID)+"/tracks", nil, token)
	tracks := decode[struct {
		Tracks []struct {
			ID int64 `json:"id"`
		} `json:"tracks"`
	}](t, trackResp)

	req, err := http.NewRequest(http.MethodGet,
		h.server.URL+"/tracks/"+itoa(tracks.Tracks[0].ID)+"/audio", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=0-6")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get audio: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", resp.StatusCode)
	}
	if got := resp.Header.Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("Accept-Ranges = %q, want bytes", got)
	}

	body := make([]byte, 7)
	n, _ := resp.Body.Read(body)
	if string(body[:n]) != "chapter" {
		t.Fatalf("body = %q, want %q", body[:n], "chapter")
	}
}

func TestStreamTrackRequiresAuth(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	resp, err := http.Get(h.server.URL + "/tracks/1/audio")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestStreamTrackAcceptsQueryToken(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	resp, err := http.Get(h.server.URL + "/tracks/1/audio?token=" + token)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	// 没有 Range 头时 ServeContent 直接返回 200 全量。
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

func TestPositionLifecycleAndStaleConflict(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	workResp := h.doJSON(t, http.MethodGet, "/works", nil, token)
	work := decode[struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}](t, workResp)
	path := "/works/" + itoa(work.Works[0].ID) + "/position"

	// 初始：没有记录，返回全零。
	initial := h.doJSON(t, http.MethodGet, path, nil, token)
	if initial.StatusCode != http.StatusOK {
		t.Fatalf("initial get status = %d", initial.StatusCode)
	}
	initPos := decode[struct {
		Revision int64 `json:"revision"`
	}](t, initial)
	if initPos.Revision != 0 {
		t.Fatalf("initial revision = %d, want 0", initPos.Revision)
	}

	// 第一次写入 → revision 1。
	first := h.doJSON(t, http.MethodPut, path, map[string]any{
		"offset_ms": 1000,
		"revision":  0,
	}, token)
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first put status = %d", first.StatusCode)
	}
	firstPos := decode[struct {
		Revision int64 `json:"revision"`
		OffsetMS int64 `json:"offset_ms"`
	}](t, first)
	if firstPos.Revision != 1 || firstPos.OffsetMS != 1000 {
		t.Fatalf("first pos = %+v", firstPos)
	}

	// 用新 revision 再写一次 → revision 2。
	second := h.doJSON(t, http.MethodPut, path, map[string]any{
		"offset_ms":   5000,
		"revision":    1,
		"platform":    "iPhone",
		"device_name": " iPhone\n15 ",
	}, token)
	if second.StatusCode != http.StatusOK {
		t.Fatalf("second put status = %d", second.StatusCode)
	}

	// 拿旧 revision 0 覆盖 → 409，并且返回当前状态。
	stale := h.doJSON(t, http.MethodPut, path, map[string]any{
		"offset_ms": 10,
		"revision":  0,
	}, token)
	if stale.StatusCode != http.StatusConflict {
		t.Fatalf("stale put status = %d, want 409", stale.StatusCode)
	}
	conflict := decode[struct {
		Current struct {
			Revision   int64  `json:"revision"`
			OffsetMS   int64  `json:"offset_ms"`
			Platform   string `json:"platform"`
			DeviceName string `json:"device_name"`
		} `json:"current"`
	}](t, stale)
	if conflict.Current.Revision != 2 || conflict.Current.OffsetMS != 5000 {
		t.Fatalf("conflict payload = %+v, want revision 2 offset 5000", conflict.Current)
	}
	if conflict.Current.Platform != "iPhone" || conflict.Current.DeviceName != "iPhone 15" {
		t.Fatalf("playback device not preserved: %+v", conflict.Current)
	}
	recent := decode[struct {
		Items []struct {
			Position struct {
				Platform   string `json:"platform"`
				DeviceName string `json:"device_name"`
			} `json:"position"`
		} `json:"items"`
	}](t, h.doJSON(t, http.MethodGet, "/recent?content_type=audiobook", nil, token))
	if len(recent.Items) != 1 || recent.Items[0].Position.DeviceName != "iPhone 15" {
		t.Fatalf("audiobook history device: %+v", recent.Items)
	}
}

func TestPutPositionRejectsNegativeOffset(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token)

	resp := h.doJSON(t, http.MethodPut, "/works/1/position", map[string]any{
		"offset_ms": -5,
		"revision":  0,
	}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestPutPositionUnknownWork(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	resp := h.doJSON(t, http.MethodPut, "/works/999/position", map[string]any{
		"offset_ms": 1,
		"revision":  0,
	}, token)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}
