package httpapi

import (
	"encoding/json"
	"testing"
)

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
