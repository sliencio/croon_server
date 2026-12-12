package httpapi_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/httpapi"
)

func TestCollaborationArtistAvatarUsesCachedGroupThenFirstArtist(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	h := newHarnessConfigured(t, func(opts *httpapi.Options) { opts.DataDir = data })
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	resp := h.doJSON(t, "POST", "/library/sources", map[string]string{
		"title": "Music", "root_path": t.TempDir(), "content_type": "music",
	}, token)
	source := decode[struct{ ID int64 }](t, resp)
	const credit = "周杰伦 & 费玉清"
	const first = "周杰伦"
	work, err := h.cat.UpsertWorkTyped(ctx, source.ID, "Album", "Album", catalog.ContentMusic)
	if err != nil {
		t.Fatal(err)
	}
	artist := credit
	if _, err := h.cat.UpdateWork(ctx, work, catalog.WorkPatch{Author: &artist}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(data, "covers"), 0700); err != nil {
		t.Fatal(err)
	}
	addAvatar := func(name, filename, hash string) {
		t.Helper()
		path := "covers/" + filename
		if err := os.WriteFile(filepath.Join(data, path), []byte("GIF89a"+hash), 0600); err != nil {
			t.Fatal(err)
		}
		if err := h.cat.SaveMusicArtistAvatar(ctx, name, path, hash); err != nil {
			t.Fatal(err)
		}
	}
	type artistsPage struct {
		Artists []struct {
			Name        string
			DisplayName string `json:"display_name"`
			Hash        string `json:"avatar_hash"`
		}
	}
	loadArtists := func() artistsPage {
		return decode[artistsPage](t, h.doJSON(t, "GET", "/music/artists", nil, token))
	}
	avatarURL := func(name string) string {
		return "/music/artists/avatar?name=" + url.QueryEscape(name)
	}
	if list := loadArtists(); len(list.Artists) != 1 || list.Artists[0].Hash != "" {
		t.Fatalf("uncached artist should show a placeholder: %+v", list.Artists)
	}
	if image := h.doJSON(t, "GET", avatarURL(credit), nil, token); image.StatusCode != http.StatusNotFound {
		t.Fatalf("uncached artist avatar should return 404: %d", image.StatusCode)
	}
	if cached, err := h.cat.StoredMusicArtistAvatar(ctx, first); err != nil || cached != (catalog.MusicArtistAvatar{}) {
		t.Fatalf("browsing populated the avatar cache: %+v, %v", cached, err)
	}
	addAvatar(first, "first.gif", "first-hash")
	list := loadArtists()
	if len(list.Artists) != 1 || list.Artists[0].Name != credit ||
		list.Artists[0].DisplayName != first || list.Artists[0].Hash != "first-hash" {
		t.Fatalf("artist list: %+v", list.Artists)
	}
	if image := h.doJSON(t, "GET", avatarURL(first), nil, token); image.StatusCode != http.StatusNotFound {
		t.Fatalf("a cached singer without a direct credit should not have a standalone endpoint: %d", image.StatusCode)
	}
	checkImage := func(hash string) {
		t.Helper()
		image := h.doJSON(t, "GET", avatarURL(credit), nil, token)
		body, err := io.ReadAll(image.Body)
		if err != nil || image.StatusCode != http.StatusOK || string(body) != "GIF89a"+hash {
			t.Fatalf("expected %s: %d %q %v", hash, image.StatusCode, body, err)
		}
	}
	checkImage("first-hash")
	addAvatar(credit, "group.gif", "group-hash")
	checkImage("group-hash")
}
