package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

func TestMusicScrapeOnlyUsesCompatibilityAfterOriginalMiss(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	revision := func(want uint64) {
		t.Helper()
		response := h.doJSON(t, "GET", "/music/revision", nil, token)
		got := decode[struct {
			Revision uint64
			Running  bool
		}](t, response)
		if response.StatusCode != http.StatusOK || got.Revision != want || got.Running {
			t.Fatalf("music revision: status %d, got %+v, want revision %d", response.StatusCode, got, want)
		}
	}
	revision(0)
	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "Singer - Normal.mp3"), "normal")
	writeAudio(t, filepath.Join(root, "Title - Singer.mp3"), "reversed")
	resp := h.doJSON(t, "POST", "/library/sources", map[string]string{
		"title": "Music", "root_path": root, "content_type": "music",
	}, token)
	src := decode[struct{ ID int64 }](t, resp)
	resp = h.doJSON(t, "POST", "/library/sources/"+itoa(src.ID)+"/scan", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("scan: %d", resp.StatusCode)
	}

	queries := make(chan plugin.Query, 20)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		queries <- q
		var candidates []plugin.Candidate
		if q.Author == "Singer" && (q.Title == "Normal" && !q.Compatibility || q.Title == "Title" && q.Compatibility) {
			candidates = append(candidates, plugin.Candidate{Title: q.Title, Author: q.Author})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": candidates})
	}))
	defer provider.Close()
	ctx := context.Background()
	p, err := h.cat.CreatePlugin(ctx, "music", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	music := catalog.ContentMusic
	if _, err := h.cat.UpdatePlugin(ctx, p.ID, catalog.PluginPatch{ContentType: &music}); err != nil {
		t.Fatal(err)
	}
	songs := decode[struct {
		Songs []struct {
			ID    int64
			Title string
		}
	}](t, h.doJSON(t, "GET", "/music/songs", nil, token)).Songs
	if len(songs) != 2 {
		t.Fatalf("songs = %v", songs)
	}
	for _, song := range songs {
		response := h.doJSON(t, "POST", "/tracks/"+itoa(song.ID)+"/scrape", map[string]any{}, token)
		result := decode[struct{ Matched bool }](t, response)
		if response.StatusCode != http.StatusOK || !result.Matched {
			t.Fatalf("scrape %q: %d, %+v", song.Title, response.StatusCode, result)
		}
		var calls []plugin.Query
		for len(queries) > 0 {
			calls = append(calls, <-queries)
		}
		if strings.Contains(song.Title, "Normal") {
			if len(calls) != 1 || calls[0].Compatibility {
				t.Fatalf("original match should end lookup: %#v", calls)
			}
		} else if len(calls) < 2 || calls[0].Compatibility || !calls[len(calls)-1].Compatibility {
			t.Fatalf("fallback should follow the original lookup: %#v", calls)
		}
	}
	revision(2)
}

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

func TestMusicScrapeCompletesFieldsWithMatchingSources(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "Local", "07 - Singer - Track_HQ.mp3"), "audio")
	writeAudio(t, filepath.Join(root, "Local", "02.mp3"), "audio")
	resp := h.doJSON(t, "POST", "/library/sources", map[string]string{
		"title": "Music", "root_path": root, "content_type": "music",
	}, token)
	src := decode[struct{ ID int64 }](t, resp)
	resp = h.doJSON(t, "POST", "/library/sources/"+itoa(src.ID)+"/scan", nil, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("scan: %d", resp.StatusCode)
	}
	list := decode[struct {
		Songs []struct {
			ID    int64
			Title string
		}
	}](t, h.doJSON(t, "GET", "/music/songs", nil, token))
	if len(list.Songs) != 2 {
		t.Fatalf("song count: %d", len(list.Songs))
	}
	var id, bareNumber int64
	for _, song := range list.Songs {
		if song.Title == "02" {
			bareNumber = song.ID
		} else {
			id = song.ID
		}
	}
	if err := h.cat.SetProbeResult(ctx, id, 205000, catalog.ProbeDone); err != nil {
		t.Fatal(err)
	}

	cover := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cover" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
	}))
	defer cover.Close()
	const timed = "[00:12.50]Synced"
	addProvider := func(name string, candidates ...plugin.Candidate) int64 {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var query plugin.Query
			if err := json.NewDecoder(r.Body).Decode(&query); err != nil ||
				query.Title != "Track" || query.Author != "Singer" || query.DurationMS != 205000 ||
				(name != "primary" && query.Album != "Album") {
				http.Error(w, "unexpected song query", 400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"candidates": candidates})
		}))
		t.Cleanup(upstream.Close)
		p, err := h.cat.CreatePlugin(ctx, name, upstream.URL, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		music := catalog.ContentMusic
		if _, err := h.cat.UpdatePlugin(ctx, p.ID, catalog.PluginPatch{ContentType: &music}); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}

	primary := addProvider("primary", plugin.Candidate{
		Title: "Track", Author: "Singer", Album: "Album", AlbumID: "primary-album", Lyrics: "Plain",
		CoverURL: cover.URL + "/invalid", DurationMS: 205000,
	})
	numberResult := decode[struct {
		Matched  bool
		Failures []string
	}](t, h.doJSON(t, "POST", "/tracks/"+itoa(bareNumber)+"/scrape", map[string]any{"plugin_id": primary}, token))
	if numberResult.Matched || len(numberResult.Failures) != 0 {
		t.Fatalf("track without identifying hints should not be sent to providers: %+v", numberResult)
	}
	addProvider("wrong version",
		plugin.Candidate{Title: "Track", Author: "Other", Album: "Album", Lyrics: "[00:01]Cover version"},
		plugin.Candidate{Title: "Track", Author: "Singer", Album: "Other Album", Lyrics: "[00:01]Different album"},
		plugin.Candidate{Title: "Track", Author: "Singer", Album: "Album", Lyrics: "[00:01]Short edit", DurationMS: 185000},
	)
	addProvider("https cover", plugin.Candidate{
		Title: "Track", Author: "Singer", Album: "Album", AlbumID: "other-album", CoverURL: cover.URL + "/cover",
	})
	addProvider("lyrics", plugin.Candidate{
		Title: "Track", Author: "Singer", Lyrics: timed, DurationMS: 204000,
	})

	run := func(fallback bool) []string {
		t.Helper()
		resp := h.doJSON(t, "POST", "/tracks/"+itoa(id)+"/scrape", map[string]any{"plugin_id": primary, "fallback": fallback}, token)
		result := decode[struct {
			Plugin  string
			Matched bool
			Sources []string
		}](t, resp)
		if resp.StatusCode != http.StatusOK || !result.Matched || result.Plugin != "primary" {
			t.Fatalf("scrape: %d, %+v", resp.StatusCode, result)
		}
		return result.Sources
	}
	if sources := run(false); !slices.Equal(sources, []string{"primary"}) {
		t.Fatalf("one-source scrape: %v", sources)
	}
	first, err := h.cat.TrackMusicMetadata(ctx, id)
	if err != nil || first.Lyrics != "Plain" || first.CoverPath != nil {
		t.Fatalf("one-source metadata: %+v, %v", first, err)
	}
	if sources := run(true); !slices.Equal(sources, []string{"primary", "https cover", "lyrics"}) {
		t.Fatalf("multi-source scrape: %v", sources)
	}
	combined, err := h.cat.TrackMusicMetadata(ctx, id)
	if err != nil || combined.Artist != "Singer" || combined.AlbumKey != first.AlbumKey || combined.Lyrics != timed || combined.CoverPath == nil {
		t.Fatalf("multi-source metadata: %+v, %v", combined, err)
	}
	run(false)
	previous, err := h.cat.TrackMusicMetadata(ctx, id)
	if err != nil || previous.Lyrics != timed || previous.CoverPath == nil {
		t.Fatalf("complete metadata lost on rerun: %+v, %v", previous, err)
	}
}
