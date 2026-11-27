package plugin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/wasmtest"
)

func wasmPlugin(id int64, name string) catalog.Plugin {
	return catalog.Plugin{
		ID: id, Name: name, Kind: catalog.PluginKindWasm,
		Config: "{}", Enabled: true,
	}
}

func TestScrapeWasmStatic(t *testing.T) {
	payload := `{"candidates":[{"title":"三体","author":"刘慈欣","narrator":"某人"}]}`
	bin := wasmtest.Static(payload)

	c := NewClient()
	t.Cleanup(func() { c.Close(context.Background()) })

	items, err := c.ScrapeWasm(context.Background(),
		wasmPlugin(7, "fixture"), bin, Query{Title: "三体", Author: "刘慈欣"})
	if err != nil {
		t.Fatalf("ScrapeWasm: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d candidates, want 1", len(items))
	}
	got := items[0]
	if got.Title != "三体" || got.Author != "刘慈欣" || got.Narrator != "某人" {
		t.Fatalf("unexpected candidate: %+v", got)
	}
	// 来源插件名由服务端统一填，插件自己不用管。
	if got.Plugin != "fixture" {
		t.Fatalf("Plugin = %q, want fixture", got.Plugin)
	}
}

func TestScrapeWasmWithoutScrapeExport(t *testing.T) {
	c := NewClient()
	t.Cleanup(func() { c.Close(context.Background()) })

	_, err := c.ScrapeWasm(context.Background(), wasmPlugin(1, "broken"), wasmtest.NoScrape(), Query{})
	if err == nil {
		t.Fatal("expected an error for a module without scrape")
	}
	if !strings.Contains(err.Error(), "scrape") {
		t.Fatalf("error should mention scrape: %v", err)
	}
}

func TestScrapeWasmTimesOut(t *testing.T) {
	c := NewClient()
	t.Cleanup(func() { c.Close(context.Background()) })

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.ScrapeWasm(ctx, wasmPlugin(2, "loop"), wasmtest.InfiniteLoop(), Query{})
	if err == nil {
		t.Fatal("expected the infinite loop to be terminated")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("timeout took %s, the sandbox did not stop the loop", elapsed)
	}
	// wazero 关掉模块时返回 "module closed with context deadline exceeded"。
	if !strings.Contains(err.Error(), "deadline") && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateWasm(t *testing.T) {
	c := NewClient()
	t.Cleanup(func() { c.Close(context.Background()) })

	valid := wasmtest.Static(`{"candidates":[]}`)
	if err := c.ValidateWasm(context.Background(), valid); err != nil {
		t.Fatalf("valid module rejected: %v", err)
	}

	if err := c.ValidateWasm(context.Background(), wasmtest.NoScrape()); err == nil {
		t.Fatal("module without scrape should be rejected")
	}

	garbage := append([]byte{0x00, 0x61, 0x73, 0x6D, 0x01, 0x00, 0x00, 0x00}, 0xFF, 0xFF, 0xFF)
	if err := c.ValidateWasm(context.Background(), garbage); err == nil {
		t.Fatal("garbage should be rejected")
	}
}

func TestWasmHostFetch(t *testing.T) {
	var lastUA, lastBody, lastCtype string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastUA = r.UserAgent()
		switch r.URL.Path {
		case "/fail":
			w.WriteHeader(http.StatusTeapot)
		case "/big":
			_, _ = w.Write(make([]byte, maxFetchBody+1))
		case "/echo":
			lastBody = string(mustReadAll(r.Body))
			lastCtype = r.Header.Get("Content-Type")
			_, _ = io.WriteString(w, "posted")
		default:
			_, _ = io.WriteString(w, "hello")
		}
	}))
	defer srv.Close()

	h := &wasmHost{http: &http.Client{Timeout: 5 * time.Second}, name: "test"}
	ctx := context.Background()

	body, err := h.fetch(ctx, http.MethodGet, srv.URL+"/ok", nil, "")
	if err != nil || string(body) != "hello" {
		t.Fatalf("GET: body=%q err=%v", body, err)
	}
	if lastUA != "croon-server/1" {
		t.Fatalf("User-Agent = %q", lastUA)
	}

	body, err = h.fetch(ctx, http.MethodPost, srv.URL+"/echo", []byte(`{"q":1}`), "application/json")
	if err != nil || string(body) != "posted" {
		t.Fatalf("POST: body=%q err=%v", body, err)
	}
	if lastBody != `{"q":1}` || lastCtype != "application/json" {
		t.Fatalf("POST forwarded body=%q ctype=%q", lastBody, lastCtype)
	}

	if _, err := h.fetch(ctx, http.MethodGet, "file:///etc/passwd", nil, ""); err == nil {
		t.Fatal("file:// should be rejected")
	}
	if _, err := h.fetch(ctx, http.MethodGet, srv.URL+"/fail", nil, ""); err == nil {
		t.Fatal("non-2xx should be an error")
	}
	if _, err := h.fetch(ctx, http.MethodGet, srv.URL+"/big", nil, ""); err == nil {
		t.Fatal("oversized response should be an error")
	}
}

func TestPackUnpack(t *testing.T) {
	packed := pack64(4096, 123)
	ptr, size := unpack64(packed)
	if ptr != 4096 || size != 123 {
		t.Fatalf("unpack64 = (%d, %d)", ptr, size)
	}
}

func mustReadAll(r io.Reader) []byte {
	b, _ := io.ReadAll(r)
	return b
}
