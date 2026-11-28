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
			"platform": "iPhone", "device_name": "iPhone 16",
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
		details.Items[0].Position.DeviceName != "iPhone 16" {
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
