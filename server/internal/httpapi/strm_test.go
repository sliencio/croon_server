package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// seedStrmLibrary 建一个目录，里面放一个指向 target 的 .strm，返回作品 id 和音轨 id。
func seedStrmLibrary(t *testing.T, h *harness, token, target string) (int64, int64) {
	t.Helper()

	root := t.TempDir()
	dir := filepath.Join(root, "书")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01.strm"), []byte(target+"\n"), 0o644); err != nil {
		t.Fatalf("write strm: %v", err)
	}

	resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title": "strm 库", "root_path": root,
	}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create source status = %d", resp.StatusCode)
	}
	src := decode[struct {
		ID int64 `json:"id"`
	}](t, resp)

	scan := h.doJSON(t, http.MethodPost, "/library/sources/"+itoa(src.ID)+"/scan", nil, token)
	if scan.StatusCode != http.StatusOK {
		t.Fatalf("scan status = %d", scan.StatusCode)
	}

	works := h.doJSON(t, http.MethodGet, "/works", nil, token)
	work := decode[struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}](t, works)
	if len(work.Works) != 1 {
		t.Fatalf("works = %d, want 1", len(work.Works))
	}

	tracks := h.doJSON(t, http.MethodGet, "/works/"+itoa(work.Works[0].ID)+"/tracks", nil, token)
	tr := decode[struct {
		Tracks []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"tracks"`
	}](t, tracks)
	if len(tr.Tracks) != 1 {
		t.Fatalf("tracks = %d, want 1", len(tr.Tracks))
	}

	return work.Works[0].ID, tr.Tracks[0].ID
}

func TestStrmResolvesLocalTarget(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	audioPath := filepath.Join(t.TempDir(), "real.mp3")
	if err := os.WriteFile(audioPath, []byte("0123456789"), 0o644); err != nil {
		t.Fatalf("write audio: %v", err)
	}

	_, trackID := seedStrmLibrary(t, h, token, audioPath)
	if resp := h.doJSON(t, http.MethodGet, "/tracks/"+itoa(trackID)+"/strm-target", nil, token); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("local target must not be disclosed: %d", resp.StatusCode)
	}

	resp := h.doJSON(t, http.MethodGet, "/tracks/"+itoa(trackID)+"/audio", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body := make([]byte, 10)
	n, _ := resp.Body.Read(body)
	if string(body[:n]) != "0123456789" {
		t.Fatalf("body = %q", body[:n])
	}

	// Range 也必须生效，否则拖进度条不能用。
	req, _ := http.NewRequest(http.MethodGet, h.server.URL+"/tracks/"+itoa(trackID)+"/audio", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=2-5")
	rangeResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("range request: %v", err)
	}
	defer rangeResp.Body.Close()

	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status = %d, want 206", rangeResp.StatusCode)
	}
	part := make([]byte, 4)
	n, _ = rangeResp.Body.Read(part)
	if string(part[:n]) != "2345" {
		t.Fatalf("range body = %q", part[:n])
	}
}

func TestStrmReturnsRemoteTargetToAuthorizedClient(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	const target = "https://media.example.test/song.mp3?key=example"
	_, trackID := seedStrmLibrary(t, h, token, target)
	path := "/tracks/" + itoa(trackID) + "/strm-target"
	if resp := h.doJSON(t, http.MethodGet, path, nil, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated target lookup: %d", resp.StatusCode)
	}
	reply := h.doJSON(t, http.MethodGet, path, nil, token)
	if reply.StatusCode != http.StatusOK || reply.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("target status %d, headers %v", reply.StatusCode, reply.Header)
	}
	if got := decode[struct{ URL string }](t, reply); got.URL != target {
		t.Fatalf("target = %q, want %q", got.URL, target)
	}
}

func TestStrmProxiesRemoteURL(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=0-3" {
			w.Header().Set("Content-Range", "bytes 0-3/10")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("0123"))
			return
		}
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer upstream.Close()

	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	_, trackID := seedStrmLibrary(t, h, token, upstream.URL+"/a.mp3")

	req, _ := http.NewRequest(http.MethodGet, h.server.URL+"/tracks/"+itoa(trackID)+"/audio", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=0-3")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", resp.StatusCode)
	}
	body := make([]byte, 4)
	n, _ := resp.Body.Read(body)
	if string(body[:n]) != "0123" {
		t.Fatalf("body = %q", body[:n])
	}
}

func TestStrmBrokenFileReportsError(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	// 指向一个不存在的本地文件。
	_, trackID := seedStrmLibrary(t, h, token, filepath.Join(t.TempDir(), "missing.mp3"))

	resp := h.doJSON(t, http.MethodGet, "/tracks/"+itoa(trackID)+"/audio", nil, token)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}
