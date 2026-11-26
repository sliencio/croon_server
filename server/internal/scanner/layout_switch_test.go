package scanner_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/scanner"
)

// 切换分组方式后重扫，旧模式下产生的作品必须被清掉，
// 否则「按目录」留下的分卷作品会和「按书」的新作品同时存在。
func TestSwitchingLayoutRemovesStaleWorks(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	writeFile(t, filepath.Join(root, "书", "上册", "001.mp3"))
	writeFile(t, filepath.Join(root, "书", "下册", "001.mp3"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{
		Title:    "有声书",
		Kind:     "local",
		RootPath: root,
		Layout:   "dir",
	})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	sc := scanner.New(repo, fixedProber{time.Minute}, 2, nil)

	first, err := sc.ScanSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if first.Works != 2 {
		t.Fatalf("dir layout works = %d, want 2", first.Works)
	}

	if err := repo.SetSourceLayout(ctx, src.ID, "book"); err != nil {
		t.Fatalf("set layout: %v", err)
	}

	second, err := sc.ScanSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if second.Works != 1 {
		t.Fatalf("book layout works = %d, want 1", second.Works)
	}

	works, total, err := repo.ListWorks(ctx, "", 10, 0)
	if err != nil {
		t.Fatalf("list works: %v", err)
	}
	if total != 1 {
		t.Fatalf("残留作品：total = %d, want 1 (%+v)", total, works)
	}
	if works[0].Title != "书" {
		t.Errorf("title = %q, want 书", works[0].Title)
	}
	if works[0].TrackCount != 2 {
		t.Errorf("track_count = %d, want 2", works[0].TrackCount)
	}
}
