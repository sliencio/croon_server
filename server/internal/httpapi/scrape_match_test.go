package httpapi

import "testing"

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
		{"盗墓笔记2之秦岭树", "盗墓笔记2之云顶天宫", false},
		{"盗墓笔记2之秦岭树", "盗墓笔记1-七星鲁王宫", false},
	}
	for _, tt := range tests {
		if got := sameScrapeTitle(tt.a, tt.b); got != tt.want {
			t.Errorf("%q %q: got %v", tt.a, tt.b, got)
		}
	}
}
