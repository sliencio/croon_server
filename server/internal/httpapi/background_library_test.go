package httpapi

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"croon/server/internal/backup"
	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/scanner"
	"croon/server/internal/store"
)

func TestScheduledLibraryJobs(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	db, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := catalog.NewRepo(db)
	s := Server{db: db, dataDir: data, scanner: scanner.New(repo, scanner.NoopProber{}, 1, nil)}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "episode.mp3"), []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "Scheduled", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO maintenance_jobs(key,interval_minutes,keep_count) VALUES ('backup',1,1),('scan:'||?,1,7)", source.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.runMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	var successful int
	if err := db.QueryRow("SELECT count(*) FROM maintenance_jobs WHERE last_success<>'' AND last_error=''").Scan(&successful); err != nil || successful != 2 {
		t.Fatalf("successful jobs=%d, err=%v", successful, err)
	}
	works, _, err := repo.ListWorks(ctx, "", 10, 0)
	if err != nil || len(works) != 1 {
		t.Fatalf("scheduled scan works=%v err=%v", works, err)
	}
	if _, err = db.Exec("UPDATE maintenance_jobs SET last_attempt='' WHERE key='backup'"); err != nil {
		t.Fatal(err)
	}
	if err := s.runMaintenance(ctx); err != nil {
		t.Fatal(err)
	}
	names, err := backup.ScheduledFiles(data)
	if err != nil || len(names) != 1 {
		t.Fatalf("scheduled archives=%v err=%v", names, err)
	}
	file, err := backup.OpenScheduled(data, names[0])
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var archive bytes.Buffer
	if _, err = io.Copy(&archive, file); err != nil {
		t.Fatal(err)
	}
	if err = backup.Validate(bytes.NewReader(archive.Bytes())); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err = backup.Extract(&archive, dest); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dest, "backups")); !os.IsNotExist(err) {
		t.Fatalf("archive contains old scheduled backups: %v", err)
	}
	restored, err := store.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var title string
	if err := restored.QueryRow("SELECT title FROM works").Scan(&title); err != nil || title != "Scheduled" {
		t.Fatalf("restored work=%q err=%v", title, err)
	}
}

type testPodcastTransport func(*http.Request) (*http.Response, error)

func (f testPodcastTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestPodcastRefreshAndRetention(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	db, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, dataDir: data}
	if _, err := db.Exec("INSERT INTO members(id,handle,secret_hash,created_at) VALUES (1,'podcast-test','hash','')"); err != nil {
		t.Fatal(err)
	}
	original := podcastHTTP
	t.Cleanup(func() { podcastHTTP = original })
	podcastHTTP = &http.Client{Transport: testPodcastTransport(func(r *http.Request) (*http.Response, error) {
		response := &http.Response{Request: r, StatusCode: 200, Header: make(http.Header)}
		if r.URL.Path == "/feed.xml" {
			response.Body = io.NopCloser(strings.NewReader(`<rss><channel><title>Test podcast</title>
			<item><guid>ep1</guid><title>First</title><enclosure url="/first.mp3" type="audio/mpeg"/></item>
			<item><guid>ep2</guid><title>Second</title><enclosure url="/second.mp3" type="audio/mpeg"/></item></channel></rss>`))
		} else {
			response.Header.Set("Content-Type", "audio/mpeg")
			response.Body = io.NopCloser(strings.NewReader("audio"))
		}
		return response, nil
	})}
	feedURL := "https://podcast.example/feed.xml"
	title, episodes, err := readPodcast(ctx, feedURL)
	if err != nil || title != "Test podcast" || len(episodes) != 2 || episodes[0].Audio != "https://podcast.example/first.mp3" {
		t.Fatalf("feed=%q episodes=%v err=%v", title, episodes, err)
	}
	if _, err := s.saveFeed(ctx, 1, 0, feedURL, title, jobSettings{Interval: 1, Keep: 1}, episodes); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE podcast_feeds SET last_check=''; UPDATE podcast_episodes SET queued_at=12,offset_seconds=42 WHERE guid='ep1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.runPodcasts(ctx); err != nil {
		t.Fatal(err)
	}
	for _, episode := range episodes {
		var id int64
		if err := db.QueryRow("SELECT id FROM podcast_episodes WHERE guid=?", episode.GUID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := s.fetchEpisode(ctx, id, 1, episode.Audio); err != nil {
			t.Fatal(err)
		}
	}
	var count, queued, offset int
	if err := db.QueryRow("SELECT count(*) FROM podcast_episodes WHERE downloaded>0").Scan(&count); err != nil || count != 1 {
		t.Fatalf("downloads=%d err=%v", count, err)
	}
	if err := db.QueryRow("SELECT queued_at,offset_seconds FROM podcast_episodes WHERE guid='ep1'").Scan(&queued, &offset); err != nil || queued != 12 || offset != 42 {
		t.Fatalf("retained progress=%d queued=%d err=%v", offset, queued, err)
	}
	downloaded, err := os.ReadDir(filepath.Join(data, "podcast-audio"))
	if err != nil || len(downloaded) != 1 {
		t.Fatalf("downloaded files=%v err=%v", downloaded, err)
	}
}

func TestPodcastRejectsNonPublicAddresses(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "169.254.169.254", "10.1.0.1", "100.64.1.1", "::1", "::ffff:127.0.0.1", "fc00::1", "64:ff9b::a9fe:a9fe"} {
		if publicPodcastIP(netip.MustParseAddr(ip)) {
			t.Errorf("accepted non-public address %s", ip)
		}
	}
	if !publicPodcastIP(netip.MustParseAddr("1.1.1.1")) {
		t.Error("rejected public address")
	}
}

func TestPodcastStreamsRangesWithoutDownloading(t *testing.T) {
	original := podcastHTTP
	t.Cleanup(func() { podcastHTTP = original })
	var requested, method string
	podcastHTTP = &http.Client{Transport: testPodcastTransport(func(r *http.Request) (*http.Response, error) {
		requested, method = r.Header.Get("Range"), r.Method
		mimeType := "audio/mpeg"
		if r.URL.Path == "/invalid" {
			mimeType = "text/html"
		}
		return &http.Response{
			StatusCode: http.StatusPartialContent, ContentLength: 4,
			Header: http.Header{"Content-Type": {mimeType}, "Content-Range": {"bytes 1-4/5"}, "Accept-Ranges": {"bytes"}},
			Body:   io.NopCloser(strings.NewReader("udio")),
		}, nil
	})}
	s := Server{}
	for _, verb := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(verb, "/", nil)
		req.Header.Set("Range", "bytes=1-4")
		out := httptest.NewRecorder()
		s.streamPodcast(out, req, "https://podcast.example/audio")
		if requested != "bytes=1-4" || method != verb || out.Code != 206 || out.Header().Get("Content-Range") != "bytes 1-4/5" {
			t.Fatalf("range response = %d, %v, received %s %s", out.Code, out.Header(), method, requested)
		}
		if (verb == http.MethodGet && out.Body.String() != "udio") || (verb == http.MethodHead && out.Body.Len() != 0) {
			t.Fatalf("unexpected %s body %q", verb, out.Body.String())
		}
	}
	out := httptest.NewRecorder()
	s.streamPodcast(out, httptest.NewRequest("GET", "/", nil), "https://podcast.example/invalid")
	if out.Code != 502 {
		t.Fatalf("accepted non-audio content: status %d", out.Code)
	}
}

func TestScheduledIncrementalScrape(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := catalog.NewRepo(db)
	var workers sync.WaitGroup
	s := Server{db: db, catalog: repo, background: ctx, workers: &workers, plugins: plugin.NewClient(), logger: slog.Default(), scrapeBatches: make(map[string]*scrapeBatch), scanner: scanner.New(repo, scanner.NoopProber{}, 1, nil)}
	root := t.TempDir()
	write := func(file, content string) {
		if err := os.WriteFile(filepath.Join(root, file), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("01.mp3", "a")
	write("02.mp3", "b")
	source, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "测试作品", Kind: "local", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO maintenance_jobs(key,interval_minutes,keep_count,auto_scrape) VALUES ('scan:'||?,1,7,1)", source.ID); err != nil {
		t.Fatal(err)
	}
	run := func() {
		if err := s.runMaintenance(ctx); err != nil {
			t.Fatal(err)
		}
		workers.Wait()
	}
	manual := s.reserveScrape(scrapeBatchStatus{ContentType: source.ContentType})
	run()
	var stamp string
	if err := db.QueryRow("SELECT last_attempt FROM maintenance_jobs").Scan(&stamp); err != nil || stamp != "" {
		t.Fatalf("busy: %q %v", stamp, err)
	}
	manual.finishScan(nil)
	run()
	pending, err := repo.PendingScrapeTargets(ctx, source.ContentType, source.ID)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending: %v %v", pending, err)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"candidates":[{"title":"测试作品","author":"作者"}]}`)
	}))
	defer provider.Close()
	if _, err := repo.CreatePlugin(ctx, "books", provider.URL, "", nil); err != nil {
		t.Fatal(err)
	}
	check := func(n int) {
		if _, err := db.Exec("UPDATE maintenance_jobs SET last_attempt=''"); err != nil {
			t.Fatal(err)
		}
		run()
		st := s.scrapeBatches[source.ContentType].snapshot()
		if !st.Automatic || st.Running || st.Scanning || st.Error != "" || st.Matched != n || st.Total != n {
			t.Fatalf("batch: %+v", st)
		}
	}
	check(1)
	check(0)
	write("03.mp3", "c")
	write("04.mp3", "d")
	check(1)
	check(0)
}

func TestPendingMusicScrapes(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := catalog.NewRepo(db)
	root := t.TempDir()
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "曲目", Kind: "local", RootPath: root, ContentType: catalog.ContentMusic})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO maintenance_jobs(key,interval_minutes,keep_count,auto_scrape) VALUES ('scan:'||?,1,7,1)", src.ID); err != nil {
		t.Fatal(err)
	}
	scan := scanner.New(repo, scanner.NoopProber{}, 1, nil)
	update := func(file, content string, n int) []catalog.ScrapeTarget {
		if err := os.WriteFile(filepath.Join(root, file), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := scan.ScanSourceContext(ctx, src.ID); err != nil {
			t.Fatal(err)
		}
		pending, err := repo.PendingScrapeTargets(ctx, catalog.ContentMusic, src.ID)
		if err != nil || len(pending) != n {
			t.Fatalf("pending: %v %v", pending, err)
		}
		return pending
	}
	first := update("02.mp3", "a", 1)[0]
	if err := repo.SaveScrapeResult(ctx, first, ""); err != nil {
		t.Fatal(err)
	}
	next := update("01.mp3", "b", 1)[0]
	if next.TrackID == first.TrackID {
		t.Fatal("重排不应触发刮削")
	}
	replaced := update("01.mp3", "replacement", 1)[0]
	if replaced.TrackID != next.TrackID || replaced.PendingID == next.PendingID {
		t.Fatal("替换文件应更新队列")
	}
	if err := repo.SaveScrapeResult(ctx, next, ""); err != nil {
		t.Fatal(err)
	}
	update("03.mp3", "c", 2)
	if _, err := db.Exec("UPDATE maintenance_jobs SET auto_scrape=0"); err != nil {
		t.Fatal(err)
	}
	update("04.mp3", "d", 0)
}

func TestWebDAVIncrementalReplacement(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var modified atomic.Value
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(207)
		_, _ = io.WriteString(w, `<multistatus xmlns="DAV:"><response><href>/01.mp3</href><propstat><prop><getcontentlength>100</getcontentlength><getlastmodified>`+modified.Load().(string)+`</getlastmodified></prop></propstat></response></multistatus>`)
	}))
	defer remote.Close()
	repo := catalog.NewRepo(db)
	src, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "远程", Kind: "webdav", Config: `{"url":"` + remote.URL + `"}`})
	if err != nil {
		t.Fatal(err)
	}
	scan := scanner.New(repo, scanner.NoopProber{}, 1, nil).WithVaultKey([]byte("test"))
	check := func(stamp string, n int) {
		modified.Store(stamp)
		if _, err := scan.ScanSourceContext(ctx, src.ID); err != nil {
			t.Fatal(err)
		}
		pending, err := repo.PendingScrapeTargets(ctx, src.ContentType, src.ID)
		if err != nil || len(pending) != n {
			t.Fatalf("pending: %v %v", pending, err)
		}
	}
	check("", 0)
	if _, err = db.Exec("INSERT INTO maintenance_jobs(key,interval_minutes,keep_count,auto_scrape) VALUES ('scan:'||?,1,7,1)", src.ID); err != nil {
		t.Fatal(err)
	}
	check("Mon, 14 Dec 2026 00:00:00 GMT", 0)
	if result, err := scan.FullScanSource(ctx, src.ID); err != nil || result.Skipped != 0 || result.Tracks != 1 {
		t.Fatal(result, err)
	}
	check("Mon, 14 Dec 2026 00:00:00 GMT", 0)
	check("Mon, 14 Dec 2026 00:01:00 GMT", 1)
}

func TestCancelScrapeStopsWorkersAndProtectsNextBatch(t *testing.T) {
	s := Server{background: context.Background(), scrapeBatches: make(map[string]*scrapeBatch)}
	status := scrapeBatchStatus{ContentType: "audiobook"}
	b := s.reserveScrape(status)
	cancel := func(id string) int {
		r := httptest.NewRequest("DELETE", "/", nil)
		r.SetPathValue("batch", id)
		w := httptest.NewRecorder()
		s.cancelScrapeBatch(w, r)
		return w.Code
	}
	if cancel(b.status.ID) != 204 || b.ctx.Err() == nil || !b.snapshot().Cancelled {
		t.Fatal(b.snapshot())
	}
	if _, ok := b.claim(2); ok || s.reserveScrape(status) != nil {
		t.Fatal("cancelled batch must drain first")
	}
	b.finishScan(context.Canceled)
	next := s.reserveScrape(status)
	defer next.finishScan(nil)
	if cancel(b.status.ID) != 404 || next.ctx.Err() != nil {
		t.Fatal("stale cancellation")
	}
}
