package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayPrefixStripsBeforeRouting(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("GET /works/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "work:"+r.PathValue("id"))
	})

	h := withGatewayPrefix("/app/croon-server", mux)

	cases := []struct {
		name   string
		target string
		status int
		body   string
	}{
		{"带前缀的接口", "/app/croon-server/healthz", http.StatusOK, "ok"},
		{"带前缀的动态路由", "/app/croon-server/works/42", http.StatusOK, "work:42"},
		{"直连仍然可用", "/healthz", http.StatusOK, "ok"},
		{"前缀根少了斜杠", "/app/croon-server", http.StatusMovedPermanently, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))

			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if tc.body != "" && rec.Body.String() != tc.body {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.body)
			}
			if tc.status == http.StatusMovedPermanently {
				if loc := rec.Header().Get("Location"); loc != "/app/croon-server/" {
					t.Fatalf("Location = %q", loc)
				}
			}
		})
	}
}

func TestGatewayPrefixRedirectKeepsQuery(t *testing.T) {
	h := withGatewayPrefix("/app/croon-server", http.NotFoundHandler())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/croon-server?x=1", nil))

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/app/croon-server/?x=1" {
		t.Fatalf("Location = %q", loc)
	}
}

func TestServeWebInjectsBaseOnlyWithPrefix(t *testing.T) {
	t.Run("有前缀时注入 base", func(t *testing.T) {
		s := &Server{gatewayPrefix: "/app/croon-server"}
		rec := httptest.NewRecorder()
		s.serveWeb().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `<base href="/app/croon-server/">`) {
			t.Fatalf("missing base tag in %s", rec.Body.String())
		}
	})

	t.Run("直连时不注入", func(t *testing.T) {
		s := &Server{}
		rec := httptest.NewRecorder()
		s.serveWeb().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if strings.Contains(rec.Body.String(), "<base ") {
			t.Fatalf("unexpected base tag when no prefix")
		}
	})
}
