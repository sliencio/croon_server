package httpapi

import (
	"croon/server/internal/logbuf"
	"testing"
)

func TestLogCategoryFilter(t *testing.T) {
	entries := []logbuf.Entry{{Message: "system"}, {Message: "scrape", Attrs: map[string]any{"category": "plugin"}}}
	for _, tc := range []struct{ category, message string }{{"system", "system"}, {"plugin", "scrape"}} {
		got := filterLogCategory(entries, tc.category)
		if len(got) != 1 || got[0].Message != tc.message {
			t.Fatalf("%s: %#v", tc.category, got)
		}
	}
}
