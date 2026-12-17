package httpapi_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"croon/server/internal/catalog"
)

func uploadCoverFile(t *testing.T, h *harness, token string, id int64, data []byte) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", "cover.png")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write cover: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, h.server.URL+"/works/"+itoa(id)+"/cover", &buf)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload cover: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestUploadedCoverIsLockedFromScrape(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, title := firstWork(t, h, token)

	uploaded := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01")
	resp := uploadCoverFile(t, h, token, id, uploaded)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload cover: %d", resp.StatusCode)
	}
	work := decode[struct {
		CoverHash    string `json:"cover_hash"`
		LockedFields int    `json:"locked_fields"`
	}](t, resp)
	if work.CoverHash == "" {
		t.Fatal("uploaded cover has no hash")
	}
	if work.LockedFields&catalog.LockCover == 0 {
		t.Fatalf("uploaded cover should be locked, locked_fields = %d", work.LockedFields)
	}

	scraped := []byte("\x89PNG\r\n\x1a\nscraped-cover-bytes")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(scraped)
	}))
	defer source.Close()
	resp = h.doJSON(t, http.MethodPost, "/works/"+itoa(id)+"/scrape/apply",
		map[string]any{"title": title, "cover_url": source.URL, "replace_metadata": true}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply scrape: %d", resp.StatusCode)
	}
	after := decode[struct {
		CoverHash string `json:"cover_hash"`
	}](t, resp)
	if after.CoverHash != work.CoverHash {
		t.Fatalf("locked cover was replaced: %q -> %q", work.CoverHash, after.CoverHash)
	}

	// 解锁后刮削才允许换封面。
	resp = h.doJSON(t, http.MethodPatch, "/works/"+itoa(id), map[string]any{"locked_fields": 0}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unlock: %d", resp.StatusCode)
	}
	resp = h.doJSON(t, http.MethodPost, "/works/"+itoa(id)+"/scrape/apply",
		map[string]any{"title": title, "cover_url": source.URL, "replace_metadata": true}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply scrape after unlock: %d", resp.StatusCode)
	}
	unlocked := decode[struct {
		CoverHash string `json:"cover_hash"`
	}](t, resp)
	if unlocked.CoverHash == work.CoverHash {
		t.Fatal("unlocked cover should follow scrape result")
	}
}

func TestLockedMetadataIsNotOverwrittenByScrape(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, title := firstWork(t, h, token)

	resp := h.doJSON(t, http.MethodPatch, "/works/"+itoa(id), map[string]any{
		"author":        "原作者",
		"narrator":      "原演播",
		"summary":       "原简介",
		"locked_fields": catalog.LockAll,
	}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch: %d", resp.StatusCode)
	}

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"))
	}))
	defer source.Close()
	resp = h.doJSON(t, http.MethodPost, "/works/"+itoa(id)+"/scrape/apply", map[string]any{
		"title":            title,
		"author":           "新作者",
		"narrator":         "新演播",
		"summary":          "新简介",
		"cover_url":        source.URL,
		"replace_metadata": true,
	}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply scrape: %d", resp.StatusCode)
	}
	work := decode[struct {
		Author       string `json:"author"`
		Narrator     string `json:"narrator"`
		Summary      string `json:"summary"`
		CoverHash    string `json:"cover_hash"`
		LockedFields int    `json:"locked_fields"`
	}](t, resp)
	if work.Author != "原作者" || work.Narrator != "原演播" || work.Summary != "原简介" {
		t.Fatalf("locked metadata was overwritten: %+v", work)
	}
	if work.CoverHash != "" {
		t.Fatalf("locked cover should not be filled by scrape: %+v", work)
	}
	if work.LockedFields != catalog.LockAll {
		t.Fatalf("locked_fields = %d, want %d", work.LockedFields, catalog.LockAll)
	}
}

func TestPatchWorkRejectsUnknownLockBits(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, _ := firstWork(t, h, token)

	resp := h.doJSON(t, http.MethodPatch, "/works/"+itoa(id), map[string]any{"locked_fields": 1 << 20}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid locked_fields status = %d, want 400", resp.StatusCode)
	}
}
