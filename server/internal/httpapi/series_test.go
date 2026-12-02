package httpapi_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAutoGroupSeries(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)

	root := t.TempDir()
	for _, name := range []string{
		"盗墓笔记1之七星鲁王宫",
		"盗墓笔记2之秦岭神树",
		"大奉打更人 - 头陀渊",
	} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "01.mp3"), []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	create := h.doJSON(t, http.MethodPost, "/library/sources", map[string]string{
		"title": "库", "root_path": root, "layout": "book",
	}, token)
	if create.StatusCode != http.StatusCreated {
		t.Fatalf("create source status = %d", create.StatusCode)
	}
	src := decode[struct {
		ID int64 `json:"id"`
	}](t, create)

	if scan := h.doJSON(t, http.MethodPost,
		"/library/sources/"+itoa(src.ID)+"/scan", nil, token); scan.StatusCode != http.StatusOK {
		t.Fatalf("scan status = %d", scan.StatusCode)
	}

	group := h.doJSON(t, http.MethodPost, "/collections/auto-group", nil, token)
	if group.StatusCode != http.StatusOK {
		t.Fatalf("auto-group status = %d", group.StatusCode)
	}
	res := decode[struct {
		Collections int `json:"collections"`
		Works       int `json:"works"`
	}](t, group)
	if res.Collections != 0 || res.Works != 0 {
		t.Fatalf("manual grouping after scan = %+v, want 0/0", res)
	}

	list := h.doJSON(t, http.MethodGet, "/collections", nil, token)
	cols := decode[struct {
		Collections []struct {
			ID        int64  `json:"id"`
			Title     string `json:"title"`
			WorkCount int    `json:"work_count"`
		} `json:"collections"`
	}](t, list)

	if len(cols.Collections) != 1 {
		t.Fatalf("collections = %d, want 1", len(cols.Collections))
	}
	if cols.Collections[0].Title != "盗墓笔记" {
		t.Fatalf("collection title = %q, want 盗墓笔记", cols.Collections[0].Title)
	}
	if cols.Collections[0].WorkCount != 2 {
		t.Fatalf("work_count = %d, want 2", cols.Collections[0].WorkCount)
	}

	worksPath := "/collections/" + itoa(cols.Collections[0].ID) + "/works"
	type seriesPage struct {
		Works []struct {
			ID       int64 `json:"id"`
			Progress *struct {
				Ordinal  int   `json:"chapter_ordinal"`
				OffsetMS int64 `json:"offset_ms"`
			} `json:"shelf_progress"`
		} `json:"works"`
		Total int `json:"total"`
	}
	detail := decode[seriesPage](t, h.doJSON(t, http.MethodGet, worksPath, nil, token))

	if detail.Total != 2 || len(detail.Works) != 2 {
		t.Fatalf("collection works = %d, want 2", detail.Total)
	}
	workID := detail.Works[0].ID
	tracks := decode[struct {
		Tracks []struct {
			ID int64 `json:"id"`
		} `json:"tracks"`
	}](t, h.doJSON(t, http.MethodGet, "/works/"+itoa(workID)+"/tracks", nil, token))
	if len(tracks.Tracks) != 1 {
		t.Fatalf("work %d tracks = %d, want 1", workID, len(tracks.Tracks))
	}
	now := time.Now().UTC()
	activity := h.doJSON(t, http.MethodPut, "/history/activity/0123456789abcdef0123456789abcdef", map[string]any{
		"work_id": workID, "track_id": tracks.Tracks[0].ID,
		"started_at": now.Add(-time.Second), "touched_at": now,
		"offset_ms": 1200, "listened_ms": 1000,
	}, token)
	if activity.StatusCode != http.StatusNoContent {
		t.Fatalf("write activity status = %d", activity.StatusCode)
	}
	for _, path := range []string{worksPath, "/works?content_type=audiobook&sort=recent&limit=2"} {
		page := decode[seriesPage](t, h.doJSON(t, http.MethodGet, path, nil, token))
		if len(page.Works) != 2 || page.Works[0].ID != workID || page.Works[1].Progress != nil {
			t.Fatalf("%s: unexpected works %+v", path, page.Works)
		}
		if progress := page.Works[0].Progress; progress == nil || progress.Ordinal != 1 || progress.OffsetMS != 1200 {
			t.Fatalf("%s: unexpected shelf progress %+v", path, progress)
		}
	}

	dir := filepath.Join(root, "盗墓笔记3之云顶天宫")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if scan := h.doJSON(t, http.MethodPost,
		"/library/sources/"+itoa(src.ID)+"/scan", nil, token); scan.StatusCode != http.StatusOK {
		t.Fatalf("rescan status = %d", scan.StatusCode)
	}
	after := decode[struct {
		Total int `json:"total"`
	}](t, h.doJSON(t, http.MethodGet,
		"/collections/"+itoa(cols.Collections[0].ID)+"/works", nil, token))
	if after.Total != 3 {
		t.Fatalf("rescan collection works = %d, want 3", after.Total)
	}
}

func TestAutoGroupSkipsSingleWorks(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	token := h.tokenFor(t, admin)
	seedLibrary(t, h, token) // 只有一部《三体》

	resp := h.doJSON(t, http.MethodPost, "/collections/auto-group", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	res := decode[struct {
		Collections int `json:"collections"`
		Works       int `json:"works"`
	}](t, resp)

	// 只有一部作品时不该凭空造系列。
	if res.Collections != 0 || res.Works != 0 {
		t.Fatalf("auto-group = %+v, want 0/0（单部作品不成系列）", res)
	}
}
