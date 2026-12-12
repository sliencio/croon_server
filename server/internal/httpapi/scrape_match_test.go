package httpapi

import "testing"

func TestAudiobookCompatibilityLookup(t *testing.T) {
	for _, test := range []struct{ title, narrator, wantTitle, wantCredit string }{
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
		// 喜马拉雅常用「丨」「|」「（」分隔，系列名要能切出来。
		{"灵境行者-紫襟", "灵境行者丨腾讯动漫原著丨卖报小郎君口碑新作丨紫襟领衔多人有声剧", true},
		{"凡人修仙传 -姜广涛", "凡人修仙传|杨洋主演影视原著|姜广涛配音多播版本", true},
		{"第九特区-纪涵邦", "第九特区|末世|基建|纪涵邦|伪戒", true},
		{"道士不好惹-嘉伟", "道士不好惹| 古井观传奇|紫袍道士绝代道人", true},
		{"龙族-沈念如", "龙族（1-4季合集） | 江南著 | 全配音演员阵容 | 辰羽参演", true},
		{"盗墓笔记5之谜海归巢-周建龙", "盗墓笔记丨周建龙经典版丨1-8部全集，含《七星鲁王宫》、《秦岭神树》", true},
	}
	for _, tt := range tests {
		if got := sameScrapeTitle(tt.a, tt.b); got != tt.want {
			t.Errorf("%q %q: got %v", tt.a, tt.b, got)
		}
	}
}
