package httpapi_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 收回媒体源权限后，收藏和历史里不该再看到对应作品。
func TestPermissionsFilterPersonalLists(t *testing.T) {
	h := newHarness(t)
	admin := h.seedAdmin(t, "admin", "pw")
	adminToken := h.tokenFor(t, admin)

	makeSource := func(title, workTitle string) int64 {
		root := t.TempDir()
		dir := filepath.Join(root, workTitle)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "01.mp3"), []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}

		resp := h.doJSON(t, http.MethodPost, "/library/sources", map[string]any{
			"title": title, "root_path": root, "layout": "book",
		}, adminToken)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create source status = %d", resp.StatusCode)
		}
		src := decode[struct {
			ID int64 `json:"id"`
		}](t, resp)

		scan := h.doJSON(t, http.MethodPost,
			"/library/sources/"+itoa(src.ID)+"/scan", nil, adminToken)
		if scan.StatusCode != http.StatusOK {
			t.Fatalf("scan status = %d", scan.StatusCode)
		}
		return src.ID
	}

	srcA := makeSource("源A", "书A")
	srcB := makeSource("源B", "书B")

	list := h.doJSON(t, http.MethodGet, "/works", nil, adminToken)
	works := decode[struct {
		Works []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"works"`
	}](t, list)

	byTitle := map[string]int64{}
	for _, w := range works.Works {
		byTitle[w.Title] = w.ID
	}
	workA, workB := byTitle["书A"], byTitle["书B"]
	if workA == 0 || workB == 0 {
		t.Fatalf("works not found: %+v", byTitle)
	}

	create := h.doJSON(t, http.MethodPost, "/members", map[string]any{
		"handle": "limited", "secret": "secret123",
		"allowed_sources": []int64{srcA, srcB},
	}, adminToken)
	if create.StatusCode != http.StatusCreated {
		t.Fatalf("create member status = %d", create.StatusCode)
	}
	member := decode[struct {
		ID int64 `json:"id"`
	}](t, create)

	login := h.doJSON(t, http.MethodPost, "/session", map[string]string{
		"handle": "limited", "secret": "secret123",
	}, "")
	userToken := decode[struct {
		Token string `json:"token"`
	}](t, login).Token

	for _, id := range []int64{workA, workB} {
		h.doJSON(t, http.MethodPut, "/favorites/"+itoa(id), nil, userToken)
		h.doJSON(t, http.MethodPut, "/works/"+itoa(id)+"/position", map[string]any{
			"offset_ms": 1000, "revision": 0,
		}, userToken)
	}

	activityPath := "/history/activity/0123456789abcdef0123456789abcdef"
	trackList := decode[struct {
		Tracks []struct{ ID int64 } `json:"tracks"`
	}](t, h.doJSON(t, http.MethodGet, "/works/"+itoa(workB)+"/tracks", nil, userToken))
	started := time.Now().UTC().Add(-time.Minute)
	activity := map[string]any{
		"work_id": workB, "track_id": trackList.Tracks[0].ID, "offset_ms": 3000,
		"listened_ms": 1000, "started_at": started, "touched_at": started.Add(time.Second),
		"platform": "iPhone", "device_name": "iPhone 16",
	}
	if resp := h.doJSON(t, http.MethodPut, activityPath, activity, userToken); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("record allowed activity = %d, want 204", resp.StatusCode)
	}
	if got := decode[struct {
		ListenedMS int64 `json:"listened_ms"`
	}](t, h.doJSON(t, http.MethodGet, "/history/statistics", nil, userToken)); got.ListenedMS != 1000 {
		t.Fatalf("listening time before revoke = %d, want 1000", got.ListenedMS)
	}

	before := h.doJSON(t, http.MethodGet, "/favorites", nil, userToken)
	if got := decode[struct {
		Total int `json:"total"`
	}](t, before).Total; got != 2 {
		t.Fatalf("favorites before revoke = %d, want 2", got)
	}

	// 收回源 B 的访问权限
	patch := h.doJSON(t, http.MethodPatch, "/members/"+itoa(member.ID), map[string]any{
		"allowed_sources": []int64{srcA},
	}, adminToken)
	if patch.StatusCode != http.StatusOK {
		t.Fatalf("patch member status = %d", patch.StatusCode)
	}

	after := h.doJSON(t, http.MethodGet, "/favorites", nil, userToken)
	fav := decode[struct {
		Works []struct {
			Title string `json:"title"`
		} `json:"works"`
		Total int `json:"total"`
	}](t, after)
	if fav.Total != 1 || fav.Works[0].Title != "书A" {
		t.Fatalf("favorites after revoke = %+v, want 只有书A", fav)
	}

	recent := h.doJSON(t, http.MethodGet, "/recent", nil, userToken)
	rec := decode[struct {
		Items []struct {
			Work struct {
				Title string `json:"title"`
			} `json:"work"`
		} `json:"items"`
		Total int `json:"total"`
	}](t, recent)
	if rec.Total != 1 || rec.Items[0].Work.Title != "书A" {
		t.Fatalf("recent after revoke = %+v, want 只有书A", rec)
	}

	history := decode[struct {
		Total int `json:"total"`
		Items []struct {
			Work struct{ ID int64 } `json:"work"`
		} `json:"items"`
	}](t, h.doJSON(t, http.MethodGet, "/history/activity", nil, userToken))
	if history.Total != 1 || history.Items[0].Work.ID != workA {
		t.Fatalf("activity after revoke = %+v, want legacy progress for work A", history)
	}
	if got := decode[struct {
		ListenedMS int64 `json:"listened_ms"`
	}](t, h.doJSON(t, http.MethodGet, "/history/statistics", nil, userToken)); got.ListenedMS != 0 {
		t.Fatalf("listening time after revoke = %d, want 0", got.ListenedMS)
	}
	if resp := h.doJSON(t, http.MethodPut, activityPath, activity, userToken); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("record forbidden activity = %d, want 403", resp.StatusCode)
	}

	// 写操作也要挡住
	if resp := h.doJSON(t, http.MethodPut, "/favorites/"+itoa(workB), nil, userToken); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("favorite inaccessible work = %d, want 404", resp.StatusCode)
	}
	if resp := h.doJSON(t, http.MethodPut, "/works/"+itoa(workB)+"/position",
		map[string]any{"offset_ms": 10, "revision": 0}, userToken); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("position on inaccessible work = %d, want 404", resp.StatusCode)
	}
}
