package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"croon/server/internal/account"
	"croon/server/internal/auth"
	"croon/server/internal/catalog"
	"croon/server/internal/httpapi"
	"croon/server/internal/scanner"
	"croon/server/internal/store"
)

type harness struct {
	server *httptest.Server
	db     *store.DB
	repo   *account.Repo
	cat    *catalog.Repo
	scan   *scanner.Scanner
	tok    *auth.Tokenizer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, true)
}

func newHarnessWith(t *testing.T, allowSignup bool) *harness {
	t.Helper()
	return newHarnessConfigured(t, func(opts *httpapi.Options) {
		opts.AllowSignup = allowSignup
	})
}

func newHarnessConfigured(t *testing.T, configure func(*httpapi.Options)) *harness {
	t.Helper()

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	cat := catalog.NewRepo(db)
	sc := scanner.New(cat, scanner.NoopProber{}, 2, nil)
	tok := auth.NewTokenizer([]byte("test-secret"), time.Hour)
	opts := httpapi.Options{
		DB:       db,
		Tokens:   tok,
		Scanner:  sc,
		VaultKey: bytes.Repeat([]byte{7}, 32),
		DataDir:  t.TempDir(),
	}
	if configure != nil {
		configure(&opts)
	}
	srv := httptest.NewServer(httpapi.New(opts))
	t.Cleanup(func() {
		srv.Close()
		db.Close()
	})

	return &harness{server: srv, db: db, repo: account.NewRepo(db), cat: cat, scan: sc, tok: tok}
}

func (h *harness) seedAdmin(t *testing.T, handle, secret string) account.Member {
	t.Helper()
	return h.seed(t, handle, secret, true)
}

func (h *harness) seed(t *testing.T, handle, secret string, admin bool) account.Member {
	t.Helper()
	hash, err := auth.HashSecret(secret)
	if err != nil {
		t.Fatalf("hash secret: %v", err)
	}
	m, err := h.repo.Create(context.Background(), handle, hash, handle, admin)
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	return m
}

func (h *harness) tokenFor(t *testing.T, m account.Member) string {
	t.Helper()
	token, err := h.tok.Issue(auth.Principal{MemberID: m.ID, Admin: m.Admin})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	return token
}

func (h *harness) doJSON(t *testing.T, method, path string, payload any, token string) *http.Response {
	t.Helper()

	var body bytes.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		body = *bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, h.server.URL+path, &body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func decode[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return v
}

func TestHealthOK(t *testing.T) {
	h := newHarness(t)

	resp := h.doJSON(t, http.MethodGet, "/healthz", nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body := decode[map[string]string](t, resp)
	if body["status"] != "ok" {
		t.Fatalf("status field = %q, want ok", body["status"])
	}
}

func TestAbout(t *testing.T) {
	h := newHarness(t)

	resp := h.doJSON(t, http.MethodGet, "/about", nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body := decode[map[string]string](t, resp)
	if body["name"] != "croon-server" {
		t.Fatalf("name = %q", body["name"])
	}
	// 测试里没注入版本，回退成 dev，不能是空串。
	if body["version"] != "dev" {
		t.Fatalf("version = %q, want dev", body["version"])
	}
}

func TestUnknownRoute(t *testing.T) {
	h := newHarness(t)

	resp := h.doJSON(t, http.MethodGet, "/nope", nil, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestLoginRejectsWrongSecret(t *testing.T) {
	h := newHarness(t)
	h.seedAdmin(t, "admin", "correct-horse")

	resp := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "admin",
		"secret": "wrong",
	}, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestLoginRejectsUnknownHandle(t *testing.T) {
	h := newHarness(t)

	resp := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "nobody",
		"secret": "whatever",
	}, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestLoginThenMe(t *testing.T) {
	h := newHarness(t)
	m := h.seedAdmin(t, "admin", "correct-horse")

	resp := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "admin",
		"secret": "correct-horse",
	}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, want 200", resp.StatusCode)
	}

	login := decode[struct {
		Token  string `json:"token"`
		Member struct {
			ID     int64  `json:"id"`
			Handle string `json:"handle"`
			Admin  bool   `json:"admin"`
		} `json:"member"`
	}](t, resp)

	if login.Token == "" {
		t.Fatal("token is empty")
	}
	if login.Member.ID != m.ID || login.Member.Handle != "admin" || !login.Member.Admin {
		t.Fatalf("unexpected member: %+v", login.Member)
	}

	meResp := h.doJSON(t, http.MethodGet, "/me", nil, login.Token)
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("me status = %d, want 200", meResp.StatusCode)
	}
	me := decode[struct {
		Handle string `json:"handle"`
	}](t, meResp)
	if me.Handle != "admin" {
		t.Fatalf("me handle = %q, want admin", me.Handle)
	}
}

func TestMeRequiresToken(t *testing.T) {
	h := newHarness(t)

	resp := h.doJSON(t, http.MethodGet, "/me", nil, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestMeRejectsGarbageToken(t *testing.T) {
	h := newHarness(t)

	resp := h.doJSON(t, http.MethodGet, "/me", nil, "not-a-jwt")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}
