package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

func TestMusicScrapeGroupsTracksWithoutMovingFiles(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "Folder A", "Singer - First.mp3"), "first")
	writeAudio(t, filepath.Join(root, "Folder A", "Singer - Other.mp3"), "other")
	writeAudio(t, filepath.Join(root, "Folder B", "Singer - Second.mp3"), "second")
	resp := h.doJSON(t, "POST", "/library/sources", map[string]string{
		"title": "Music", "root_path": root, "content_type": "music",
	}, token)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create source: %d", resp.StatusCode)
	}
	src := decode[struct{ ID int64 }](t, resp)
	resp = h.doJSON(t, "POST", "/library/sources/"+itoa(src.ID)+"/scan", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("scan: %d", resp.StatusCode)
	}

	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"candidates":[]}`))
	}))
	defer empty.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.ContentType != "music" || q.Author != "Singer" {
			http.Error(w, "invalid song query", 400)
			return
		}
		album := "Shared Album"
		if q.Title == "Other" {
			album = "Different Album"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{
			{Title: q.Title, Author: "Singer", Album: album, Lyrics: "[00:01.00]First line"},
		}})
	}))
	defer provider.Close()

	music := catalog.ContentMusic
	ctx := context.Background()
	var first int64
	for _, entry := range []struct{ name, endpoint string }{{"empty", empty.URL}, {"music", provider.URL}} {
		p, err := h.cat.CreatePlugin(ctx, entry.name, entry.endpoint, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if first == 0 {
			first = p.ID
		}
		if _, err := h.cat.UpdatePlugin(ctx, p.ID, catalog.PluginPatch{ContentType: &music}); err != nil {
			t.Fatal(err)
		}
	}

	type song struct {
		ID         int64
		WorkID     int64  `json:"work_id"`
		AlbumTitle string `json:"album_title"`
		AlbumKey   string `json:"album_key"`
	}
	list := func(path string) []song {
		return decode[struct{ Songs []song }](t, h.doJSON(t, "GET", path, nil, token)).Songs
	}
	before := list("/music/songs")
	if len(before) != 3 {
		t.Fatalf("expected 3 songs, got %v", before)
	}
	workForSong := make(map[int64]int64)
	for _, s := range before {
		workForSong[s.ID] = s.WorkID
		resp := h.doJSON(t, "POST", "/tracks/"+itoa(s.ID)+"/scrape", map[string]any{"plugin_id": first, "fallback": true}, token)
		result := decode[struct {
			Matched bool
			Plugin  string
		}](t, resp)
		if resp.StatusCode != http.StatusOK || !result.Matched || result.Plugin != "music" {
			t.Fatalf("track %d: %d, %+v", s.ID, resp.StatusCode, result)
		}
	}
	groups := map[string][]song{}
	for _, s := range list("/music/songs") {
		if s.WorkID != workForSong[s.ID] || s.AlbumKey == "" {
			t.Fatalf("track identity or grouping: %+v", s)
		}
		groups[s.AlbumTitle] = append(groups[s.AlbumTitle], s)
	}
	shared, different := groups["Shared Album"], groups["Different Album"]
	if len(shared) != 2 || len(different) != 1 || shared[0].AlbumKey != shared[1].AlbumKey ||
		shared[0].WorkID == shared[1].WorkID || shared[0].AlbumKey == different[0].AlbumKey {
		t.Fatalf("invalid groups: %+v", groups)
	}
	metadata := decode[catalog.MusicMetadata](t, h.doJSON(t, "GET", "/tracks/"+itoa(shared[0].ID)+"/music-metadata", nil, token))
	if metadata.Lyrics == "" || metadata.Artist != "Singer" {
		t.Fatalf("metadata: %+v", metadata)
	}
}
