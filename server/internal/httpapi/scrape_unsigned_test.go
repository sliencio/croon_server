package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/store"
)

func TestScrapeNameRuleCleansFolderNoise(t *testing.T) {
	rules, err := compileScrapeNameRules(catalog.ContentAudiobook, []scrapeNameRule{
		{{Kind: "title"}, {Kind: "literal", Text: " - "}, {Kind: "narrator"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, title, narrator string }{
		{"盗墓笔记2之秦岭树-周建龙)", "盗墓笔记2之秦岭树", "周建龙"},
		{"三体 - 王明军）", "三体", "王明军"},
		{"捞尸人-柱子】", "捞尸人", "柱子"},
		{"道士不好惹-嘉伟", "道士不好惹", "嘉伟"},
	} {
		queries := scrapeNameQueries(rules, tc.name)
		if len(queries) != 1 || queries[0].Title != tc.title || queries[0].Narrator != tc.narrator {
			t.Errorf("%q: %+v", tc.name, queries)
		}
	}
}

func TestBookVolumeTypoTolerance(t *testing.T) {
	for _, tc := range []struct {
		wanted, candidate string
		want              bool
	}{
		{"盗墓笔记2之秦岭树", "盗墓笔记丨周建龙经典版丨1-8部全集，含《七星鲁王宫》、《秦岭神树》", true},
		{"盗墓笔记2之秦岭神树", "盗墓笔记丨周建龙经典版丨含《秦岭神树》", true},
		{"盗墓笔记2之秦岭神树", "盗墓笔记丨周建龙经典版丨含《云顶天宫》", false},
		{"盗墓笔记8之大结局上", "盗墓笔记丨周建龙经典版丨含《大结局上下》", true},
		{"三体", "三体丨王明军", true},
	} {
		if got := matchesBookVolume(tc.wanted, tc.candidate); got != tc.want {
			t.Errorf("%q / %q = %v, want %v", tc.wanted, tc.candidate, got, tc.want)
		}
	}
}

func TestNarratorInTitleTail(t *testing.T) {
	work := catalog.Work{ContentType: catalog.ContentAudiobook, Title: "捞尸人"}
	query := plugin.Query{Title: "捞尸人", Narrator: "柱子"}
	for _, title := range []string{
		"捞尸人丨柱子",
		"捞尸人|柱子演播",
		"捞尸人｜柱子工作室",
		"捞尸人（柱子播讲）",
		"捞尸人【柱子经典版】",
	} {
		matches, unsigned := matchNamedCandidates(work, query, []plugin.Candidate{{Title: title}})
		if len(matches) != 1 || matches[0].Narrator != "柱子" || len(unsigned) != 0 {
			t.Errorf("%q: matches=%+v unsigned=%+v", title, matches, unsigned)
		}
	}
	// 别的账号明确署名时直接排除，不留进待选。
	other := plugin.Query{Title: "捞尸人", Narrator: "柱子"}
	matches, unsigned := matchNamedCandidates(work, other, []plugin.Candidate{{Title: "捞尸人|小诸葛演播"}})
	if len(matches) != 0 || len(unsigned) != 0 {
		t.Errorf("matches=%+v unsigned=%+v", matches, unsigned)
	}
	// 没有署名线索的同名版本留作待选。
	matches, unsigned = matchNamedCandidates(work, other, []plugin.Candidate{{Title: "捞尸人|民间奇谈"}})
	if len(matches) != 0 || len(unsigned) != 1 {
		t.Errorf("matches=%+v unsigned=%+v", matches, unsigned)
	}
}

func TestScrapeBatchPicksUnsignedEdition(t *testing.T) {
	cover := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
	}))
	defer cover.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var query plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil || query.Title != "道士不好惹" || query.Narrator != "嘉伟" {
			t.Errorf("查询错误：%+v %v", query, err)
		}
		// 插件不给演播字段，只有一部简介提到主持人。
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{
			{Title: "道士不好惹|多人版|风水秘术", Summary: "新人新作，欢迎收听。", CoverURL: cover.URL + "/a.png"},
			{Title: "道士不好惹|古井观传奇", Summary: "嘉伟老师于2021年离世，存留音频至1677集。"},
			{Title: "道士不好惹|悬疑灵异|都市幽默"},
		}})
	}))
	defer provider.Close()

	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := catalog.NewRepo(db)
	s := Server{catalog: repo, logger: slog.Default(), plugins: plugin.NewClient(), dataDir: t.TempDir()}
	source, err := repo.CreatePlugin(ctx, "测试", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	library, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "书库", Kind: "local", RootPath: t.TempDir(), ContentType: catalog.ContentAudiobook})
	if err != nil {
		t.Fatal(err)
	}
	workID, err := repo.UpsertWorkTyped(ctx, library.ID, "道士不好惹-嘉伟", "道士不好惹-嘉伟", catalog.ContentAudiobook)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := compileScrapeNameRules(catalog.ContentAudiobook, []scrapeNameRule{
		{{Kind: "title"}, {Kind: "literal", Text: " - "}, {Kind: "narrator"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	work, err := repo.GetWork(ctx, workID)
	if err != nil {
		t.Fatal(err)
	}
	failure, outcome := s.scrapeBatchItem(ctx, catalog.ScrapeTarget{WorkID: workID}, catalog.ContentAudiobook,
		[]catalog.Plugin{source}, scrapeOptions{nameRules: rules}, func(string) {})
	if outcome != scrapeMatched || failure.Reason != "" {
		t.Fatalf("outcome=%v reason=%q", outcome, failure.Reason)
	}
	updated, err := repo.GetWork(ctx, workID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "道士不好惹" || updated.Narrator != "嘉伟" || updated.Summary == "" {
		t.Fatalf("没有套用书名和演播：%+v（原 %q）", updated, work.Title)
	}
}

// 目录名写错字时，规则只从目录名命中，不能拿目录名覆盖库里已经正确的书名。
func TestScrapeKeepsCorrectedTitle(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{
			{Title: "盗墓笔记丨周建龙经典版丨含《秦岭神树》", Summary: "南派三叔原著"},
		}})
	}))
	defer provider.Close()

	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := catalog.NewRepo(db)
	s := Server{catalog: repo, logger: slog.Default(), plugins: plugin.NewClient(), dataDir: t.TempDir()}
	source, err := repo.CreatePlugin(ctx, "测试", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	library, err := repo.CreateSource(ctx, catalog.SourceSpec{Title: "书库", Kind: "local", RootPath: t.TempDir(), ContentType: catalog.ContentAudiobook})
	if err != nil {
		t.Fatal(err)
	}
	workID, err := repo.UpsertWorkTyped(ctx, library.ID, "盗墓笔记2之秦岭树-周建龙)", "盗墓笔记2之秦岭神树", catalog.ContentAudiobook)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := compileScrapeNameRules(catalog.ContentAudiobook, []scrapeNameRule{
		{{Kind: "title"}, {Kind: "literal", Text: " - "}, {Kind: "narrator"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	failure, outcome := s.scrapeBatchItem(ctx, catalog.ScrapeTarget{WorkID: workID}, catalog.ContentAudiobook,
		[]catalog.Plugin{source}, scrapeOptions{nameRules: rules}, func(string) {})
	if outcome != scrapeMatched || failure.Reason != "" {
		t.Fatalf("outcome=%v reason=%q", outcome, failure.Reason)
	}
	updated, err := repo.GetWork(ctx, workID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "盗墓笔记2之秦岭神树" || updated.Narrator != "周建龙" {
		t.Fatalf("书名被目录名覆盖：%+v", updated)
	}
}

func TestTitleKeyKeepsLeadingDigits(t *testing.T) {
	for _, tc := range []struct{ title, key string }{
		{"749局绝密档案", "749局绝密档案"},
		{"749局绝密档案|悬疑灵异|恐怖推理", "749局绝密档案"},
		{"从1982开始的赶山生涯", "从1982开始的赶山生涯"},
		{"从1982开始的赶山生涯|重生赚钱|东北猎人", "从1982开始的赶山生涯"},
		{"盗墓笔记2之秦岭神树", "盗墓笔记"},
		{"三体-王明军", "三体"},
	} {
		if got := scrapeTitleKey(tc.title); got != tc.key {
			t.Errorf("%q -> %q, want %q", tc.title, got, tc.key)
		}
	}
}

func TestUnsignedCandidateIgnoresTitleSpacing(t *testing.T) {
	work := catalog.Work{ContentType: catalog.ContentAudiobook, Title: "宋藏"}
	query := plugin.Query{Title: "宋藏", Narrator: "传说中的方片K"}
	matches, unsigned := matchNamedCandidates(work, query, []plugin.Candidate{{Title: "宋 藏"}})
	if len(matches) != 0 || len(unsigned) != 1 {
		t.Fatalf("matches=%+v unsigned=%+v", matches, unsigned)
	}
}
