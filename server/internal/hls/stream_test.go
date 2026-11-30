package hls

import (
	"io"
	"log/slog"
	"os"
	"testing"
)

func testManager(t *testing.T) *Manager {
	t.Helper()
	return NewManager(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// 同一集被两个客户端同时播放时，各自的临时文件必须互不相同，
// 否则会互相截断，最后拼出一份坏缓存。
func TestCacheWriterUsesUniqueTempFiles(t *testing.T) {
	m := testManager(t)

	first, err := m.CacheWriter(7, FormatMP3)
	if err != nil {
		t.Fatalf("first writer: %v", err)
	}
	second, err := m.CacheWriter(7, FormatMP3)
	if err != nil {
		t.Fatalf("second writer: %v", err)
	}
	if first.tmp == second.tmp {
		t.Fatalf("two writers share the temp file %q", first.tmp)
	}

	if _, err := first.Write([]byte("first")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := second.Write([]byte("second")); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := first.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	second.Abort()

	if _, err := os.Stat(second.tmp); !os.IsNotExist(err) {
		t.Fatalf("aborted temp file should be gone, stat err = %v", err)
	}

	path, ok := m.CachedPath(7, FormatMP3)
	if !ok {
		t.Fatal("committed cache should be visible")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cache: %v", err)
	}
	if string(body) != "first" {
		t.Fatalf("cache content = %q, want %q", body, "first")
	}
}

// Abort 之后不能留下任何能被当成完整文件的残留。
func TestCacheWriterAbortLeavesNoCache(t *testing.T) {
	m := testManager(t)

	w, err := m.CacheWriter(9, FormatAAC)
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	if _, err := w.Write([]byte("half")); err != nil {
		t.Fatalf("write: %v", err)
	}
	w.Abort()

	if _, ok := m.CachedPath(9, FormatAAC); ok {
		t.Fatal("aborted transcode must not be served as cache")
	}
	if _, err := os.Stat(w.tmp); !os.IsNotExist(err) {
		t.Fatalf("temp file should be removed, stat err = %v", err)
	}
}

func TestCachePathSeparatesFormats(t *testing.T) {
	m := testManager(t)
	if m.cachePath(3, FormatAAC) == m.cachePath(3, FormatMP3) {
		t.Fatal("aac and mp3 must not share a cache file")
	}
}
