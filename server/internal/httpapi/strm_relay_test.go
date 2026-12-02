package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSTRMRelayPreservesRealRangeAndNormalizesAudioType(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/vorbis")
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes 0-1/4")
			w.Header().Set("Content-Length", "2")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("Og"))
		} else {
			w.Header().Set("Content-Length", "4")
			_, _ = w.Write([]byte("OggS"))
		}
	}))
	defer upstream.Close()
	server := &Server{}
	target := upstream.URL + "/audio.ogg?key=fixture"
	req := httptest.NewRequest(http.MethodGet, "/tracks/1/audio", nil)
	req.Header.Set("Range", "bytes=0-1")
	response := httptest.NewRecorder()
	server.relayURL(response, req, target)
	if response.Code != 206 || response.Header().Get("Content-Type") != "audio/ogg" ||
		response.Header().Get("Accept-Ranges") != "bytes" || response.Header().Get("Content-Range") != "bytes 0-1/4" {
		t.Fatalf("invalid partial response: %d %v", response.Code, response.Header())
	}

	response = httptest.NewRecorder()
	server.relayURL(response, httptest.NewRequest(http.MethodHead, "/tracks/1/audio", nil), target)
	if response.Code != 200 || response.Header().Get("Content-Length") != "4" ||
		response.Header().Get("Accept-Ranges") != "" || response.Body.Len() != 0 {
		t.Fatalf("invalid HEAD response: %d %v %q", response.Code, response.Header(), response.Body.String())
	}
}

func TestTrackAudioFormat(t *testing.T) {
	for path, want := range map[string]string{
		"strm:/library/歌名.(OGG).strm": "ogg",
		"strm:/library/歌名.flac.strm":  "flac",
		"strm:/library/无格式.strm":      "",
		"/library/本地.opus":            "opus",
	} {
		if got := trackAudioFormat(path); got != want {
			t.Errorf("trackAudioFormat(%q) = %q, want %q", path, got, want)
		}
	}
}
