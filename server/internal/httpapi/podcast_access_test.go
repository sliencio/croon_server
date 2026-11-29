package httpapi_test

import (
	"fmt"
	"testing"
)

func TestPodcastEpisodeOwnershipAndQueue(t *testing.T) {
	h := newHarness(t)
	owner := h.seed(t, "podcast-owner", "test password", false)
	ownerToken := h.tokenFor(t, owner)
	otherToken := h.tokenFor(t, h.seed(t, "another-listener", "test password", false))
	if _, err := h.db.Exec("INSERT INTO podcast_feeds(id,owner_id,url,title) VALUES (1,?,'https://feed.example/rss','Private subscription')", owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec("INSERT INTO podcast_episodes(id,feed_id,guid,title,audio_url) VALUES (1,1,'episode-1','Private episode','https://feed.example/ep.mp3')"); err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct{ method, path string }{
		{"PATCH", "/podcast-episodes/1"}, {"GET", "/podcast-episodes/1/audio"},
		{"POST", "/podcast-episodes/1/download"}, {"DELETE", "/podcasts/1"},
	} {
		resp := h.doJSON(t, route.method, route.path, map[string]any{"queued": true}, otherToken)
		if resp.StatusCode != 404 {
			t.Fatalf("%s %s = %d", route.method, route.path, resp.StatusCode)
		}
	}
	resp := h.doJSON(t, "PATCH", "/podcast-episodes/1", map[string]any{"queued": true, "offset_seconds": 23}, ownerToken)
	if resp.StatusCode != 204 {
		t.Fatalf("queue update = %d", resp.StatusCode)
	}
	type episode struct {
		ID     int64 `json:"id"`
		Offset int   `json:"offset_seconds"`
	}
	for _, member := range []struct {
		token string
		count int
	}{{ownerToken, 1}, {otherToken, 0}} {
		resp = h.doJSON(t, "GET", "/podcast-queue", nil, member.token)
		queue := decode[map[string][]episode](t, resp)["episodes"]
		if len(queue) != member.count {
			t.Fatalf("queue = %v, want %d episodes", queue, member.count)
		}
		if member.count == 1 && queue[0] != (episode{1, 23}) {
			t.Fatalf("episode progress = %v", queue[0])
		}
	}
	for _, path := range []string{"/podcasts/episodes", "/podcasts/episodes?view=continue"} {
		for _, member := range []struct {
			token string
			want  int
		}{{ownerToken, 1}, {otherToken, 0}} {
			resp := h.doJSON(t, "GET", path, nil, member.token)
			body := decode[map[string][]episode](t, resp)
			if got := len(body["episodes"]); got != member.want {
				t.Fatalf("%s: got %d episodes, want %d", path, got, member.want)
			}
		}
	}
	h.doJSON(t, "PATCH", "/podcast-episodes/1", map[string]any{"offset_seconds": 45, "finished": true}, ownerToken)
	resp = h.doJSON(t, "GET", "/podcasts/episodes?view=continue", nil, ownerToken)
	if len(decode[map[string][]episode](t, resp)["episodes"]) != 0 {
		t.Fatal("finished episode still appears in continue listening")
	}

}

func TestScheduleRoutesRequireAdministrator(t *testing.T) {
	h := newHarness(t)
	admin := h.tokenFor(t, h.seedAdmin(t, "schedule-admin", "test password"))
	member := h.tokenFor(t, h.seed(t, "schedule-member", "test password", false))
	source := decode[struct {
		ID int64 `json:"id"`
	}](t, h.doJSON(t, "POST", "/library/sources",
		map[string]any{"title": "Schedule", "kind": "local", "root_path": t.TempDir()}, admin))
	for _, endpoint := range []string{"/admin/backup/schedule", fmt.Sprintf("/library/sources/%d/schedule", source.ID)} {
		settings := map[string]int{"interval_minutes": 15, "keep_count": 3}
		for _, method := range []string{"GET", "PUT"} {
			resp := h.doJSON(t, method, endpoint, settings, member)
			if resp.StatusCode != 403 {
				t.Fatalf("non-admin %s %s = %d", method, endpoint, resp.StatusCode)
			}
		}
		resp := h.doJSON(t, "PUT", endpoint, settings, admin)
		if resp.StatusCode != 204 {
			t.Fatalf("admin %s = %d", endpoint, resp.StatusCode)
		}
		job := decode[struct {
			Interval int `json:"interval_minutes"`
		}](t, h.doJSON(t, "GET", endpoint, nil, admin))
		if job.Interval != 15 {
			t.Fatalf("%s job = %+v", endpoint, job)
		}
	}
}
