package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// 封面是内容寻址的：URL 带的指纹和当前图片一致时才能长期缓存，
// 换图之后旧指纹必须失效，客户端才会去取新图。
func TestCoverCacheFollowsContentHash(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, title := firstWork(t, h, token)

	image := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(image)
	}))
	defer source.Close()

	resp := h.doJSON(t, http.MethodPost, "/works/"+itoa(id)+"/scrape/apply",
		map[string]any{"title": title, "cover_url": source.URL}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply cover: %d", resp.StatusCode)
	}
	work := decode[struct {
		CoverHash string `json:"cover_hash"`
	}](t, resp)
	if work.CoverHash == "" {
		t.Fatal("scraped cover has no content hash")
	}

	basic := func(version string, extra map[string]string) *http.Response {
		t.Helper()
		query := url.Values{"token": {token}}
		if version != "" {
			query.Set("v", version)
		}
		req, err := http.NewRequest(http.MethodGet, h.server.URL+"/works/"+itoa(id)+"/cover?"+query.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for key, value := range extra {
			req.Header.Set(key, value)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}

	current := basic(work.CoverHash, nil)
	if current.StatusCode != http.StatusOK {
		t.Fatalf("cover with matching hash = %d", current.StatusCode)
	}
	if got := current.Header.Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("matching hash should be immutable, got %q", got)
	}
	if got := current.Header.Get("ETag"); got != `"`+work.CoverHash+`"` {
		t.Fatalf("etag = %q", got)
	}

	stale := basic("stale-version", nil)
	if got := stale.Header.Get("Cache-Control"); strings.Contains(got, "immutable") {
		t.Fatalf("stale hash must not be immutable, got %q", got)
	}

	revalidated := basic("", map[string]string{"If-None-Match": `"` + work.CoverHash + `"`})
	if revalidated.StatusCode != http.StatusNotModified {
		t.Fatalf("if-none-match = %d", revalidated.StatusCode)
	}
}
