package httpapi

import (
	"slices"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/scanner"
)

func TestCompatibilityMusicQueries(t *testing.T) {
	for _, tc := range []struct{ filename, title, artist string }{
		{"幻听 - 许嵩", "幻听", "许嵩"},
		{"李翊君 -永远永远", "永远永远", "李翊君"},
		{"Groove Coverage-Far Away From Home", "Far Away From Home", "Groove Coverage"},
		{"鷺巣詩郎_高橋洋子 - 残酷な天使のテーゼ_lt", "残酷な天使のテーゼ", "高橋洋子"},
		{"Mine - Illenium Remix", "Mine (Illenium Remix)", ""},
	} {
		t.Run(tc.filename, func(t *testing.T) {
			track := catalog.Track{DurationMS: 230000}
			tags := scanner.MusicTags{Album: "Known album"}
			original, alternatives := musicQueries(tc.filename, catalog.MusicMetadata{}, track, tags)
			retries := compatibilityMusicQueries(tc.filename, original, catalog.MusicMetadata{}, tags, alternatives)
			want := plugin.Query{Title: tc.title, Author: tc.artist, Album: tags.Album, DurationMS: track.DurationMS, ContentType: "music", Compatibility: true}
			if !slices.Contains(retries, want) {
				t.Fatalf("retries = %#v, wanted %#v", retries, want)
			}
			if tc.filename == "Mine - Illenium Remix" && len(retries) != 1 {
				t.Fatalf("explicit remix must not fall back to the base title: %#v", retries)
			}
		})
	}
}

func TestCompatibilityMusicRequiresVerifiedRemixAndUnambiguousCredit(t *testing.T) {
	remix := plugin.Query{Title: "Mine (Illenium Remix)", Compatibility: true}
	candidate := plugin.Candidate{Title: remix.Title, Author: "ILLENIUM & Phoebe Ryan"}
	if _, status := matchMusicTrack(remix, []plugin.Candidate{candidate}); status == musicMatched {
		t.Fatal("older plugin can relabel a different version")
	}
	candidate.Compatibility = true
	if _, status := matchMusicTrack(remix, []plugin.Candidate{candidate}); status != musicMatched {
		t.Fatalf("verified remix status = %v", status)
	}
	retries := []plugin.Query{{Title: "Song", Author: "Artist"}, {Title: "Artist", Author: "Song"}}
	_, _, status := matchCompatibleMusic(retries, func(q plugin.Query) ([]plugin.Candidate, error) {
		return []plugin.Candidate{{Title: q.Title, Author: q.Author}}, nil
	})
	if status != musicAmbiguous {
		t.Fatalf("both filename orientations matched, status = %v", status)
	}
}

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
