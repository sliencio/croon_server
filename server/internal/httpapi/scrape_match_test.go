package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
	"croon/server/internal/store"
)

func TestFillAudiobookCredits(t *testing.T) {
	for _, tc := range []struct{ title, summary, author, narrator string }{
		{"凡人修仙传｜忘语原著｜姜广涛演播", "", "忘语", "姜广涛"},
		{"凡人修仙传|上部|桑梓单播版本", "", "", "桑梓"},
		{"凡人修仙传|姜广涛配音多播版本", "", "", "姜广涛"},
		{"庆余年 | 墨法歌单播版", "", "", "墨法歌"},
		{"灵境行者", "旁白/张元清：有声的紫襟\n作者：卖报小郎君", "卖报小郎君", "有声的紫襟"},
		{"三体", "作者：刘慈欣，播讲：有声社。", "刘慈欣", "有声社"},
		{"盗墓笔记", "原著南派三叔，欢迎订阅。", "南派三叔", ""},
		{"作品（VIP尊享版）", "【作者简介】\n困的睡不着，签约作家。", "困的睡不着", ""},
		{"书名 - 第二卷", "【作者/主播简介】\n欢迎收听。", "", ""},
	} {
		c := plugin.Candidate{Title: tc.title, Summary: tc.summary}
		fillAudiobookCredits(catalog.Work{ContentType: catalog.ContentAudiobook}, &c)
		if c.Author != tc.author || c.Narrator != tc.narrator {
			t.Errorf("%s: %q %q", tc.title, c.Author, c.Narrator)
		}
	}
	c := plugin.Candidate{Title: "书名", Summary: "作者：甲，演播：乙。"}
	fillAudiobookCredits(catalog.Work{ContentType: catalog.ContentMusic}, &c)
	if c.Author != "" || c.Narrator != "" {
		t.Fatal("音乐资料不应被修改")
	}
	c.Author, c.Narrator = "原作者", "原演播"
	fillAudiobookCredits(catalog.Work{ContentType: catalog.ContentAudiobook}, &c)
	if c.Author != "原作者" || c.Narrator != "原演播" {
		t.Fatal("不能覆盖插件提供的署名")
	}
}

func TestAudiobookCompatibilityLookup(t *testing.T) {
	for _, test := range []struct{ title, narrator, wantTitle, wantCredit string }{
		{"三途志 - 崔走召 - 张二狗讲故事", "", "三途志", "张二狗讲故事"},
		{"44号棺材铺 - 雁栖鸣工作室", "", "44号棺材铺", "雁栖鸣工作室"},
		{"李哪吒上学记｜一二年级 - 东海小学广播站", "", "李哪吒上学记｜一二年级", "东海小学广播站"},
		{"4-7岁睡前故事 - 宝宝巴士", "已确认演播者", "4-7岁睡前故事", "已确认演播者"},
		{"1980巴山猎耕记", "", "1980巴山猎耕记", ""},
	} {
		title, credit := audiobookCompatibilityLookup(test.title, test.narrator)
		if title != test.wantTitle || credit != test.wantCredit {
			t.Errorf("%q -> (%q, %q), want (%q, %q)", test.title, title, credit, test.wantTitle, test.wantCredit)
		}
	}
}

func TestScrapeTitleMatch(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"庆余年 - 猫腻_演播", "庆余年", true}, {"庆余年 001 作者", "庆余年", true},
		{"庆余年001", "庆余年", true}, {"庆余年", "庆余年_有声书", true},
		{"《庆余年》作者", "庆余年", true}, {"三体", "三体：死神永生", false},
		{"庆余年", "剧情歌【方寸无衣配音社】", false}, {"The Lord", "The Hobbit", false},
		{"三体2", "三体3", false}, {"三体 002", "三体 003", false}, {"1984", "1984", true}, {"a-1", "a-2", false},
		// 标题里混着制作信息和系列号时，仍然要能认出是同一本书。
		{"鬼吹灯·黄皮子坟 广播剧 天下霸唱原著 729声工场制作 30完结", "鬼吹灯2·黄皮子坟 | 广播剧 | 天下霸唱原著 729声工场制作", true},
		{"鬼吹灯·黄皮子坟 广播剧 天下霸唱原著 729声工场制作 30完结", "鬼吹灯 黄皮子坟", true},
		{"庆余年 有声书", "庆余年 广播剧", true},
		{"鬼吹灯", "鬼吹灯之黄皮子坟", false},
		// 书名少一个字、带演播者后缀、用「之」连接，仍要能对上。
		{"盗墓笔记2之秦岭树-周建龙)", "盗墓笔记2-秦岭神树", true},
		{"盗墓笔记2之秦岭树", "盗墓笔记2-秦岭神树", true},
		{"盗墓笔记2之秦岭树", "盗墓笔记1-七星鲁王宫", false},
		// 系列名一致、卷号不冲突就放行：副标题不同宁可多匹配，让人手动改名。
		{"盗墓笔记2之秦岭树", "盗墓笔记2之云顶天宫", true},
		// 标题里常用「丨」「|」「（」分隔，系列名要能切出来。
		{"灵境行者-紫襟", "灵境行者丨腾讯动漫原著丨卖报小郎君口碑新作丨紫襟领衔多人有声剧", true},
		{"凡人修仙传 -姜广涛", "凡人修仙传|杨洋主演影视原著|姜广涛配音多播版本", true},
		{"第九特区-纪涵邦", "第九特区|末世|基建|纪涵邦|伪戒", true},
		{"道士不好惹-嘉伟", "道士不好惹| 古井观传奇|紫袍道士绝代道人", true},
		{"龙族-沈念如", "龙族（1-4季合集） | 江南著 | 全配音演员阵容 | 辰羽参演", true},
		{"盗墓笔记5之谜海归巢-周建龙", "盗墓笔记丨周建龙经典版丨1-8部全集，含《七星鲁王宫》、《秦岭神树》", true},
		{"茅山弟子", "【新民间剧场】茅山弟子丨茅山捉诡人作者清子携叶少阳归来丨悬疑", true},
		{"从1982开始的赶山生涯", "从1982开始的赶山生涯|重生赚钱|东北猎人|经典年代剧|无系统|多人有声剧", true},
	}
	for _, tt := range tests {
		if got := sameScrapeTitle(tt.a, tt.b); got != tt.want {
			t.Errorf("%q %q: got %v", tt.a, tt.b, got)
		}
	}
}

func TestAudiobookNameMetadataOnly(t *testing.T) {
	checkBookNames(t, []plugin.Query{
		{Title: "三途志", Author: "崔走召", Narrator: "张二狗讲故事"},
		{Title: "测试作品", Author: "佚名", Narrator: "工作室"},
		{Title: "缺少作者", Narrator: "有声社"},
	})
}

func checkBookNames(t *testing.T, names []plugin.Query) {
	t.Helper()
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := catalog.NewRepo(db)
	s := Server{db: db, catalog: repo, logger: slog.Default(), plugins: plugin.NewClient()}
	rules, err := compileScrapeNameRules(catalog.ContentAudiobook, []scrapeNameRule{
		{{Kind: "title"}, {Kind: "literal", Text: "-"}, {Kind: "author"}, {Kind: "literal", Text: "-"}, {Kind: "narrator"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.bookNameRules.Store(&rules)
	for _, raw := range []string{"测试作品-有声社", "测试作品--有声社", "测试作品-作者-有声社"} {
		parsed := workScrapeNameQueries(catalog.Work{ContentType: catalog.ContentAudiobook, Title: raw}, rules)
		if len(parsed) != 1 || parsed[0].Title != "测试作品" || parsed[0].Narrator != "有声社" {
			t.Fatalf("拆分失败：%s %+v", raw, parsed)
		}
	}
	source, err := repo.CreateSource(ctx, catalog.SourceSpec{Kind: "local", Title: "测试", RootPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	calls := make(chan map[string]any, 8)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]any
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		calls <- q
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []any{
			map[string]any{"title": q["title"], "narrator": "错误版本"},
			map[string]any{"title": q["title"], "narrator": q["narrator"], "summary": "作者：平台作者，演播：错误署名。"},
		}})
	}))
	defer provider.Close()
	providerInfo, err := repo.CreatePlugin(ctx, "测试插件", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		raw := name.Title + " - " + name.Author + " - " + name.Narrator
		id, err := repo.UpsertWorkTyped(ctx, source.ID, raw, raw, catalog.ContentAudiobook)
		if err != nil {
			t.Fatal(err)
		}
		work, err := repo.GetWork(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if view := s.viewWork(work); view.Title != name.Title || view.Author != name.Author || view.Narrator != name.Narrator {
			t.Fatalf("作品展示错误：%+v", view)
		}
		result, outcome := s.scrapeBatchItem(ctx, catalog.ScrapeTarget{WorkID: id}, catalog.ContentAudiobook, []catalog.Plugin{providerInfo}, scrapeOptions{nameRules: rules}, func(string) {})
		if outcome != scrapeMatched || len(calls) != 1 {
			t.Fatalf("匹配失败：%+v，请求次数 %d", result, len(calls))
		}
		q := <-calls
		if _, sent := q["author"]; sent || q["title"] != name.Title || q["narrator"] != name.Narrator {
			t.Fatalf("搜索条件有误：%v", q)
		}
		saved, err := repo.GetWork(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		author := name.Author
		if author == "" {
			author = "平台作者"
		}
		if saved.Title != name.Title || saved.Author != author || saved.Narrator != name.Narrator || saved.RelPath != raw {
			t.Fatalf("保存错误：%+v", saved)
		}
	}
}

func TestAudiobookAuthorDoesNotRankCandidates(t *testing.T) {
	work := catalog.Work{Title: "测试作品", Author: "作者甲", Narrator: "演播乙"}
	candidates := []plugin.Candidate{
		{Title: work.Title, Author: work.Author, Narrator: "演播甲"},
		{Title: work.Title, Narrator: "演播乙"},
	}
	if bestWorkScrapeCandidate(work, candidates).Narrator != "演播乙" {
		t.Fatal("作者不应参与排序")
	}
}

func TestBookTitleAndNarratorSpacing(t *testing.T) {
	rules, err := compileScrapeNameRules(catalog.ContentAudiobook, []scrapeNameRule{
		{{Kind: "title"}, {Kind: "literal", Text: " - "}, {Kind: "narrator"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, configured := range [][]compiledScrapeNameRule{nil, rules} {
		s := Server{}
		s.bookNameRules.Store(&configured)
		for _, tc := range []struct{ name, title, voice string }{
			{"大奉打更人 -头陀渊", "大奉打更人", "头陀渊"},
			{"三体-王明军", "三体", "王明军"},
			{"三体- 王明军", "三体", "王明军"},
			{"三体 - 王明军", "三体", "王明军"},
			{"盗墓笔记2之秦岭神树-周建龙", "盗墓笔记2之秦岭神树", "周建龙"},
		} {
			view := s.viewWork(catalog.Work{Title: tc.name, ContentType: catalog.ContentAudiobook})
			if view.Title != tc.title || view.Narrator != tc.voice {
				t.Fatalf("%q: %+v", tc.name, view)
			}
		}
	}
	for _, raw := range []string{"盗墓笔记2-秦岭神树", "作品 - 第二部", "作品-珍藏版", "The Last - Chapter"} {
		if _, ok := inferredBookName(catalog.Work{Title: raw}); ok {
			t.Errorf("误拆：%q", raw)
		}
	}
}

func TestBookVolumeNarratorEdition(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var query plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil || query.Title != "盗墓笔记2之秦岭神树" || query.Narrator != "周建龙" || query.Author != "" {
			t.Errorf("查询错误：%+v %v", query, err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []plugin.Candidate{
			{Title: "盗墓笔记2-秦岭神树", Summary: "主播: 静斐sue"},
			{Title: "盗墓笔记丨周建龙经典版丨含《秦岭神树》", Narrator: "其他人"},
			{Title: "盗墓笔记2之云顶天宫", Narrator: "周建龙"},
			{Title: "盗墓笔记丨周建龙经典版丨含《七星鲁王宫》"},
			{Title: "盗墓笔记丨周建龙经典版丨1-8部全集，含《七星鲁王宫》、《秦岭神树》", Summary: "《盗墓笔记》周建龙有声版。"},
		}})
	}))
	defer provider.Close()
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{catalog: catalog.NewRepo(db), logger: slog.Default(), plugins: plugin.NewClient()}
	source, err := s.catalog.CreatePlugin(ctx, "测试", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	work := catalog.Work{ContentType: catalog.ContentAudiobook, Title: "盗墓笔记2之秦岭神树-周建龙"}
	candidates, failures, name := s.scrapeWorkCandidates(ctx, work, []catalog.Plugin{source}, scrapeOptions{})
	if len(candidates) == 0 || candidates[0].Narrator != "周建龙" || !strings.Contains(candidates[0].Title, "1-8部") || name == nil || name.Title != "盗墓笔记2之秦岭神树" {
		t.Fatal(candidates, failures, name)
	}
	// 只带《秦岭神树》的单卷版可以作为候选留下，但不能混进别的卷或别的演播者。
	for _, c := range candidates {
		if c.Narrator != "周建龙" || !strings.Contains(c.Title, "秦岭神树") {
			t.Fatalf("候选不该包含别的卷或别的演播者：%+v", c)
		}
	}
}

func TestBookCreditFallback(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, catalog: catalog.NewRepo(db), logger: slog.Default(), plugins: plugin.NewClient()}
	src, err := s.catalog.CreateSource(ctx, catalog.SourceSpec{Kind: "local", Title: "测试", RootPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q plugin.Query
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.Author != "" {
			t.Errorf("查询有误：%+v %v", q, err)
		}
		var items []plugin.Candidate
		switch q.Title {
		case "三体":
			items = []plugin.Candidate{{Title: "三体（全六季）| 精品广播剧"}, {Title: "三体|有声书全本无删减|王明军单播|刘慈欣原著", Summary: "已核对"}}
		case "大奉打更人":
			items = []plugin.Candidate{{Title: "大奉打更人丨头陀渊领衔多人有声剧|畅听全集", Summary: "已核对"}, {Title: "大奉打更人丨边江工作室新版"}}
		case "盗墓笔记8之大结局上", "盗墓笔记8之大结局下":
			items = []plugin.Candidate{{Title: "盗墓笔记丨周建龙经典版丨1-8部全集，含《大结局上下》", Summary: "已核对"}}
		case "法医秦明":
			items = []plugin.Candidate{{Title: "法医秦明系列大合集(全22册)｜骆驼演播", Summary: "已核对"}}
		case "唯一同名":
			if q.Narrator == "" {
				items = []plugin.Candidate{{Title: q.Title, Summary: "已核对"}}
			}
		case "多个同名":
			items = []plugin.Candidate{{Title: q.Title, Summary: "已核对"}, {Title: q.Title + "丨完整版", Summary: "另一版"}}
		case "署名冲突":
			items = []plugin.Candidate{{Title: q.Title, Narrator: "其他人"}, {Title: q.Title + "丨其他人经典版"}}
		default:
			t.Errorf("不应查询：%+v", q)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": items})
	}))
	defer provider.Close()
	p, err := s.catalog.CreatePlugin(ctx, "测试", provider.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		title, voice string
		want         scrapeOutcome
	}{
		{"三体", "王明军", scrapeMatched}, {"大奉打更人", "头陀渊", scrapeMatched},
		{"盗墓笔记8之大结局上", "周建龙", scrapeMatched}, {"盗墓笔记8之大结局下", "周建龙", scrapeMatched},
		{"法医秦明", "骆驼", scrapeMatched}, {"唯一同名", "演播甲", scrapeMatched}, {"多个同名", "演播甲", scrapeMatched}, {"署名冲突", "演播甲", scrapeMissed},
	} {
		raw := tc.title + " - 本地作者 - " + tc.voice
		id, err := s.catalog.UpsertWorkTyped(ctx, src.ID, raw, raw, catalog.ContentAudiobook)
		if err != nil {
			t.Fatal(err)
		}
		item, outcome := s.scrapeBatchItem(ctx, catalog.ScrapeTarget{WorkID: id}, catalog.ContentAudiobook, []catalog.Plugin{p}, scrapeOptions{}, func(string) {})
		if outcome != tc.want || item.Narrator != tc.voice || item.Title != tc.title {
			t.Fatalf("%s：%v %+v", raw, outcome, item)
		}
		saved, err := s.catalog.GetWork(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if outcome == scrapeMatched && (saved.Title != tc.title || saved.Narrator != tc.voice || saved.Author != "本地作者" || saved.Summary != "已核对") {
			t.Fatal(saved)
		}
		if outcome == scrapeMissed && saved.Title != raw {
			t.Fatal(saved)
		}
	}
}
