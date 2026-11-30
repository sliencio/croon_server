package httpapi_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"croon/server/internal/hls"
	"croon/server/internal/httpapi"
)

// writeTestWAV 写一个 1 秒 8kHz 单声道 WAV，真实可解码。
func writeTestWAV(t *testing.T, path string) {
	t.Helper()
	const rate = 8000
	wav := make([]byte, 44+rate*2)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], rate)
	binary.LittleEndian.PutUint32(wav[28:], rate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], rate*2)
	for i := range rate {
		sample := int16(math.Sin(2*math.Pi*440*float64(i)/rate) * 3000)
		binary.LittleEndian.PutUint16(wav[44+2*i:], uint16(sample))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, wav, 0o644); err != nil {
		t.Fatalf("write wav: %v", err)
	}
}

func callJSON(t *testing.T, srv *httptest.Server, method, path string, payload any, token string) *http.Response {
	t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, srv.URL+path, body)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return res
}

// TestTranscodeEndpointResponse 检查转码端点返回的响应头与内容。
func TestTranscodeEndpointResponse(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("测试机没有 FFmpeg")
	}
	t.Setenv("CROON_FFMPEG", ffmpeg)

	h := newHarness(t)
	admin := h.tokenFor(t, h.seedAdmin(t, "tc-admin", "tc-secret"))

	root := t.TempDir()
	writeTestWAV(t, filepath.Join(root, "书", "01.wav"))

	dir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := httpapi.New(httpapi.Options{
		DB: h.db, Tokens: h.tok, Scanner: h.scan,
		DataDir: dir, HLS: hls.NewManager(dir, logger), Logger: logger,
		VaultKey: bytes.Repeat([]byte{7}, 32),
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()

	// 建媒体源并扫描
	create := callJSON(t, srv, http.MethodPost, "/library/sources",
		map[string]string{"title": "测试库", "root_path": root}, admin)
	if create.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(create.Body)
		create.Body.Close()
		t.Fatalf("create source: %d %s", create.StatusCode, body)
	}
	var src struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(create.Body).Decode(&src); err != nil {
		t.Fatal(err)
	}
	create.Body.Close()

	scan := callJSON(t, srv, http.MethodPost,
		"/library/sources/"+itoa(src.ID)+"/scan", nil, admin)
	if scan.StatusCode != http.StatusOK {
		t.Fatalf("scan: %d", scan.StatusCode)
	}
	scan.Body.Close()

	// 找音轨
	works := callJSON(t, srv, http.MethodGet, "/works", nil, admin)
	var list struct {
		Works []struct {
			ID int64 `json:"id"`
		} `json:"works"`
	}
	if err := json.NewDecoder(works.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	works.Body.Close()
	if len(list.Works) == 0 {
		t.Fatal("no works after scan")
	}
	tracks := callJSON(t, srv, http.MethodGet, "/works/"+itoa(list.Works[0].ID)+"/tracks", nil, admin)
	var tl struct {
		Tracks []struct {
			ID int64 `json:"id"`
		} `json:"tracks"`
	}
	if err := json.NewDecoder(tracks.Body).Decode(&tl); err != nil {
		t.Fatal(err)
	}
	tracks.Body.Close()
	if len(tl.Tracks) == 0 {
		t.Fatal("no tracks after scan")
	}

	// 请求转码
	cases := []struct {
		query      string
		contentTyp string
		header     string // 该格式的魔数位置
		marker     []byte
	}{
		{"", "audio/mp4", "ftyp", []byte("ftyp")},
		{"?format=aac", "audio/mp4", "ftyp", []byte("ftyp")},
		{"?format=mp3", "audio/mpeg", "", nil},
	}
	for _, tc := range cases {
		for _, rng := range []string{"", "bytes=0-"} {
			req, _ := http.NewRequest(http.MethodGet,
				srv.URL+"/tracks/"+itoa(tl.Tracks[0].ID)+"/transcode"+tc.query, nil)
			req.Header.Set("Authorization", "Bearer "+admin)
			if rng != "" {
				req.Header.Set("Range", rng)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("transcode%s: %v", tc.query, err)
			}
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()

			t.Logf("query=%-12q Range=%-10q -> status=%d len=%d type=%q",
				tc.query, rng, res.StatusCode, len(body), res.Header.Get("Content-Type"))
			if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
				t.Fatalf("status = %d, want 200/206", res.StatusCode)
			}
			if ct := res.Header.Get("Content-Type"); ct != tc.contentTyp {
				t.Fatalf("Content-Type = %q, want %q", ct, tc.contentTyp)
			}
			if len(body) < 8 {
				t.Fatalf("body too short: %d", len(body))
			}
			if tc.marker != nil && string(body[4:8]) != string(tc.marker) {
				t.Fatalf("body is not an mp4 (len=%d)", len(body))
			}
			if tc.contentTyp == "audio/mpeg" {
				// mp3 要么带 ID3v2 头，要么直接以帧同步 0xFF 开头。
				if !bytes.HasPrefix(body, []byte("ID3")) && body[0] != 0xFF {
					t.Fatalf("body does not look like mp3: % x", body[:8])
				}
			}
		}
	}

	// 未知格式要明确拒绝，而不是悄悄退回 AAC。
	bad, err := http.NewRequest(http.MethodGet,
		srv.URL+"/tracks/"+itoa(tl.Tracks[0].ID)+"/transcode?format=flac", nil)
	if err != nil {
		t.Fatal(err)
	}
	bad.Header.Set("Authorization", "Bearer "+admin)
	badRes, err := http.DefaultClient.Do(bad)
	if err != nil {
		t.Fatal(err)
	}
	badRes.Body.Close()
	if badRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("format=flac status = %d, want 400", badRes.StatusCode)
	}
}
