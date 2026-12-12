package httpapi

import (
	"encoding/json"
	"slices"
	"testing"

	"croon/server/internal/catalog"
)

func TestPrimaryMusicArtist(t *testing.T) {
	for credit, want := range map[string]string{
		"周杰伦 & 费玉清":        "周杰伦",
		"王菲 _ 陈奕迅":         "王菲",
		"张学友、黎明":           "张学友",
		"Daoko &amp; 米津玄師": "Daoko",
		"AC&DC":            "AC&DC",
	} {
		if got := catalog.PrimaryMusicArtist(credit); got != want {
			t.Errorf("first singer for %q = %q, want %q", credit, got, want)
		}
	}
}

func TestQQArtistAvatarPrefersLibraryTrackThenFallsBackToSearchRank(t *testing.T) {
	var result qqAvatarSearch
	if err := json.Unmarshal([]byte(`{"data":{"song":{"list":[
		{"songname":"Tag","singer":[{"name":"Tank","mid":"first"}]},
		{"songname":"Another","singer":[{"name":"Tank","mid":"second"}]},
		{"songname":"三国恋2022","singer":[{"name":"Tank吕建忠","mid":"track"},{"name":"F.I.R.飞儿乐团","mid":"collaborator"}]},
		{"songname":"三国恋2022","singer":[{"name":"Tank","mid":"invalid/path"}]}
	]}}}`), &result); err != nil {
		t.Fatal(err)
	}
	want := []string{qqArtistAvatarPrefix + "track.jpg", qqArtistAvatarPrefix + "first.jpg", qqArtistAvatarPrefix + "second.jpg"}
	if got := result.avatarCandidates("Tank", "三国恋2022"); !slices.Equal(got, want) {
		t.Fatalf("song title should identify the singer before using namesakes: %v", got)
	}
	if got := result.avatarCandidates("Tank", "Unavailable"); !slices.Equal(got, want[1:]) {
		t.Fatalf("missing song should leave matching singer names in search order: %v", got)
	}
	if got := result.avatarCandidates("Tan", "三国恋2022"); len(got) != 0 {
		t.Fatalf("used an unverified partial match: %v", got)
	}
}
