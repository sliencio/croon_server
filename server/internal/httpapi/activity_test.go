package httpapi_test

import (
	"net/http"
	"testing"
	"time"
)

func TestListeningHistoryGroupsBooksAndPagesTheirChapters(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	seedLibrary(t, h, token)

	now := time.Now().UTC()
	for _, entry := range []struct {
		id          string
		work, track int64
		at          time.Time
	}{
		{"10000000000000000000000000000001", 1, 1, now.AddDate(0, 0, -9)},
		{"10000000000000000000000000000002", 1, 2, now.Add(-2 * time.Minute)},
		{"10000000000000000000000000000003", 2, 3, now.Add(-time.Minute)},
	} {
		resp := h.doJSON(t, http.MethodPut, "/history/activity/"+entry.id, map[string]any{
			"work_id": entry.work, "track_id": entry.track,
			"started_at": entry.at, "touched_at": entry.at.Add(time.Second),
			"offset_ms": 1000, "listened_ms": 1000,
			"platform": "iPhone", "device_name": "iPhone 16", "client_type": "croon",
		}, token)
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("write activity for work %d track %d status = %d", entry.work, entry.track, resp.StatusCode)
		}
	}

	type page struct {
		Grouped bool `json:"grouped"`
		Total   int
		Items   []struct {
			Work           struct{ ID int64 }
			ChapterOrdinal int `json:"chapter_ordinal"`
			Position       struct {
				DeviceName string `json:"device_name"`
				ClientType string `json:"client_type"`
				Platform   string `json:"platform"`
			}
		}
	}
	groups := decode[page](t, h.doJSON(t, http.MethodGet, "/history/activity?group_by=work", nil, token))
	if !groups.Grouped || groups.Total != 2 || len(groups.Items) != 2 ||
		groups.Items[0].Work.ID != 2 || groups.Items[1].Work.ID != 1 ||
		groups.Items[1].ChapterOrdinal != 2 {
		t.Fatalf("unexpected latest book entries: %+v", groups)
	}
	details := decode[page](t, h.doJSON(t, http.MethodGet, "/history/activity?work_id=1&limit=1&offset=1", nil, token))
	if details.Grouped || details.Total != 2 || len(details.Items) != 1 ||
		details.Items[0].Work.ID != 1 || details.Items[0].ChapterOrdinal != 1 ||
		details.Items[0].Position.DeviceName != "iPhone 16" ||
		details.Items[0].Position.ClientType != "croon" || details.Items[0].Position.Platform != "iPhone" {
		t.Fatalf("unexpected chapter history: %+v", details)
	}

	type stats struct {
		PeriodDays int `json:"period_days"`
		Days       []struct {
			Date string
		}
	}
	weekly := decode[stats](t, h.doJSON(t, http.MethodGet, "/history/statistics", nil, token))
	monthly := decode[stats](t, h.doJSON(t, http.MethodGet, "/history/statistics?days=30", nil, token))
	if weekly.PeriodDays != 7 || monthly.PeriodDays != 30 ||
		len(monthly.Days) != len(weekly.Days)+1 ||
		monthly.Days[0].Date != now.AddDate(0, 0, -9).Format("2006-01-02") {
		t.Fatalf("unexpected trend windows: weekly=%+v monthly=%+v", weekly, monthly)
	}
}

func TestListeningHistoryPreservesLegacyVSCodeSourceBesideActivity(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	now := time.Now().UTC()
	activity := h.doJSON(t, http.MethodPut, "/history/activity/20000000000000000000000000000001", map[string]any{
		"work_id": 1, "track_id": 1, "started_at": now.Add(-time.Minute), "touched_at": now.Add(-time.Second),
		"listened_ms": 1000, "platform": "Mac", "client_type": "croon",
	}, token)
	if activity.StatusCode != http.StatusNoContent {
		t.Fatalf("write activity: %d", activity.StatusCode)
	}
	position := h.doJSON(t, http.MethodPut, "/works/1/position", map[string]any{
		"track_id": 1, "platform": "Mac", "device_name": "VS Code",
	}, token)
	if position.StatusCode != http.StatusOK {
		t.Fatalf("write old plugin position: %d", position.StatusCode)
	}
	history := decode[struct {
		Items []struct {
			Position struct {
				Platform   string `json:"platform"`
				ClientType string `json:"client_type"`
				DeviceName string `json:"device_name"`
			} `json:"position"`
		} `json:"items"`
	}](t, h.doJSON(t, http.MethodGet, "/history/activity?work_id=1", nil, token))
	if len(history.Items) != 2 || history.Items[0].Position.ClientType != "vscode" ||
		history.Items[0].Position.Platform != "Mac" || history.Items[0].Position.DeviceName != "" ||
		history.Items[1].Position.ClientType != "croon" {
		t.Fatalf("history sources: %+v", history.Items)
	}
}

func TestBookResetPreservesStatsAndRejectsOldPosition(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	other := h.tokenFor(t, h.seedAdmin(t, "other", "pw"))
	seedLibrary(t, h, token)
	put := func(session string, rev, status int) {
		t.Helper()
		r := h.doJSON(t, "PUT", "/works/1/position", map[string]any{"track_id": 2, "offset_ms": 2500, "revision": rev}, session)
		if r.StatusCode != status {
			t.Fatal(r.StatusCode)
		}
	}
	put(token, 0, 200)
	put(other, 0, 200)
	at := time.Now().UTC().Add(-time.Minute)
	r := h.doJSON(t, "PUT", "/history/activity/10000000000000000000000000000001", map[string]any{"work_id": 1, "track_id": 2, "started_at": at, "touched_at": at.Add(time.Second), "listened_ms": 1000, "offset_ms": 2500}, token)
	if r.StatusCode != 204 {
		t.Fatal(r.StatusCode)
	}
	shelf := func() map[string]any {
		page := decode[struct {
			Works []struct {
				Progress map[string]any `json:"shelf_progress"`
			}
		}](t, h.doJSON(t, "GET", "/works?content_type=audiobook&sort=recent", nil, token))
		return page.Works[0].Progress
	}
	h.doJSON(t, "PUT", "/works/1/read-marks/1", nil, token)
	if p := shelf(); p["read_count"] != float64(1) || p["chapter_ordinal"] != float64(2) {
		t.Fatal(p)
	}
	h.doJSON(t, "PUT", "/works/1/read-marks", nil, token)
	if p := shelf(); p["read_count"] != float64(2) || p["read_complete"] != true {
		t.Fatal(p)
	}
	h.doJSON(t, "DELETE", "/works/1/read-marks", nil, token)
	if p := shelf(); p != nil {
		t.Fatal(p)
	}
	put(token, 1, 409)
	total := func(path, session string) int {
		return decode[struct{ Total int }](t, h.doJSON(t, "GET", path, nil, session)).Total
	}
	if total("/recent", token) != 0 || total("/history/activity?group_by=work", token) != 0 || total("/recent", other) != 1 {
		t.Fatal("重置范围错误")
	}
	stats := decode[map[string]any](t, h.doJSON(t, "GET", "/history/statistics", nil, token))
	if stats["listened_ms"] != float64(1000) {
		t.Fatal(stats)
	}
	p := decode[map[string]any](t, h.doJSON(t, "GET", "/works/1/position", nil, token))
	if p["track_id"] != nil || p["offset_ms"] != float64(0) {
		t.Fatal(p)
	}
	put(token, int(p["revision"].(float64)), 200)
	if total("/recent", token) != 1 || total("/history/activity?group_by=work", token) != 1 {
		t.Fatal("重新收听后未恢复")
	}
}
