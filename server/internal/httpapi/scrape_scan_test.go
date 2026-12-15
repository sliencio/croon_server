package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

// 手动「增量扫描」在源开启自动增量刮削后应立刻消费待刮削队列，而不是等下一次定时任务。
func TestManualScanConsumesPendingScrapes(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "新书", "01.mp3"), "audio")
	src := decode[struct{ ID int64 }](t, h.doJSON(t, "POST", "/library/sources", map[string]string{
		"title": "Books", "root_path": root,
	}, token))
	schedule := "/library/sources/" + itoa(src.ID) + "/schedule"
	if resp := h.doJSON(t, "PUT", schedule, map[string]any{"interval_minutes": 360, "auto_scrape": true}, token); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("schedule: %d", resp.StatusCode)
	}

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			http.Error(w, "invalid query", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{{Title: q.Title, Author: "作者"}}})
	}))
	defer provider.Close()
	if _, err := h.cat.CreatePlugin(t.Context(), "books", provider.URL, "", nil); err != nil {
		t.Fatal(err)
	}

	if resp := h.doJSON(t, "POST", "/library/sources/"+itoa(src.ID)+"/scan", nil, token); resp.StatusCode != http.StatusOK {
		t.Fatalf("scan: %d", resp.StatusCode)
	}

	type status struct {
		ContentType string `json:"content_type"`
		Automatic   bool   `json:"automatic"`
		Running     bool   `json:"running"`
		Total       int    `json:"total"`
		Matched     int    `json:"matched"`
		Error       string `json:"error"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		batches := decode[struct{ Batches []status }](t, h.doJSON(t, "GET", "/scrape/batch", nil, token)).Batches
		for _, job := range batches {
			if job.ContentType != catalog.ContentAudiobook || job.Running {
				continue
			}
			if !job.Automatic || job.Total != 1 || job.Matched != 1 || job.Error != "" {
				t.Fatalf("scan-triggered batch: %+v", job)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("manual scan did not trigger a scrape batch")
}
