package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/store"
)

func TestParallelBookSearch(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, catalog: catalog.NewRepo(db), logger: slog.Default(), plugins: plugin.NewClient()}
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	var providers []catalog.Plugin
	for _, name := range []string{"缺署名", "已核实", "平台异常"} {
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var q plugin.Query
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.Title != "三体" || q.Narrator != "王明军" || q.Author != "" {
				t.Errorf("查询条件错误：%v %v", q, err)
			}
			started <- struct{}{}
			<-release
			c := plugin.Candidate{Title: "三体", MatchScore: 999, Summary: "资料", CoverURL: "https://example.org/a.jpg"}
			switch name {
			case "平台异常":
				http.Error(w, "错误", 503)
				return
			case "已核实":
				c = plugin.Candidate{Title: "三体|王明军单播", Narrator: "王明军"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{c, {Title: "三体|深度解析", Narrator: "王明军"}, {Title: "三体", Narrator: "李四"}}})
		}))
		defer h.Close()
		p, err := s.catalog.CreatePlugin(ctx, name, h.URL, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		providers = append(providers, p)
	}
	go func() {
		defer close(release)
		for range providers {
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Error("平台未并行启动")
				return
			}
		}
	}()
	work := catalog.Work{Title: "三体 - 刘慈欣 - 王明军", ContentType: catalog.ContentAudiobook}
	items, errors, q := s.scrapeWorkCandidates(ctx, work, providers, scrapeOptions{})
	if len(items) != 1 || items[0].Plugin != "已核实" || items[0].MatchScore != 79 || len(errors) != 1 || q == nil || q.Author != "刘慈欣" {
		t.Fatal(items, errors, q)
	}
}

func TestBookReferences(t *testing.T) {
	ref := plugin.Candidate{Title: "三体", Publisher: "讲书人", Summary: "演播：讲书人", CoverURL: "封面", ReferenceOnly: true}
	audio := plugin.Candidate{Title: "三体"}
	for _, voice := range []string{"", "讲书人"} {
		if bookMatchScore("三体", voice, ref) >= bookMatchScore("三体", voice, audio) {
			t.Fatal("参考资料覆盖有声书版本")
		}
	}
	hits, refs := matchNamedCandidates(catalog.Work{ContentType: catalog.ContentAudiobook}, plugin.Query{Title: "三体", Narrator: "讲书人"}, []plugin.Candidate{ref})
	if len(hits) != 0 || len(refs) != 1 || refs[0].Narrator != "" {
		t.Fatal(hits, refs)
	}
}

func TestBookRanking(t *testing.T) {
	p := []catalog.Plugin{{ID: 1, ContentType: "audiobook"}, {ID: 2, ContentType: "audiobook", ScrapeDefault: true}}
	if workScrapePlugins(p, "audiobook", scrapeOptions{})[0].ID != 2 {
		t.Fatal("同分时应先使用默认插件")
	}
	if selected := workScrapePlugins(p, "audiobook", scrapeOptions{PluginID: 1}); len(selected) != 1 || selected[0].ID != 1 {
		t.Fatal(selected)
	}
	a := plugin.Candidate{Title: "三体", Narrator: "王明军"}
	b := plugin.Candidate{Title: "三体", Narrator: "王明军工作室", Summary: "简介", CoverURL: "封面"}
	if bookMatchScore("三体", "王明军", a) >= bookMatchScore("三体", "王明军", b) {
		t.Fatal("封面应与演播同等重要")
	}
	covered := plugin.Candidate{Title: "三体", CoverURL: "封面"}
	if bookMatchScore("三体", "王明军", a) != bookMatchScore("三体", "王明军", covered) {
		t.Fatal("有封面和署名一致应占相同权重")
	}
	withCover := plugin.Candidate{Title: "三体", Narrator: "王明军", CoverURL: "封面"}
	summarized := plugin.Candidate{Title: "三体", Narrator: "王明军", Summary: "简介"}
	if bookMatchScore("三体", "王明军", withCover) <= bookMatchScore("三体", "王明军", summarized) {
		t.Fatal("封面应比简介权重更高")
	}
	if !derivedBook("三体", "《三体》深度解析") || derivedBook("三体解读", "三体解读") {
		t.Fatal("衍生节目过滤错误")
	}
}

func TestBookSearchKeepsPublisherMatchedCandidate(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, catalog: catalog.NewRepo(db), logger: slog.Default(), plugins: plugin.NewClient()}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{
			// 演播字段为空，但发布账号就是要求的演播者（如喜马拉雅只写“出品：北冥有声”）。
			{Title: "修真四万年|星域四万年|修真科技|重生热血|多人", Publisher: "北冥有声", Summary: "简介", CoverURL: "https://example.org/a.jpg"},
			{Title: "修真四万年", Narrator: "北冥有声"},
			// 既没有演播也没有能对上的发布账号，仍应被过滤。
			{Title: "修真四万年", Summary: "没有署名"},
		}})
	}))
	defer provider.Close()
	p, err := s.catalog.CreatePlugin(ctx, "测试", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	work := catalog.Work{Title: "修真四万年 - 卧牛真人 - 北冥有声", ContentType: catalog.ContentAudiobook}
	items, failures, _ := s.scrapeWorkCandidates(ctx, work, []catalog.Plugin{p}, scrapeOptions{})
	if len(failures) != 0 {
		t.Fatal(failures)
	}
	var publisherMatched bool
	for _, item := range items {
		if item.Narrator == "" && item.Publisher == "" {
			t.Fatalf("unsigned candidate should be dropped: %+v", item)
		}
		if item.Publisher == "北冥有声" && item.Title == "修真四万年|星域四万年|修真科技|重生热血|多人" {
			publisherMatched = true
		}
	}
	if !publisherMatched || len(items) != 2 {
		t.Fatalf("publisher matched candidate missing: %+v", items)
	}
}

func TestPublisherAccountWinsOverTitleNarrator(t *testing.T) {
	work := catalog.Work{ContentType: catalog.ContentAudiobook, Title: "春来枕星河 - 程饭饭 - 金鲸鱼声工场"}
	query := plugin.Query{Title: "春来枕星河", Narrator: "金鲸鱼声工场"}
	item := plugin.Candidate{
		Title:     "春来枕星河 | 古言甜宠多人剧 | 周帅领衔演播 | 金鲸鱼声工场",
		Narrator:  "周帅领衔",
		Publisher: "金鲸鱼声工场",
		Summary:   "简介",
		CoverURL:  "https://example.org/a.jpg",
	}
	matches, _ := matchNamedCandidates(work, query, []plugin.Candidate{item})
	if len(matches) != 1 || matches[0].Narrator != "金鲸鱼声工场" || matches[0].MatchScore != 100 {
		t.Fatalf("publisher-matched candidate should win: %+v", matches)
	}
	// 发布账号对不上时仍按原有演播署名核对，不放过别的版本。
	other := plugin.Candidate{Title: "春来枕星河", Narrator: "周帅领衔", Publisher: "别的账号"}
	if matches, _ := matchNamedCandidates(work, query, []plugin.Candidate{other}); len(matches) != 0 {
		t.Fatalf("mismatched candidate should be dropped: %+v", matches)
	}
}
