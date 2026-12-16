package plugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tetratelabs/wazero/api"
)

const maxHTTPRequest = 2 << 20

type wasmHTTPRequest struct {
	Method     string            `json:"method"`
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers"`
	Body       *string           `json:"body"`
	BodyBase64 *string           `json:"body_base64"`
	TimeoutMS  int               `json:"timeout_ms"`
}

type wasmHTTPResponse struct {
	Status     int         `json:"status"`
	Headers    http.Header `json:"headers"`
	Body       *string     `json:"body,omitempty"`
	BodyBase64 string      `json:"body_base64,omitempty"`
}

type wasmHTTPBatch struct {
	Requests []wasmHTTPRequest `json:"requests"`
}

// hostHTTPRequestBatch 一次接收多个请求，并发执行后按原顺序写回响应。
// 插件里没法开线程，要同时查多个平台只能靠这里。
func (c *Client) hostHTTPRequestBatch(ctx context.Context, m api.Module, ptr, size uint32) uint64 {
	h := c.hostFor(m)
	if h == nil {
		return 0
	}
	if size > maxHTTPRequest {
		h.fail(errors.New("HTTP batch exceeds size limit"))
		return 0
	}
	raw, err := readGuest(m, ptr, size)
	if err != nil {
		h.fail(err)
		return 0
	}
	var batch wasmHTTPBatch
	if err = json.Unmarshal(raw, &batch); err != nil {
		h.fail(errors.New("invalid HTTP batch JSON"))
		return 0
	}
	if len(batch.Requests) == 0 || len(batch.Requests) > 16 {
		h.fail(errors.New("HTTP batch must contain 1-16 requests"))
		return 0
	}
	responses := make([]*wasmHTTPResponse, len(batch.Requests))
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range batch.Requests {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			h.fail(ctx.Err())
			return 0
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-slots }()
			response, err := h.request(ctx, batch.Requests[i])
			if err == nil {
				responses[i] = response
			}
		}(i)
	}
	wg.Wait()
	data, err := json.Marshal(map[string]any{"responses": responses})
	if err != nil {
		h.fail(err)
		return 0
	}
	packed, err := h.writeGuest(ctx, m, data)
	if err != nil {
		h.fail(err)
		return 0
	}
	return packed
}

// hostHTTPRequest 接收 JSON 格式的请求，并将 JSON 响应写回插件内存。
func (c *Client) hostHTTPRequest(ctx context.Context, m api.Module, ptr, size uint32) uint64 {
	h := c.hostFor(m)
	if h == nil {
		return 0
	}
	if size > maxHTTPRequest {
		h.fail(errors.New("HTTP request exceeds size limit"))
		return 0
	}
	raw, err := readGuest(m, ptr, size)
	if err != nil {
		h.fail(err)
		return 0
	}
	var request wasmHTTPRequest
	if err = json.Unmarshal(raw, &request); err != nil {
		h.fail(errors.New("invalid HTTP request JSON"))
		return 0
	}
	response, err := h.request(ctx, request)
	if err != nil {
		h.fail(err)
		return 0
	}
	data, err := json.Marshal(response)
	if err != nil {
		h.fail(err)
		return 0
	}
	packed, err := h.writeGuest(ctx, m, data)
	if err != nil {
		h.fail(err)
		return 0
	}
	return packed
}

func validHTTPHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range []byte(name) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)) {
			continue
		}
		return false
	}
	return true
}

func (h *wasmHost) request(ctx context.Context, input wasmHTTPRequest) (*wasmHTTPResponse, error) {
	if len(input.URL) > 4096 {
		return nil, errors.New("HTTP URL exceeds size limit")
	}
	u, err := url.Parse(strings.TrimSpace(input.URL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, errors.New("invalid HTTP URL")
	}
	method := strings.ToUpper(input.Method)
	if method == "" {
		method = http.MethodGet
	}
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		return nil, errors.New("unsupported HTTP method")
	}
	if input.Body != nil && input.BodyBase64 != nil {
		return nil, errors.New("body and body_base64 cannot be used together")
	}
	var body []byte
	if input.Body != nil {
		body = []byte(*input.Body)
	}
	if input.BodyBase64 != nil {
		body, err = base64.StdEncoding.DecodeString(*input.BodyBase64)
		if err != nil {
			return nil, errors.New("invalid base64 body")
		}
	}
	if len(body) > 1<<20 {
		return nil, errors.New("HTTP body exceeds size limit")
	}
	if len(input.Headers) > 32 {
		return nil, errors.New("too many HTTP headers")
	}
	headerBytes := 0
	for name, value := range input.Headers {
		headerBytes += len(name) + len(value)
		lower := strings.ToLower(name)
		if !validHTTPHeaderName(name) || strings.ContainsAny(value, "\r\n\x00") || lower == "host" || lower == "content-length" || lower == "transfer-encoding" || lower == "connection" {
			return nil, errors.New("invalid or restricted HTTP header")
		}
	}
	if headerBytes > 16<<10 {
		return nil, errors.New("HTTP headers exceed size limit")
	}
	timeout := input.TimeoutMS
	if timeout == 0 {
		timeout = 15000
	}
	if timeout < 1 || timeout > 15000 {
		return nil, errors.New("HTTP timeout must be between 1 and 15000 milliseconds")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid HTTP request")
	}
	req.Header.Set("User-Agent", "croon-server/1")
	for name, value := range input.Headers {
		req.Header.Set(name, value)
	}
	// 禁止自动跳转，避免插件请求头意外转发给其他站点。
	client := *h.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("HTTP request failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFetchBody {
		return nil, errors.New("HTTP response exceeds size limit")
	}
	result := &wasmHTTPResponse{Status: resp.StatusCode, Headers: resp.Header}
	if utf8.Valid(data) {
		text := string(data)
		result.Body = &text
	} else {
		result.BodyBase64 = base64.StdEncoding.EncodeToString(data)
	}
	return result, nil
}
