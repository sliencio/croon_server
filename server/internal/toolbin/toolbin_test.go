package toolbin

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeTool(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestResolveEnvOverrideWins(t *testing.T) {
	dir := t.TempDir()
	writeTool(t, filepath.Join(dir, "bin", "ffprobe"), 0o755)

	t.Setenv("CROON_TEST_FFPROBE", "/custom/ffprobe")
	got, ok := resolve(dir, "CROON_TEST_FFPROBE", "ffprobe")
	if !ok || got != "/custom/ffprobe" {
		t.Fatalf("got %q ok=%v, want env override", got, ok)
	}
}

func TestResolvePrefersBundledBin(t *testing.T) {
	dir := t.TempDir()
	bundled := filepath.Join(dir, "bin", "ffprobe")
	writeTool(t, bundled, 0o755)

	got, ok := resolve(dir, "CROON_TEST_UNSET", "ffprobe")
	if !ok || got != bundled {
		t.Fatalf("got %q ok=%v, want %q", got, ok, bundled)
	}
}

func TestResolveFallsBackToExecutableDir(t *testing.T) {
	dir := t.TempDir()
	beside := filepath.Join(dir, "ffprobe")
	writeTool(t, beside, 0o755)

	got, ok := resolve(dir, "CROON_TEST_UNSET", "ffprobe")
	if !ok || got != beside {
		t.Fatalf("got %q ok=%v, want %q", got, ok, beside)
	}
}

func TestResolveSkipsNonExecutableFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不看执行位")
	}

	dir := t.TempDir()
	writeTool(t, filepath.Join(dir, "bin", "ffprobe"), 0o644)

	got, ok := resolve(dir, "CROON_TEST_UNSET", "ffprobe")
	if ok && got == filepath.Join(dir, "bin", "ffprobe") {
		t.Fatal("non-executable file must not be selected")
	}
}

func TestResolveMissingReturnsBareName(t *testing.T) {
	dir := t.TempDir()
	const name = "croon-no-such-tool-xyz"
	got, ok := resolve(dir, "CROON_TEST_UNSET", name)
	if ok {
		t.Fatalf("expected not found, got %q", got)
	}
	if got != name {
		t.Fatalf("got %q, want bare name", got)
	}
}

func TestResolveEmptyExeDirStillChecksPath(t *testing.T) {
	const name = "croon-no-such-tool-xyz"
	got, ok := resolve("", "CROON_TEST_UNSET", name)
	if ok {
		t.Fatalf("expected not found, got %q", got)
	}
	if got != name {
		t.Fatalf("got %q, want bare name", got)
	}
}
