package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/httpapi"
	"croon/server/internal/logbuf"
	"croon/server/internal/plugin"
)

func TestScrapeBatchRetriesPersistedFailuresByTypeAndAlbum(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "One", "Singer - Good.mp3"), "good")
	writeAudio(t, filepath.Join(root, "One", "Singer - Retry.mp3"), "retry")
	writeAudio(t, filepath.Join(root, "Two", "Singer - Error.mp3"), "error")
	source := decode[struct{ ID int64 }](t, h.doJSON(t, "POST", "/library/sources", map[string]string{
		"title": "Music", "root_path": root, "content_type": "music",
	}, token))
	schedule := "/library/sources/" + itoa(source.ID) + "/schedule"
	if resp := h.doJSON(t, "PUT", schedule, map[string]any{"interval_minutes": 360, "auto_scrape": true}, token); resp.StatusCode != 204 {
		t.Fatalf("schedule: %d", resp.StatusCode)
	}
	settings := decode[map[string]any](t, h.doJSON(t, "GET", schedule, nil, token))
	if settings["interval_minutes"] != float64(360) || settings["auto_scrape"] != true {
		t.Fatal(settings)
	}

	// 固定上次运行时间，让测试中的首次扫描只由手动批次发起。
	if _, err := h.db.Exec("UPDATE maintenance_jobs SET last_attempt=?", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	var ready atomic.Bool
	unblock := make(chan struct{})
	releaseBooks := sync.OnceFunc(func() { close(unblock) })
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			http.Error(w, "invalid query", 400)
			return
		}
		if !ready.Load() && q.Title == "三体" {
			select {
			case <-unblock:
			case <-r.Context().Done():
				return
			}
		}
		if strings.Contains(q.Title, "Error") {
			http.Error(w, "provider unavailable", 500)
			return
		}
		results := []plugin.Candidate{}
		if ready.Load() || q.Title == "Good" {
			results = append(results, plugin.Candidate{Title: q.Title, Author: "Singer", Album: "Found"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": results})
	}))
	defer provider.Close()
	defer releaseBooks()

	ctx := t.Context()
	books, err := h.cat.CreatePlugin(ctx, "books", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	music, err := h.cat.CreatePlugin(ctx, "music", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	musicType := catalog.ContentMusic
	if _, err := h.cat.UpdatePlugin(ctx, music.ID, catalog.PluginPatch{ContentType: &musicType}); err != nil {
		t.Fatal(err)
	}

	logs := logbuf.New(200)
	newServer := func() *httptest.Server {
		var workers sync.WaitGroup
		background, cancel := context.WithCancel(ctx)
		server := httptest.NewServer(httpapi.New(httpapi.Options{
			DB: h.db, Tokens: h.tok, Scanner: h.scan, Background: background, Workers: &workers,
			Logs: logs, Logger: slog.New(logbuf.NewHandler(io.Discard, logs, nil)),
		}))
		t.Cleanup(func() { server.Close(); cancel(); workers.Wait() })
		return server
	}
	h.server = newServer()

	type status struct {
		ID          string
		Cancelled   bool
		ContentType string `json:"content_type"`
		Running     bool
		Total       int
		Done        int
		Matched     int
		Missed      int
		Failed      int
		Error       string
	}
	request := func(kind string, pluginID int64, retry bool, workID int64) map[string]any {
		return map[string]any{"content_type": kind, "plugin_id": pluginID, "failed_only": retry, "work_id": workID, "parallel": 2}
	}
	start := func(body map[string]any) {
		t.Helper()
		resp := h.doJSON(t, "POST", "/scrape/batch", body, token)
		if resp.StatusCode != http.StatusAccepted {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("start scrape: %d %s", resp.StatusCode, raw)
		}
	}
	wait := func(kind string) status {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			result := decode[struct{ Batches []status }](t, h.doJSON(t, "GET", "/scrape/batch", nil, token))
			for _, job := range result.Batches {
				if job.ContentType == kind && !job.Running {
					return job
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("batch %s did not complete", kind)
		return status{}
	}
	failures := func(kind string) []catalog.ScrapeFailure {
		t.Helper()
		resp := h.doJSON(t, "GET", "/scrape/failures?content_type="+kind, nil, token)
		return decode[struct{ Failures []catalog.ScrapeFailure }](t, resp).Failures
	}

	start(request("audiobook", books.ID, false, 0))
	musicRequest := request("music", music.ID, false, 0)
	musicRequest["scan_first"] = true
	start(musicRequest)
	if job := wait("music"); job.Done != 3 || job.Matched != 1 || job.Missed != 1 || job.Failed != 1 || job.Error != "" {
		t.Fatalf("music batch: %+v", job)
	}
	if pending, err := h.cat.PendingScrapeTargets(ctx, musicType, source.ID); err != nil || len(pending) != 0 {
		t.Fatalf("pending after manual batch: %v %v", pending, err)
	}
	if resp := h.doJSON(t, "POST", "/scrape/batch", request("audiobook", books.ID, false, 0), token); resp.StatusCode != http.StatusConflict {
		t.Fatalf("second audiobook batch: %d", resp.StatusCode)
	}
	download := h.doJSON(t, "GET", "/logs/download?category=plugin", nil, token)
	raw, err := io.ReadAll(download.Body)
	if err != nil {
		t.Fatal(err)
	}
	logText := string(raw)
	last := strings.LastIndex(logText, "批量刮削结束 · 失败列表")
	if last < 0 || !strings.Contains(logText[last:], `"file":"Singer - Retry.mp3"`) ||
		!strings.Contains(logText[last:], `"file":"Singer - Error.mp3"`) ||
		strings.Contains(logText[last:], "Singer - Good.mp3") {
		t.Fatalf("invalid final failure list: %s", logText)
	}

	// 取消正在等待插件的批次，不能把中断记入失败清单，随后可重启。
	batches := decode[struct{ Batches []status }](t, h.doJSON(t, "GET", "/scrape/batch", nil, token))
	for _, job := range batches.Batches {
		if job.ContentType != "audiobook" {
			continue
		}
		if r := h.doJSON(t, "DELETE", "/scrape/batch/"+job.ID, nil, token); r.StatusCode != 204 {
			t.Fatal(r.StatusCode)
		}
	}
	if job := wait("audiobook"); !job.Cancelled || job.Done != 0 || job.Error != "" || len(failures("audiobook")) != 0 {
		t.Fatalf("cancelled batch: %+v", job)
	}
	releaseBooks()
	start(request("audiobook", books.ID, false, 0))
	if job := wait("audiobook"); job.Done != 1 || job.Missed != 1 || job.Error != "" {
		t.Fatalf("audiobook batch: %+v", job)
	}

	// Recreating the HTTP server drops its job state but leaves pending failures in the database.
	h.server.Close()
	h.server = newServer()
	bookFailures, songFailures := failures("audiobook"), failures("music")
	if len(bookFailures) != 1 || bookFailures[0].TrackID != 0 || bookFailures[0].Title != "三体" ||
		len(songFailures) != 2 || songFailures[0].TrackID == 0 || songFailures[0].UpdatedAt == "" {
		t.Fatalf("saved failures: books=%+v songs=%+v", bookFailures, songFailures)
	}
	var retryAlbum int64
	for _, item := range songFailures {
		if item.File == "Singer - Retry.mp3" {
			retryAlbum = item.WorkID
		}
	}
	if retryAlbum == 0 {
		t.Fatal("retry song missing from persistent failures")
	}

	ready.Store(true)
	start(request("music", music.ID, true, retryAlbum))
	if job := wait("music"); job.Total != 1 || job.Matched != 1 {
		t.Fatalf("album failures-only retry: %+v", job)
	}
	if got := failures("music"); len(got) != 1 || got[0].File != "Singer - Error.mp3" {
		t.Fatalf("remaining song failures: %+v", got)
	}
	start(request("audiobook", books.ID, true, 0))
	if job := wait("audiobook"); job.Total != 1 || job.Matched != 1 {
		t.Fatalf("audiobook failures-only retry: %+v", job)
	}
	if got := failures("audiobook"); len(got) != 0 {
		t.Fatalf("successful book retry left failures: %+v", got)
	}
	start(request("audiobook", books.ID, true, 0))
	if job := wait("audiobook"); job.Total != 0 || job.Done != 0 {
		t.Fatalf("empty retry must not scrape successful books: %+v", job)
	}

	// Manually finding a candidate leaves the failure pending until the candidate is saved.
	ready.Store(false)
	bookID := bookFailures[0].WorkID
	endpoint := "/works/" + itoa(bookID) + "/scrape"
	if resp := h.doJSON(t, "POST", endpoint, nil, token); resp.StatusCode != http.StatusOK {
		t.Fatalf("manual lookup: %d", resp.StatusCode)
	}
	if got := failures("audiobook"); len(got) != 1 || got[0].WorkID != bookID {
		t.Fatalf("manual failure not persisted: %+v", got)
	}
	ready.Store(true)
	if resp := h.doJSON(t, "POST", endpoint, nil, token); resp.StatusCode != http.StatusOK {
		t.Fatalf("manual candidate lookup: %d", resp.StatusCode)
	}
	if got := failures("audiobook"); len(got) != 1 {
		t.Fatalf("candidate lookup cleared unapplied failure: %+v", got)
	}
	if resp := h.doJSON(t, "POST", endpoint+"/apply", map[string]string{"title": "三体"}, token); resp.StatusCode != http.StatusOK {
		t.Fatalf("manual candidate apply: %d", resp.StatusCode)
	}
	if got := failures("audiobook"); len(got) != 0 {
		t.Fatalf("manual apply left pending failures: %+v", got)
	}

}

func TestBookFailuresKeepNarrator(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, _ := firstWork(t, h, token)
	for _, tc := range []struct{ title, voice string }{{"三体-王明军", ""}, {"三体", "王明军"}} {
		if _, err := h.db.Exec("UPDATE works SET title=?,narrator=? WHERE id=?", tc.title, tc.voice, id); err != nil {
			t.Fatal(err)
		}
		if err := h.cat.SaveScrapeResult(t.Context(), catalog.ScrapeTarget{WorkID: id}, "未匹配"); err != nil {
			t.Fatal(err)
		}
		result := decode[struct{ Failures []catalog.ScrapeFailure }](t, h.doJSON(t, "GET", "/scrape/failures?content_type=audiobook", nil, token))
		if len(result.Failures) != 1 || result.Failures[0].Title != "三体" || result.Failures[0].Narrator != "王明军" {
			t.Fatal(result)
		}
	}
}
