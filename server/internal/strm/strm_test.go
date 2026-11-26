package strm

import (
	"os"
	"path/filepath"
	"testing"
)

func writeStrm(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write strm: %v", err)
	}
	return path
}

func TestResolveHTTP(t *testing.T) {
	dir := t.TempDir()
	path := writeStrm(t, dir, "a.strm", "https://cdn.example.com/audio/01.mp3\n")

	target, err := Resolve(path)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !target.Remote || target.Path != "https://cdn.example.com/audio/01.mp3" {
		t.Fatalf("got %+v", target)
	}
}

func TestResolveSkipsCommentsAndBlankLines(t *testing.T) {
	dir := t.TempDir()
	path := writeStrm(t, dir, "b.strm", "\n# 这是注释\n\n  http://example.com/x.m4a  \n")

	target, err := Resolve(path)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if target.Path != "http://example.com/x.m4a" {
		t.Fatalf("path = %q", target.Path)
	}
}

func TestResolveRelativePath(t *testing.T) {
	dir := t.TempDir()
	path := writeStrm(t, dir, "c.strm", "sub/01.mp3\n")

	target, err := Resolve(path)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	want := filepath.Join(dir, "sub", "01.mp3")
	if target.Remote || target.Path != want {
		t.Fatalf("got %+v, want %s", target, want)
	}
}

func TestResolveAbsolutePath(t *testing.T) {
	dir := t.TempDir()
	abs := filepath.Join(dir, "real.mp3")
	path := writeStrm(t, dir, "d.strm", abs+"\n")

	target, err := Resolve(path)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if target.Remote || target.Path != abs {
		t.Fatalf("got %+v, want %s", target, abs)
	}
}

func TestResolveFileScheme(t *testing.T) {
	dir := t.TempDir()
	path := writeStrm(t, dir, "e.strm", "file:///var/media/01.mp3\n")

	target, err := Resolve(path)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if target.Remote || target.Path != "/var/media/01.mp3" {
		t.Fatalf("got %+v", target)
	}
}

func TestResolveEmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := writeStrm(t, dir, "f.strm", "\n\n# 只有注释\n")

	if _, err := Resolve(path); err == nil {
		t.Fatal("expected error for empty strm file")
	}
}

func TestResolveMissingFile(t *testing.T) {
	if _, err := Resolve(filepath.Join(t.TempDir(), "nope.strm")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestResolveStripsBOM(t *testing.T) {
	dir := t.TempDir()
	path := writeStrm(t, dir, "g.strm", "\ufeffhttps://example.com/a.mp3\n")

	target, err := Resolve(path)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if target.Path != "https://example.com/a.mp3" {
		t.Fatalf("path = %q", target.Path)
	}
}
