package scanner_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/scanner"
)

// 用户真实结构：一本书下面再按 001-400 这样分卷，另一本书的 .strm 直接放在书目录下。
func TestBookLayoutMergesPartFolders(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	writeFile(t, filepath.Join(root, "大奉打更人 - 头陀渊", "001-400", "001.mp3"))
	writeFile(t, filepath.Join(root, "大奉打更人 - 头陀渊", "001-400", "002.mp3"))
	writeFile(t, filepath.Join(root, "大奉打更人 - 头陀渊", "401-800", "001.mp3"))
	writeFile(t, filepath.Join(root, "盗墓笔记1之七星鲁王宫 - 周建龙", "01.(wma).strm"))
	writeFile(t, filepath.Join(root, "盗墓笔记1之七星鲁王宫 - 周建龙", "02.(wma).strm"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{
		Title:    "有声书",
		Kind:     "local",
		RootPath: root,
		Layout:   "book",
	})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	sc := scanner.New(repo, fixedProber{time.Minute}, 2, nil)
	result, err := sc.ScanSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	if result.Works != 2 {
		t.Errorf("works = %d, want 2（分卷不应被切成独立作品）", result.Works)
	}
	if result.Tracks != 5 {
		t.Errorf("tracks = %d, want 5", result.Tracks)
	}

	works, _, err := repo.ListWorks(ctx, "", 10, 0)
	if err != nil {
		t.Fatalf("list works: %v", err)
	}

	var df catalog.Work
	for _, w := range works {
		if w.Title == "大奉打更人 - 头陀渊" {
			df = w
		}
	}
	if df.ID == 0 {
		t.Fatalf("work 大奉打更人 not found, got %+v", works)
	}
	if df.TrackCount != 3 {
		t.Fatalf("track_count = %d, want 3", df.TrackCount)
	}

	tracks, err := repo.ListTracks(ctx, df.ID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	want := []string{"001-400/001", "001-400/002", "401-800/001"}
	if len(tracks) != len(want) {
		t.Fatalf("tracks = %d, want %d", len(tracks), len(want))
	}
	for i, w := range want {
		if tracks[i].Title != w {
			t.Errorf("track[%d] = %q, want %q", i, tracks[i].Title, w)
		}
	}
}

func TestDirLayoutSplitsEachFolder(t *testing.T) {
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
	result, err := sc.ScanSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	if result.Works != 2 {
		t.Errorf("works = %d, want 2（dir 模式下每个含音频的目录各算一部）", result.Works)
	}
}
