package plugin

import (
	"context"
	"croon/server/internal/wasmtest"
	"encoding/base64"
	"encoding/json"
	"github.com/tetratelabs/wazero"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWasmHTTPRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Platform") != "10" || r.Header.Get("AppId") != "50" {
			t.Error("请求头没有传递")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/other", http.StatusFound)
			return
		}
		if r.URL.Path == "/binary" {
			_, _ = w.Write([]byte{0xff, 0x00})
			return
		}
		data, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Reply", "收到")
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write(data)
	}))
	defer server.Close()
	h := &wasmHost{http: &http.Client{Timeout: 5 * time.Second}}
	body := "示例"
	response, err := h.request(context.Background(), wasmHTTPRequest{Method: "POST", URL: server.URL, Headers: map[string]string{"Platform": "10", "AppId": "50"}, Body: &body})
	if err != nil || response.Status != http.StatusTeapot || response.Body == nil || *response.Body != body || response.Headers.Get("X-Reply") == "" {
		t.Fatalf("响应错误: %+v %v", response, err)
	}
	binary, err := h.request(context.Background(), wasmHTTPRequest{URL: server.URL + "/binary", Headers: map[string]string{"Platform": "10", "AppId": "50"}})
	if err != nil || binary.Body != nil || binary.BodyBase64 != base64.StdEncoding.EncodeToString([]byte{0xff, 0}) {
		t.Fatalf("二进制响应错误: %+v %v", binary, err)
	}
	redirect, err := h.request(context.Background(), wasmHTTPRequest{URL: server.URL + "/redirect", Headers: map[string]string{"Platform": "10", "AppId": "50"}})
	if err != nil || redirect.Status != http.StatusFound {
		t.Fatalf("跳转处理错误: %+v %v", redirect, err)
	}
}

func TestWasmHTTPRequestInvalid(t *testing.T) {
	h := &wasmHost{http: &http.Client{Timeout: time.Second}}
	body := "a"
	encoded := "YQ=="
	cases := []wasmHTTPRequest{
		{URL: "file:///etc/passwd"}, {URL: "http://user:pass@example.com"},
		{URL: "http://example.com", Method: "CONNECT"}, {URL: "http://example.com", Headers: map[string]string{"Bad\nName": "x"}},
		{URL: "http://example.com", Headers: map[string]string{"Host": "other"}}, {URL: "http://example.com", Headers: map[string]string{"X-Test": "a\r\nb"}},
		{URL: "http://example.com", Body: &body, BodyBase64: &encoded}, {URL: "http://example.com", TimeoutMS: 15001},
		{URL: "http://example.com", Body: func() *string { s := strings.Repeat("x", (1<<20)+1); return &s }()},
	}
	for i, input := range cases {
		if _, err := h.request(context.Background(), input); err == nil {
			t.Fatalf("第 %d 个无效请求没有报错", i)
		}
	}
}

func TestWasmHTTPRequestFromGuest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Platform") != "10" {
			t.Error("插件请求头未传递")
		}
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("测试响应"))
	}))
	defer server.Close()
	request, _ := json.Marshal(wasmHTTPRequest{URL: server.URL, Headers: map[string]string{"Platform": "10"}})
	c := NewClient()
	ctx := context.Background()
	defer c.Close(ctx)
	rt, err := c.wazeroRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := rt.CompileModule(ctx, wasmtest.HTTPRequest(string(request)))
	if err != nil {
		t.Fatal(err)
	}
	host := &wasmHost{http: c.http, name: "测试"}
	c.states.Store("guest-http", host)
	defer c.states.Delete("guest-http")
	instance, err := rt.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName("guest-http").WithStartFunctions())
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close(ctx)
	raw, err := host.callScrape(ctx, instance, Query{Title: "测试"})
	if err != nil {
		t.Fatal(err)
	}
	var response wasmHTTPResponse
	if err = json.Unmarshal(raw, &response); err != nil || response.Status != http.StatusTeapot || response.Body == nil || *response.Body != "测试响应" {
		t.Fatalf("插件响应错误: %s %v", raw, err)
	}
}
