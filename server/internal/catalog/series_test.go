package catalog

import "testing"

func TestGuessSeriesBase(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{"盗墓笔记1之七星鲁王宫 - 周建龙", "盗墓笔记"},
		{"盗墓笔记2之秦岭神树", "盗墓笔记"},
		{"盗墓笔记 第3部", "盗墓笔记"},
		{"鬼吹灯之精绝古城", "鬼吹灯"},
		{"鬼吹灯之龙岭迷窟", "鬼吹灯"},
		{"三体（全三册）", "三体"},
		{"三体2：黑暗森林", "三体"},
		{"大奉打更人 - 头陀渊", "大奉打更人"},
		{"平凡的世界 第二部", "平凡的世界"},

		// 开头就是编号，没有可提取的书名
		{"第1部 开端", ""},
		{"01 - 序章", ""},

		// 只有一个字，不足以作为系列名
		{"书1", ""},

		// 没有分隔符的普通书名，原样返回，但因为唯一所以不会归组
		{"白夜行", "白夜行"},
	}

	for _, c := range cases {
		if got := guessSeriesBase(c.title); got != c.want {
			t.Errorf("guessSeriesBase(%q) = %q, want %q", c.title, got, c.want)
		}
	}
}

func TestGuessSeriesBaseGroupsSameTitles(t *testing.T) {
	titles := []string{
		"盗墓笔记1之七星鲁王宫 - 周建龙",
		"盗墓笔记2之秦岭神树 - 周建龙",
		"盗墓笔记3之云顶天宫 - 周建龙",
	}

	groups := map[string]int{}
	for _, title := range titles {
		if base := guessSeriesBase(title); base != "" {
			groups[base]++
		}
	}

	if len(groups) != 1 {
		t.Fatalf("groups = %v, want 1", groups)
	}
	if groups["盗墓笔记"] != 3 {
		t.Fatalf("盗墓笔记 group = %d, want 3", groups["盗墓笔记"])
	}
}
