package httpapi

import (
	"testing"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

// 同分时按固定优先级取更可信的来源，评分不同时仍然看分数。
func TestBestWorkScrapeCandidateBreaksTiesByPlatformOrder(t *testing.T) {
	work := catalog.Work{Title: "三体", ContentType: catalog.ContentAudiobook}
	first := scrapePlatformAliases[0]
	second := scrapePlatformAliases[1]
	third := scrapePlatformAliases[2]
	last := scrapePlatformAliases[len(scrapePlatformAliases)-1]
	firstLegacy := scrapePlatformOrder[0]
	secondLegacy := scrapePlatformOrder[1]
	cases := []struct {
		name       string
		candidates []plugin.Candidate
		want       string
	}{
		{
			name: "同分时排在前面的来源优先",
			candidates: []plugin.Candidate{
				{Plugin: second, Title: "三体", Narrator: "王明军", MatchScore: 100},
				{Plugin: first, Title: "三体", Narrator: "王明军", MatchScore: 100},
			},
			want: first,
		},
		{
			name: "同分时第二顺位优先于第三顺位",
			candidates: []plugin.Candidate{
				{Plugin: third, Title: "三体", MatchScore: 98},
				{Plugin: second, Title: "三体", MatchScore: 98},
			},
			want: second,
		},
		{
			name: "同分时第一顺位优先于第三顺位",
			candidates: []plugin.Candidate{
				{Plugin: third, Title: "三体", MatchScore: 100},
				{Plugin: first, Title: "三体", MatchScore: 100},
			},
			want: first,
		},
		{
			name: "分数更高时不受来源顺序影响",
			candidates: []plugin.Candidate{
				{Plugin: last, Title: "三体", MatchScore: 100},
				{Plugin: first, Title: "三体", MatchScore: 99},
			},
			want: last,
		},
		{
			name: "未知来源排在已知来源之后",
			candidates: []plugin.Candidate{
				{Plugin: "自制插件", Title: "三体", MatchScore: 90},
				{Plugin: last, Title: "三体", MatchScore: 90},
			},
			want: last,
		},
		{
			name: "旧插件返回原平台名时仍按原优先级",
			candidates: []plugin.Candidate{
				{Plugin: secondLegacy, Title: "三体", MatchScore: 100},
				{Plugin: firstLegacy, Title: "三体", MatchScore: 100},
			},
			want: firstLegacy,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := bestWorkScrapeCandidate(work, tc.candidates); got.Plugin != tc.want {
				t.Fatalf("got %q, want %q", got.Plugin, tc.want)
			}
		})
	}
}

func TestScrapePlatformRank(t *testing.T) {
	for i, name := range scrapePlatformOrder {
		if got := scrapePlatformRank(name); got != i {
			t.Fatalf("%q rank = %d, want %d", name, got, i)
		}
		if got := scrapePlatformRank(scrapePlatformAliases[i]); got != i {
			t.Fatalf("%q rank = %d, want %d", scrapePlatformAliases[i], got, i)
		}
	}
	if got := scrapePlatformRank("未知平台"); got != len(scrapePlatformOrder) {
		t.Fatalf("未知平台 rank = %d, want %d", got, len(scrapePlatformOrder))
	}
}
