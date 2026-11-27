package httpapi_test

import (
	"bytes"
	"croon/server/internal/wasmtest"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestScrapeRejectsDifferentTitleAndPreservesMetadata(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, title := firstWork(t, h, token)
	resp := uploadWasmPlugin(t, h, token, "source", "", wasmtest.Static(`{"candidates":[{"title":"wrong title"},{"title":"三体","author":"new author"}]}`))
	if resp.StatusCode != http.StatusCreated {
		t.Fatal(resp.StatusCode)
	}
	resp = h.doJSON(t, http.MethodPost, "/works/"+itoa(id)+"/scrape", map[string]any{}, token)
	result := decode[struct {
		Candidates []struct {
			Title string `json:"title"`
		} `json:"candidates"`
	}](t, resp)
	for _, c := range result.Candidates {
		if c.Title != title {
			t.Fatalf("unexpected title %q for %q", c.Title, title)
		}
	}
	resp = h.doJSON(t, http.MethodPost, "/works/"+itoa(id)+"/scrape/apply", map[string]any{"title": "wrong title", "author": "wrong"}, token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("mismatched title status: %d", resp.StatusCode)
	}
	resp = h.doJSON(t, http.MethodPatch, "/works/"+itoa(id), map[string]any{"author": "existing"}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch: %d", resp.StatusCode)
	}
	resp = h.doJSON(t, http.MethodPost, "/works/"+itoa(id)+"/scrape/apply", map[string]any{"title": title, "author": "new", "summary": "summary"}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply: %d", resp.StatusCode)
	}
	work := decode[struct {
		Title   string `json:"title"`
		Author  string `json:"author"`
		Summary string `json:"summary"`
	}](t, resp)
	if work.Title != title || work.Author != "existing" || work.Summary != "summary" {
		t.Fatalf("unexpected work: %+v", work)
	}
}

func TestScrapedCoverCanBeLoadedByBrowser(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, title := firstWork(t, h, token)
	image := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(image) }))
	defer source.Close()
	resp := h.doJSON(t, http.MethodPost, "/works/"+itoa(id)+"/scrape/apply", map[string]any{"title": title, "cover_url": source.URL}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply cover: %d", resp.StatusCode)
	}
	resp, err := http.Get(h.server.URL + "/works/" + itoa(id) + "/cover?token=" + url.QueryEscape(token))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || !bytes.Equal(data, image) {
		t.Fatalf("cover status %d, content %q, err %v", resp.StatusCode, data, err)
	}
	resp = h.doJSON(t, http.MethodGet, "/works/"+itoa(id)+"/cover", nil, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated cover: %d", resp.StatusCode)
	}
}
