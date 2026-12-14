package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

func TestAudiobookNameRulesAndApply(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	seedLibrary(t, h, token)
	id, _ := firstWork(t, h, token)
	workPath := "/works/" + itoa(id)
	title := "刘慈欣@三体@珍藏版@有声社"
	resp := h.doJSON(t, http.MethodPatch, workPath, map[string]string{"title": title, "author": "旧作者", "narrator": "旧演播"}, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}

	const path = "/scrape/name-rules/audiobook"
	var rules json.RawMessage = []byte(`{"rules":[
		[{"kind":"title"},{"kind":"literal","text":"@"},{"kind":"wildcard"}],
		[{"kind":"author"},{"kind":"literal","text":"@"},{"kind":"title"},{"kind":"literal","text":"@"},{"kind":"wildcard"},{"kind":"literal","text":"@"},{"kind":"narrator"}]
	]}`)
	resp = h.doJSON(t, http.MethodPut, path, rules, token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save rules: %d %+v", resp.StatusCode, decode[map[string]any](t, resp))
	}
	resp = h.doJSON(t, http.MethodPut, path, json.RawMessage(`{"rules":[[{"kind":"title"},{"kind":"artist"}]]}`), token)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid rule: %d", resp.StatusCode)
	}
	builtin := decode[struct{ Rules []any }](t, h.doJSON(t, http.MethodGet, "/scrape/name-rules/music", nil, token))
	if builtin.Rules == nil || len(builtin.Rules) != 0 {
		t.Fatalf("music rules must be separate: %+v", builtin.Rules)
	}

	calls := make(chan string, 10)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		calls <- q.Title
		var candidates []plugin.Candidate
		if q.Title == "三体" && q.Author == "" && q.Narrator == "有声社" {
			candidates = []plugin.Candidate{
				{Title: "三体", Author: "刘慈欣", Narrator: "另一个演播"},
				{Title: "三体", Author: "其他作者", Narrator: "有声社", Summary: "新简介"},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": candidates})
	}))
	defer provider.Close()
	if _, err := h.cat.CreatePlugin(context.Background(), "book", provider.URL, "", nil); err != nil {
		t.Fatal(err)
	}
	result := decode[struct{ Candidates []plugin.Candidate }](t,
		h.doJSON(t, http.MethodPost, workPath+"/scrape", map[string]any{}, token))
	var searched []string
	for len(calls) > 0 {
		searched = append(searched, <-calls)
	}
	if !slices.Equal(searched, []string{"三体"}) || len(result.Candidates) != 1 || result.Candidates[0].Narrator != "有声社" || result.Candidates[0].Author != "刘慈欣" {
		t.Fatalf("wrong rule order or candidates: %v %+v", searched, result.Candidates)
	}
	picked := result.Candidates[0]
	resp = h.doJSON(t, http.MethodPost, workPath+"/scrape/apply", map[string]any{
		"title": picked.Title, "author": picked.Author, "narrator": picked.Narrator, "summary": picked.Summary, "replace_metadata": true,
	}, token)
	work := decode[struct{ Title, Author, Narrator, Summary string }](t, resp)
	if resp.StatusCode != http.StatusOK || work.Title != "三体" || work.Author != "刘慈欣" || work.Narrator != "有声社" || work.Summary != "新简介" {
		t.Fatalf("apply: %d %+v", resp.StatusCode, work)
	}
}

func TestMusicNameRuleMatchesMultipleArtists(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "Song@mix@Singer One+Singer Two.mp3"), "track")
	src := decode[struct{ ID int64 }](t, h.doJSON(t, http.MethodPost, "/library/sources",
		map[string]string{"title": "Music", "root_path": root, "content_type": "music"}, token))
	if resp := h.doJSON(t, http.MethodPost, "/library/sources/"+itoa(src.ID)+"/scan", nil, token); resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	body := json.RawMessage(`{"rules":[[{"kind":"title"},{"kind":"literal","text":"@"},{"kind":"wildcard"},
		{"kind":"literal","text":"@"},{"kind":"artist"},{"kind":"literal","text":"+"},{"kind":"artist"}]]}`)
	if resp := h.doJSON(t, http.MethodPut, "/scrape/name-rules/music", body, token); resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		var candidates []plugin.Candidate
		if q.Title == "Song" && q.Author == "Singer One & Singer Two" {
			candidates = []plugin.Candidate{{Title: q.Title, Author: q.Author, Lyrics: "[00:00]Verse"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": candidates})
	}))
	defer provider.Close()
	ctx := context.Background()
	p, err := h.cat.CreatePlugin(ctx, "music", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	kind := catalog.ContentMusic
	if _, err := h.cat.UpdatePlugin(ctx, p.ID, catalog.PluginPatch{ContentType: &kind}); err != nil {
		t.Fatal(err)
	}
	songs := decode[struct{ Songs []struct{ ID int64 } }](t, h.doJSON(t, http.MethodGet, "/music/songs", nil, token)).Songs
	if len(songs) != 1 {
		t.Fatalf("songs: %v", songs)
	}
	result := decode[struct{ Matched bool }](t,
		h.doJSON(t, http.MethodPost, "/tracks/"+itoa(songs[0].ID)+"/scrape", map[string]any{}, token))
	metadata, err := h.cat.TrackMusicMetadata(ctx, songs[0].ID)
	if !result.Matched || err != nil || metadata.Artist != "Singer One & Singer Two" {
		t.Fatalf("scrape: %+v, metadata %+v, error %v", result, metadata, err)
	}
}
