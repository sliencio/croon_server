package httpapi

import (
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/scanner"
)

func TestSongDisplayTitle(t *testing.T) {
	for _, tc := range []struct {
		file, stored, artist, want string
	}{
		{"林俊杰 - 第几个100天.flac", "林俊杰 - 第几个100天", "林俊杰", "第几个100天"},
		{"G_E_M_ 邓紫棋 - A_I_N_Y_.(ogg).strm", "", "G.E.M. 邓紫棋", "A.I.N.Y."},
		{"Adele - Set Fire to the Rain_H.flac", "", "Adele", "Set Fire to the Rain"},
		{"南拳妈妈 - 下雨天 (Live).mp3", "", "南拳妈妈", "下雨天 (Live)"},
		{"Artist - Song.mp3", "标题 - 保留原样", "Artist", "标题 - 保留原样"},
		{"Part I - Part II.mp3", "", "Different Artist", "Part I - Part II"},
	} {
		song := catalog.Song{FilePath: "/music/" + tc.file, Title: tc.stored, Artist: tc.artist}
		if got := viewSong(song).Title; got != tc.want {
			t.Errorf("viewSong(%q).Title = %q, want %q", tc.file, got, tc.want)
		}
	}
}

func TestMusicQueriesCleansStrmNames(t *testing.T) {
	tests := []struct {
		title      string
		wantTitle  string
		wantAuthor string
	}{
		{"Adele - Hello.(ogg)", "Hello", "Adele"},
		{"F_I_R_飞儿乐团 - Fly Away.(ogg)", "Fly Away", "F.I.R.飞儿乐团"},
		{"Charlie Puth _ Selena Gomez - We Don&#39;t Talk Anymore.(ogg)", "We Don't Talk Anymore", "Charlie Puth & Selena Gomez"},
		{"G_E_M_ 邓紫棋 - A_I_N_Y_.(ogg)", "A.I.N.Y.", "G.E.M. 邓紫棋"},
		{"S_H_E - 不想长大.(ogg)", "不想长大", "S.H.E"},
		{"田馥甄 - 小幸运 (Live)_L.(ogg)", "小幸运 (Live)", "田馥甄"},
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
	got, outcome := matchMusicTrack(query, []plugin.Candidate{{Title: "Hello", Author: "Adele"}})
	if outcome != musicMatched {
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

func TestMusicCreditAliasesAndMatchReasons(t *testing.T) {
	query := plugin.Query{Title: "心之火", Author: "F.I.R.飞儿乐团 & 彭佳慧"}
	got := []plugin.Candidate{{Title: "心之火", Author: "彭佳慧 & F.I.R.", Album: "A", AlbumID: "1"}}
	if _, status := matchMusicTrack(query, got); status != musicMatched {
		t.Fatalf("matching duet got status %v", status)
	}
	if _, status := matchMusicTrack(query, []plugin.Candidate{{Title: "心之火", Author: "F.I.R."}}); status != musicMetadataMismatch {
		t.Fatalf("single artist should not replace duet: %v", status)
	}
	got = append(got, plugin.Candidate{Title: "心之火", Author: "飞儿乐团 & 彭佳慧", Album: "B", AlbumID: "2"})
	if _, status := matchMusicTrack(query, got); status != musicAmbiguous {
		t.Fatalf("covers from distinct editions should remain ambiguous: %v", status)
	}
	if _, status := matchMusicTrack(query, nil); status != musicNoCandidates {
		t.Fatalf("no-candidate result: %v", status)
	}
	query.Title = "心之火 (Live)"
	if _, status := matchMusicTrack(query, got); status != musicMetadataMismatch {
		t.Fatalf("live version should not match studio version: %v", status)
	}
}

func TestMusicQueriesAddsLocalizedCreditAndCopyAlternatives(t *testing.T) {
	_, aliases := musicQueries("林俊杰 _ G_E_M_ 邓紫棋 - 手心的蔷薇(1).(ogg)", catalog.MusicMetadata{}, catalog.Track{}, scanner.MusicTags{})
	var artistAlias, copyTitle bool
	for _, alias := range aliases {
		artistAlias = artistAlias || alias.Author == "林俊杰 & 邓紫棋"
		copyTitle = copyTitle || alias.Title == "手心的蔷薇"
	}
	if !artistAlias || !copyTitle {
		t.Fatalf("missing restore queries for STRM filename: %+v", aliases)
	}
}

func TestMusicQueriesAddsDecorationAlternatives(t *testing.T) {
	tests := []struct {
		title string
		want  []string
	}{
		{"谭咏麟 - 再见亦是泪!_.(ogg)", []string{"再见亦是泪"}},
		{"神木与瞳 - 为你而活 (Single Version)_L.(ogg)", []string{"为你而活"}},
		{"神木与瞳 - 最爱的人伤我最深 音乐万万岁 现场版 10_07_04_L.(ogg)", []string{"最爱的人伤我最深"}},
		{"Queen - We Will Rock You (Remastered 2011)_H", []string{"We Will Rock You"}},
		{"林俊杰 _ G_E_M_ 邓紫棋 - 手心的蔷薇.(ogg)", []string{"手心的蔷薇"}},
	}
	for _, tc := range tests {
		_, alternatives := musicQueries(tc.title, catalog.MusicMetadata{}, catalog.Track{}, scanner.MusicTags{})
		got := map[string]bool{}
		for _, alternative := range alternatives {
			got[alternative.Title] = true
		}
		for _, want := range tc.want {
			if !got[want] {
				t.Errorf("musicQueries(%q) alternatives missing %q: %+v", tc.title, want, alternatives)
			}
		}
	}
}
