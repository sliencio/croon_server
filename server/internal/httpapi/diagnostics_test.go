package httpapi_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"croon/server/internal/hls"
	"croon/server/internal/httpapi"
	"croon/server/internal/logbuf"
)

func requestDiagnostic(handler http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func TestDeveloperDiagnosticsRequireAdmin(t *testing.T) {
	h := newHarness(t)
	admin := h.tokenFor(t, h.seedAdmin(t, "diagnostic-admin", "diagnostic-secret"))
	member := h.tokenFor(t, h.seed(t, "diagnostic-member", "diagnostic-secret", false))
	buf := logbuf.New(20)
	logger := slog.New(logbuf.NewHandler(io.Discard, buf, nil))
	handler := httpapi.New(httpapi.Options{DB: h.db, Tokens: h.tok, Logs: buf, Logger: logger, DataDir: t.TempDir()})
	for _, route := range []struct{ method, path string }{
		{"GET", "/admin/diagnostics"},
		{"POST", "/admin/diagnostics/transcode"},
		{"DELETE", "/logs"},
	} {
		if got := requestDiagnostic(handler, route.method, route.path, "").Code; got != 401 {
			t.Fatalf("%s %s without login: %d", route.method, route.path, got)
		}
		if got := requestDiagnostic(handler, route.method, route.path, member).Code; got != 403 {
			t.Fatalf("%s %s as member: %d", route.method, route.path, got)
		}
	}
	res := requestDiagnostic(handler, "GET", "/admin/diagnostics", admin)
	if res.Code != 200 {
		t.Fatalf("GET diagnostics: %d %s", res.Code, res.Body)
	}
	var health map[string]struct{ OK bool }
	if err := json.Unmarshal(res.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if !health["database"].OK || !health["data_dir"].OK || health["ffmpeg"].OK {
		t.Fatalf("unexpected health checks: %+v", health)
	}
	res = requestDiagnostic(handler, "POST", "/admin/diagnostics/transcode", admin)
	if res.Code != 501 || !strings.Contains(res.Body.String(), "transcode_unavailable") {
		t.Fatalf("unavailable transcode: %d %s", res.Code, res.Body)
	}

	res = requestDiagnostic(handler, "GET", "/tracks/42/audio?token=private-test-token", "")
	if res.Code != 401 {
		t.Fatalf("expected failed media authentication: %d", res.Code)
	}
	logger.Info("plugin entry", "category", "plugin")
	res = requestDiagnostic(handler, "GET", "/logs?category=system", admin)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "invalid_token") ||
		!strings.Contains(res.Body.String(), "track_id") || strings.Contains(res.Body.String(), "private-test-token") {
		t.Fatalf("unexpected media log: %d %s", res.Code, res.Body)
	}
	if res := requestDiagnostic(handler, "DELETE", "/logs?category=system", admin); res.Code != 204 {
		t.Fatalf("clear system logs: %d %s", res.Code, res.Body)
	}
	if entries := buf.Snapshot(slog.LevelDebug, 0); len(entries) != 1 || entries[0].Message != "plugin entry" {
		t.Fatalf("clear affected another category: %+v", entries)
	}
}

func TestDeveloperTranscodeReturnsPlayableFormat(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("测试机没有 FFmpeg")
	}
	t.Setenv("CROON_FFMPEG", ffmpeg)
	dir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := newHarness(t)
	admin := h.tokenFor(t, h.seedAdmin(t, "transcode-admin", "transcode-secret"))
	handler := httpapi.New(httpapi.Options{
		DB: h.db, Tokens: h.tok, DataDir: dir, HLS: hls.NewManager(dir, logger), Logger: logger,
	})
	res := requestDiagnostic(handler, "POST", "/admin/diagnostics/transcode", admin)
	if res.Code != 200 {
		t.Fatalf("test transcode: %d %s", res.Code, res.Body)
	}
	var result struct{ Sample []byte }
	if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Sample) < 8 || string(result.Sample[4:8]) != "ftyp" {
		t.Fatal("transcode did not produce an MPEG-4 sample")
	}
	files, err := filepath.Glob(filepath.Join(dir, "transcode-test-*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("test left temporary files: %v %v", files, err)
	}
}
