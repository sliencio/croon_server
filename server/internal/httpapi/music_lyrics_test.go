package httpapi_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"croon/server/internal/catalog"
)

func TestMusicMetadataPrefersSameNameLocalLyrics(t *testing.T) {
	h := newHarness(t)
	token := h.tokenFor(t, h.seedAdmin(t, "admin", "pw"))
	root := t.TempDir()
	writeAudio(t, filepath.Join(root, "歌曲.mp3"), "audio")
	resp := h.doJSON(t, "POST", "/library/sources", map[string]string{
		"title": "Music", "root_path": root, "content_type": "music",
	}, token)
	source := decode[struct{ ID int64 }](t, resp)
	if resp := h.doJSON(t, "POST", "/library/sources/"+itoa(source.ID)+"/scan", nil, token); resp.StatusCode != http.StatusOK {
		t.Fatalf("scan: %d", resp.StatusCode)
	}
	songs := decode[struct{ Songs []struct{ ID int64 } }](t, h.doJSON(t, "GET", "/music/songs", nil, token)).Songs
	if len(songs) != 1 {
		t.Fatalf("expected one song, got %+v", songs)
	}
	id := songs[0].ID
	const saved = "[00:01.00]Online"
	if err := h.cat.SaveMusicMetadata(t.Context(), id, catalog.MusicMetadata{Lyrics: saved}); err != nil {
		t.Fatal(err)
	}
	checkLyrics := func(want string) {
		t.Helper()
		reply := h.doJSON(t, "GET", "/tracks/"+itoa(id)+"/music-metadata", nil, token)
		got := decode[catalog.MusicMetadata](t, reply)
		if reply.StatusCode != http.StatusOK || got.Lyrics != want {
			t.Fatalf("status %d, lyrics %q, want %q", reply.StatusCode, got.Lyrics, want)
		}
	}

	checkLyrics(saved)
	const local = "[00:02.50]本地歌词"
	sidecar := filepath.Join(root, "歌曲.lrc")
	if err := os.WriteFile(sidecar, []byte("\ufeff"+local+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	checkLyrics(local)
	if err := os.Remove(sidecar); err != nil {
		t.Fatal(err)
	}
	checkLyrics(saved)
	outside := filepath.Join(t.TempDir(), "private.lrc")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, sidecar); err != nil {
		t.Fatal(err)
	}
	checkLyrics(saved)
}
