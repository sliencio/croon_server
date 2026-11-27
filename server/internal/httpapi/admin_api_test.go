package httpapi_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// firstWork 取书架上第一本书的 id 与标题。
func firstWork(t *testing.T, h *harness, token string) (int64, string) {
	t.Helper()

	resp := h.doJSON(t, http.MethodGet, "/works?limit=10", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list works status = %d, want 200", resp.StatusCode)
	}
	body := decode[struct {
		Works []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"works"`
	}](t, resp)
	if len(body.Works) == 0 {
		t.Fatal("no works after seeding")
	}
	return body.Works[0].ID, body.Works[0].Title
}

func listTrackIDs(t *testing.T, h *harness, token string, workID int64) []int64 {
	t.Helper()

	resp := h.doJSON(t, http.MethodGet, "/works/"+itoa(workID)+"/tracks", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list tracks status = %d, want 200", resp.StatusCode)
	}
	body := decode[struct {
		Tracks []struct {
			ID int64 `json:"id"`
		} `json:"tracks"`
	}](t, resp)

	ids := make([]int64, 0, len(body.Tracks))
	for _, tr := range body.Tracks {
		ids = append(ids, tr.ID)
	}
	return ids
}

func TestRenameAndReorderTracks(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	seedLibrary(t, h, token)
	workID, _ := firstWork(t, h, token)
	ids := listTrackIDs(t, h, token, workID)
	if len(ids) != 2 {
		t.Fatalf("got %d tracks, want 2", len(ids))
	}

	// 改名
	resp := h.doJSON(t, http.MethodPatch, "/tracks/"+itoa(ids[0]),
		map[string]string{"title": "第一章 开端"}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rename status = %d, want 200", resp.StatusCode)
	}

	// 倒序
	resp = h.doJSON(t, http.MethodPut, "/works/"+itoa(workID)+"/tracks/order",
		map[string][]int64{"track_ids": {ids[1], ids[0]}}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reorder status = %d, want 200", resp.StatusCode)
	}
	got := listTrackIDs(t, h, token, workID)
	if got[0] != ids[1] || got[1] != ids[0] {
		t.Fatalf("order = %v, want %v", got, []int64{ids[1], ids[0]})
	}

	// 空标题被拒
	resp = h.doJSON(t, http.MethodPatch, "/tracks/"+itoa(ids[0]),
		map[string]string{"title": "  "}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank title status = %d, want 400", resp.StatusCode)
	}

	// 残缺的顺序被拒
	resp = h.doJSON(t, http.MethodPut, "/works/"+itoa(workID)+"/tracks/order",
		map[string][]int64{"track_ids": {ids[0]}}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("partial order status = %d, want 400", resp.StatusCode)
	}
}

func TestTrackEditingRequiresAdmin(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	adminToken := h.tokenFor(t, admin)
	seedLibrary(t, h, adminToken)
	workID, _ := firstWork(t, h, adminToken)
	ids := listTrackIDs(t, h, adminToken, workID)

	user := h.seed(t, "reader", "pw", false)
	userToken := h.tokenFor(t, user)

	resp := h.doJSON(t, http.MethodPatch, "/tracks/"+itoa(ids[0]),
		map[string]string{"title": "x"}, userToken)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

func TestDeletedWorkStaysHiddenAfterRescan(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	sourceID := seedLibrary(t, h, token)
	workID, _ := firstWork(t, h, token)

	resp := h.doJSON(t, http.MethodDelete, "/works/"+itoa(workID), nil, token)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", resp.StatusCode)
	}

	resp = h.doJSON(t, http.MethodGet, "/works/"+itoa(workID), nil, token)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get after delete status = %d, want 404", resp.StatusCode)
	}

	// 重新扫描，被删的书不该再冒出来。
	resp = h.doJSON(t, http.MethodPost,
		"/library/sources/"+itoa(sourceID)+"/scan", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rescan status = %d, want 200", resp.StatusCode)
	}

	resp = h.doJSON(t, http.MethodGet, "/works?limit=10", nil, token)
	body := decode[struct {
		Total int `json:"total"`
	}](t, resp)
	if body.Total != 0 {
		t.Fatalf("works after rescan = %d, want 0", body.Total)
	}
}

func TestPatchSource(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	sourceID := seedLibrary(t, h, token)

	resp := h.doJSON(t, http.MethodPatch, "/library/sources/"+itoa(sourceID),
		map[string]any{"title": "换个名字", "layout": "dir"}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch status = %d, want 200", resp.StatusCode)
	}
	body := decode[struct {
		Title  string `json:"title"`
		Layout string `json:"layout"`
	}](t, resp)
	if body.Title != "换个名字" || body.Layout != "dir" {
		t.Fatalf("source = %+v", body)
	}

	resp = h.doJSON(t, http.MethodPatch, "/library/sources/"+itoa(sourceID),
		map[string]string{"root_path": filepath.Join(t.TempDir(), "does-not-exist")}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad root status = %d, want 400", resp.StatusCode)
	}
}

func TestBrowseFolders(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "有书", "01.mp3"), "x")
	if err := os.MkdirAll(filepath.Join(root, "空目录"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".hidden"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	resp := h.doJSON(t, http.MethodGet, "/library/folders?path="+root, nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body := decode[struct {
		Entries []struct {
			Name      string `json:"name"`
			HasTracks bool   `json:"has_tracks"`
		} `json:"entries"`
	}](t, resp)

	if len(body.Entries) != 2 {
		t.Fatalf("entries = %+v, want 2 (hidden dirs skipped)", body.Entries)
	}
	got := map[string]bool{}
	for _, e := range body.Entries {
		got[e.Name] = e.HasTracks
	}
	// 中文按码点排序，"有" 在 "空" 前面，所以按名字查而不是按下标断言。
	if has, ok := got["有书"]; !ok || !has {
		t.Errorf("有书 has_tracks = %v (present %v), want true", has, ok)
	}
	if has, ok := got["空目录"]; !ok || has {
		t.Errorf("空目录 has_tracks = %v (present %v), want false", has, ok)
	}
}

func TestTestSourceEndpoint(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "书", "01.mp3"), "x")
	writeAudio(t, filepath.Join(root, "书", "02.mp3"), "x")

	resp := h.doJSON(t, http.MethodPost, "/library/sources/test",
		map[string]string{"kind": "local", "root_path": root}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	ok := decode[struct {
		OK     bool `json:"ok"`
		Tracks int  `json:"tracks"`
	}](t, resp)
	if !ok.OK || ok.Tracks != 2 {
		t.Fatalf("result = %+v, want ok with 2 tracks", ok)
	}

	resp = h.doJSON(t, http.MethodPost, "/library/sources/test",
		map[string]string{"kind": "local", "root_path": filepath.Join(root, "没有这回事")}, token)
	bad := decode[struct {
		OK bool `json:"ok"`
	}](t, resp)
	if bad.OK {
		t.Fatal("expected ok=false for a missing directory")
	}
}

func TestRestoreRejectsNonArchive(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "not-a-backup.tar.gz")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write([]byte("this is not gzip")); err != nil {
		t.Fatalf("write: %v", err)
	}
	mw.Close()

	req, err := http.NewRequest(http.MethodPost, h.server.URL+"/admin/backup/restore", &buf)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		var detail map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&detail)
		t.Fatalf("status = %d, want 400 (%v)", resp.StatusCode, detail)
	}
}
