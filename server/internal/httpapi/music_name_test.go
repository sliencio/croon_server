package httpapi

import (
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/scanner"
)

func TestMusicQueriesCleansStrmNames(t *testing.T) {
	tests := []struct {
		title      string
		wantTitle  string
		wantAuthor string
	}{
		{"Adele - Hello.(ogg)", "Hello", "Adele"},
		{"F_I_R_飞儿乐团 - Fly Away.(ogg)", "Fly Away", "F_I_R_飞儿乐团"},
		{"Charlie Puth _ Selena Gomez - We Don&#39;t Talk Anymore.(ogg)", "We Don't Talk Anymore", "Charlie Puth & Selena Gomez"},
		{"Coldplay - Viva la Vida.(flac)", "Viva la Vida", "Coldplay"},
		{"Adele - Hello", "Hello", "Adele"},
	}
	for _, tc := range tests {
		query, _ := musicQueries(tc.title, catalog.MusicMetadata{}, catalog.Track{}, scanner.MusicTags{})
		if query.Title != tc.wantTitle || query.Author != tc.wantAuthor {
			t.Errorf("musicQueries(%q) = (%q, %q), want (%q, %q)",
				tc.title, query.Title, query.Author, tc.wantTitle, tc.wantAuthor)
		}
	}
}

func TestMatchMusicTrackIgnoresFormatMarker(t *testing.T) {
	query := plugin.Query{Title: "Hello.(ogg)", Author: "Adele"}
	got, ok := matchMusicTrack(query, []plugin.Candidate{{Title: "Hello", Author: "Adele"}})
	if !ok {
		t.Fatalf("candidate should match, got %+v", got)
	}
	if got.Title != "Hello" {
		t.Fatalf("matched title = %q, want Hello", got.Title)
	}
}

func TestCleanMusicNameDecodesEntities(t *testing.T) {
	tests := map[string]string{
		"We Don&#39;t Talk Anymore": "We Don't Talk Anymore",
		"Hello.(ogg)":               "Hello",
		"Song (Live)":               "Song (Live)",
	}
	for input, want := range tests {
		if got := cleanMusicName(input); got != want {
			t.Errorf("cleanMusicName(%q) = %q, want %q", input, got, want)
		}
	}
}
