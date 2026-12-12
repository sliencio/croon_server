package httpapi

import (
	"encoding/json"
	"testing"
)

func TestFirstAvatarArtist(t *testing.T) {
	for credit, want := range map[string]string{
		"周杰伦 & 费玉清":        "周杰伦",
		"王菲 _ 陈奕迅":         "王菲",
		"张学友、黎明":           "张学友",
		"Daoko &amp; 米津玄師": "Daoko",
		"AC&DC":            "AC&DC",
	} {
		if got := firstAvatarArtist(credit); got != want {
			t.Errorf("first singer for %q = %q, want %q", credit, got, want)
		}
	}
}

func TestQQAvatarRequiresOneExactSingerIdentity(t *testing.T) {
	var result qqAvatarSearch
	if err := json.Unmarshal([]byte(`{"data":{"song":{"list":[
		{"singer":[{"name":"G.E.M. 邓紫棋","mid":"correct"}]},
		{"singer":[{"name":"G.E.M.邓紫棋","mid":"correct"},{"name":"Other","mid":"other"}]},
		{"singer":[{"name":"G.E.M.邓紫棋","mid":"invalid/path"}]}
	]}}}`), &result); err != nil {
		t.Fatal(err)
	}
	if got := result.avatarFor("G.E.M.邓紫棋"); got != qqArtistAvatarPrefix+"correct.jpg" {
		t.Fatalf("avatar = %q", got)
	}
	if got := result.avatarFor("邓紫棋"); got != "" {
		t.Fatalf("used an unverified partial match: %q", got)
	}
	result.Data.Song.List[1].Singer[0].MID = "ambiguous"
	if got := result.avatarFor("G.E.M.邓紫棋"); got != "" {
		t.Fatalf("chose between multiple identities: %q", got)
	}
}
