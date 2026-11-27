package httpapi_test

import (
	"croon/server/internal/wasmtest"
	"net/http"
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
