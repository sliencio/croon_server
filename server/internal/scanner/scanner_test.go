package scanner_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/scanner"
	"croon/server/internal/store"
)

type fixedProber struct{ d time.Duration }

func (p fixedProber) Duration(context.Context, string) (time.Duration, error) { return p.d, nil }

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("fake-audio"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func newRepo(t *testing.T) *catalog.Repo {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return catalog.NewRepo(db)
}

func TestScanGroupsDirectoriesIntoWorks(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	writeFile(t, filepath.Join(root, "book-a", "第10章.mp3"))
	writeFile(t, filepath.Join(root, "book-a", "第2章.mp3"))
	writeFile(t, filepath.Join(root, "book-a", "第1章.mp3"))
	writeFile(t, filepath.Join(root, "book-b", "01.flac"))
	writeFile(t, filepath.Join(root, "notes.txt"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "我的库", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	sc := scanner.New(repo, fixedProber{3 * time.Minute}, 4, nil)
	result, err := sc.ScanSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	// 时长由后台任务补，测试里同步跑一轮。
	sc.ProbeNow(ctx)
	if result.Works != 2 {
		t.Errorf("works = %d, want 2", result.Works)
	}
	if result.Tracks != 4 {
		t.Errorf("tracks = %d, want 4 (txt must be ignored)", result.Tracks)
	}

	works, total, err := repo.ListWorks(ctx, "", 50, 0)
	if err != nil {
		t.Fatalf("list works: %v", err)
	}
	if total != 2 {
		t.Fatalf("total works = %d, want 2", total)
	}

	var bookA catalog.Work
	for _, w := range works {
		if w.Title == "book-a" {
			bookA = w
		}
	}
	if bookA.ID == 0 {
		t.Fatal("work book-a not found")
	}
	if bookA.TrackCount != 3 {
		t.Errorf("book-a track_count = %d, want 3", bookA.TrackCount)
	}
	if want := int64(3 * 3 * 60 * 1000); bookA.TotalMS != want {
		t.Errorf("book-a total_ms = %d, want %d", bookA.TotalMS, want)
	}

	tracks, err := repo.ListTracks(ctx, bookA.ID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	want := []string{"第1章", "第2章", "第10章"}
	for i, w := range want {
		if tracks[i].Title != w {
			t.Errorf("track[%d] = %q, want %q", i, tracks[i].Title, w)
		}
		if tracks[i].Ordinal != i+1 {
			t.Errorf("track[%d] ordinal = %d, want %d", i, tracks[i].Ordinal, i+1)
		}
	}
}

func TestScanIsIdempotent(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "solo", "01.mp3"))
	writeFile(t, filepath.Join(root, "solo", "02.mp3"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "库", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	sc := scanner.New(repo, fixedProber{time.Minute}, 2, nil)

	for i := 0; i < 3; i++ {
		if _, err := sc.ScanSource(ctx, src.ID); err != nil {
			t.Fatalf("scan #%d: %v", i+1, err)
		}
	}

	works, total, err := repo.ListWorks(ctx, "", 50, 0)
	if err != nil {
		t.Fatalf("list works: %v", err)
	}
	if total != 1 {
		t.Fatalf("works = %d, want 1 after repeated scans", total)
	}
	tracks, err := repo.ListTracks(ctx, works[0].ID)
	if err != nil {
		t.Fatalf("list tracks: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("tracks = %d, want 2 after repeated scans", len(tracks))
	}
}

func TestScanRootFilesBecomeSourceTitledWork(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "01.mp3"))
	writeFile(t, filepath.Join(root, "02.mp3"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "单本有声书", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	sc := scanner.New(repo, fixedProber{time.Minute}, 2, nil)
	if _, err := sc.ScanSource(ctx, src.ID); err != nil {
		t.Fatalf("scan: %v", err)
	}

	works, total, err := repo.ListWorks(ctx, "", 50, 0)
	if err != nil {
		t.Fatalf("list works: %v", err)
	}
	if total != 1 {
		t.Fatalf("works = %d, want 1", total)
	}
	if works[0].Title != "单本有声书" {
		t.Errorf("title = %q, want source title", works[0].Title)
	}
}

func TestScanMissingRootFails(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "不存在", Kind: "local", RootPath: filepath.Join(t.TempDir(), "nope")})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	sc := scanner.New(repo, fixedProber{time.Minute}, 1, nil)
	if _, err := sc.ScanSource(ctx, src.ID); err == nil {
		t.Fatal("expected error for missing root")
	}
}

func TestScanSkipsIgnoredWork(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "book-a", "01.mp3"))
	writeFile(t, filepath.Join(root, "book-b", "01.mp3"))

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "库", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	if err := repo.IgnorePath(ctx, src.ID, "book-a"); err != nil {
		t.Fatalf("ignore: %v", err)
	}

	sc := scanner.New(repo, &countingProber{dur: time.Minute}, 2, nil)
	result, err := sc.ScanSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if result.Works != 1 {
		t.Fatalf("works = %d, want 1", result.Works)
	}

	works, total, err := repo.ListWorks(ctx, "", 50, 0)
	if err != nil {
		t.Fatalf("list works: %v", err)
	}
	if total != 1 || len(works) != 1 || works[0].RelPath != "book-b" {
		t.Fatalf("works = %+v (total %d), want only book-b", works, total)
	}
}

func TestCancelScanStopsEarly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for i := 0; i < 40; i++ {
		writeFile(t, filepath.Join(root, "book-"+string(rune('a'+i%26))+"-"+strconv.Itoa(i), "01.mp3"))
	}

	repo := newRepo(t)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "库", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	sc := scanner.New(repo, &countingProber{dur: time.Minute}, 2, nil)

	// 取消一个还没开始的源不该报错，只返回 false。
	if sc.Cancel(9999) {
		t.Error("Cancel on an idle source returned true")
	}

	done := make(chan error, 1)
	go func() {
		_, err := sc.ScanSource(ctx, src.ID)
		done <- err
	}()

	// 扫描一进入就登记取消函数，所以这里空转几圈就能命中；
	// 万一机器太快、扫描先跑完了，就跳过断言而不是假装失败。
	cancelled := false
	for i := 0; i < 100000; i++ {
		if sc.Cancel(src.ID) {
			cancelled = true
			break
		}
		select {
		case err := <-done:
			t.Skipf("scan finished before the cancel landed: %v", err)
		default:
		}
	}
	if !cancelled {
		t.Fatal("could not cancel a running scan")
	}

	select {
	case err := <-done:
		if !errors.Is(err, scanner.ErrCancelled) {
			t.Fatalf("err = %v, want ErrCancelled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("scan did not stop after cancel")
	}

	if st := sc.Status(src.ID); st.Phase != "cancelled" || st.Active {
		t.Fatalf("status = %+v, want phase cancelled and inactive", st)
	}
}
