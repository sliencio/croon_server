package scanner_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/scanner"
)

type countingProber struct {
	mu  sync.Mutex
	n   int
	dur time.Duration
}

func (p *countingProber) Duration(context.Context, string) (time.Duration, error) {
	p.mu.Lock()
	p.n++
	p.mu.Unlock()
	return p.dur, nil
}

func (p *countingProber) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n
}

func TestRescanSkipsUnchangedWork(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "book", "01.mp3"))
	writeFile(t, filepath.Join(root, "book", "02.mp3"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "库", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	prober := &countingProber{dur: 2 * time.Minute}
	sc := scanner.New(repo, prober, 2, nil)

	first, err := sc.ScanSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if first.Skipped != 0 {
		t.Errorf("first scan skipped = %d, want 0", first.Skipped)
	}
	// 扫描只做索引，不读音频内容。
	if got := prober.count(); got != 0 {
		t.Errorf("scan probed %d files, want 0 (probing is a background job)", got)
	}
	sc.ProbeNow(ctx)
	if got := prober.count(); got != 2 {
		t.Errorf("probed %d files, want 2", got)
	}

	second, err := sc.ScanSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if second.Skipped != 1 {
		t.Errorf("second scan skipped = %d, want 1", second.Skipped)
	}
	sc.ProbeNow(ctx)
	if got := prober.count(); got != 2 {
		t.Errorf("unchanged rescan probed again: total %d, want 2", got)
	}
}

func TestRescanPreservesTrackIDs(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "book", "01.mp3"))
	writeFile(t, filepath.Join(root, "book", "02.mp3"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "库", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	sc := scanner.New(repo, &countingProber{dur: time.Minute}, 2, nil)

	if _, err := sc.ScanSource(ctx, src.ID); err != nil {
		t.Fatalf("first scan: %v", err)
	}

	works, _, err := repo.ListWorks(ctx, "", 10, 0)
	if err != nil {
		t.Fatalf("list works: %v", err)
	}
	workID := works[0].ID

	before, err := repo.ListTracks(ctx, workID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	beforeIDs := map[string]int64{}
	for _, tr := range before {
		beforeIDs[tr.FilePath] = tr.ID
	}

	// 往目录里加一章，触发一次真正的重扫（不是整目录跳过）。
	writeFile(t, filepath.Join(root, "book", "03.mp3"))
	if _, err := sc.ScanSource(ctx, src.ID); err != nil {
		t.Fatalf("second scan: %v", err)
	}

	after, err := repo.ListTracks(ctx, workID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	if len(after) != 3 {
		t.Fatalf("tracks = %d, want 3", len(after))
	}

	for _, tr := range after {
		if old, ok := beforeIDs[tr.FilePath]; ok && tr.ID != old {
			t.Errorf("track %q changed id %d -> %d", tr.FilePath, old, tr.ID)
		}
	}
}

func TestIncrementalRemoveDropsTrack(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "book", "01.mp3"))
	writeFile(t, filepath.Join(root, "book", "02.mp3"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "库", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	sc := scanner.New(repo, &countingProber{dur: time.Minute}, 2, nil)

	if _, err := sc.ScanSource(ctx, src.ID); err != nil {
		t.Fatalf("first scan: %v", err)
	}
	works, _, _ := repo.ListWorks(ctx, "", 10, 0)
	workID := works[0].ID

	if err := os.Remove(filepath.Join(root, "book", "01.mp3")); err != nil {
		t.Fatalf("remove file: %v", err)
	}
	if _, err := sc.ScanSource(ctx, src.ID); err != nil {
		t.Fatalf("rescan: %v", err)
	}

	tracks, err := repo.ListTracks(ctx, workID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("tracks = %d, want 1", len(tracks))
	}
	if filepath.Base(tracks[0].FilePath) != "02.mp3" {
		t.Errorf("surviving track = %q, want 02.mp3", tracks[0].FilePath)
	}
}

func TestChangedFileIsReprobed(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	file := filepath.Join(root, "book", "01.mp3")
	writeFile(t, file)

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "库", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	prober := &countingProber{dur: time.Minute}
	sc := scanner.New(repo, prober, 1, nil)

	if _, err := sc.ScanSource(ctx, src.ID); err != nil {
		t.Fatalf("first scan: %v", err)
	}
	sc.ProbeNow(ctx)
	if got := prober.count(); got != 1 {
		t.Fatalf("probed %d, want 1", got)
	}

	// 内容变了、mtime 也推后，指纹应当不同。
	if err := os.WriteFile(file, []byte("different-and-longer"), 0o644); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(file, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	if _, err := sc.ScanSource(ctx, src.ID); err != nil {
		t.Fatalf("rescan: %v", err)
	}
	sc.ProbeNow(ctx)
	if got := prober.count(); got != 2 {
		t.Fatalf("probed %d total, want 2 (changed file should be re-probed)", got)
	}
}
