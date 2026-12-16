package httpapi

import "testing"

// 目录里写完整账号、平台标题只写核心名字时仍要能核对出演播者。
func TestCutScrapeCreditMatchesAccountCoreName(t *testing.T) {
	cases := []struct {
		label    string
		narrator string
		rest     string
		ok       bool
	}{
		{"王明军单播", "王明军", "单播", true},
		{"周默&沈念如领衔有声剧", "讲故事的周默", "&沈念如领衔有声剧", true},
		{"安可/尘萱/思远/天行", "小嘛小安可", "/尘萱/思远/天行", true},
		{"云天河", "云天河", "", true},
		{"与剧情无关的片段", "王明军", "", false},
		{"周", "讲故事的周默", "", false},
	}
	for _, tc := range cases {
		rest, ok := cutScrapeCredit(tc.label, tc.narrator)
		if ok != tc.ok || (ok && rest != tc.rest) {
			t.Fatalf("cutScrapeCredit(%q, %q) = (%q, %v), want (%q, %v)",
				tc.label, tc.narrator, rest, ok, tc.rest, tc.ok)
		}
	}
}

func TestNarratorTitleTailAcceptsCreditSeparators(t *testing.T) {
	for _, rest := range []string{"", "  ", "单播", "领衔有声剧", "&沈念如", "/尘萱", "、思远", "和沈念如", "与云天河"} {
		if !narratorTitleTail(rest) {
			t.Fatalf("narratorTitleTail(%q) = false, want true", rest)
		}
	}
	for _, rest := range []string{"无关内容", "沈念如领衔"} {
		if narratorTitleTail(rest) {
			t.Fatalf("narratorTitleTail(%q) = true, want false", rest)
		}
	}
}
