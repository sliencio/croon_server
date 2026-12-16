package httpapi

import "testing"

// 平台专辑名常写成「书名|卖点标签|演播者」，书名之外的部分不该让整条候选被丢掉。
func TestSameScrapeTitleWithPlatformTags(t *testing.T) {
	cases := []struct {
		title     string
		candidate string
		want      bool
	}{
		{"被退婚后，我的诗仙身份曝光了", "被退婚后 我的诗仙身份曝光了|逍遥小贵婿|穿越架空逆袭", true},
		{"被退婚后，我的诗仙身份曝光了", "被退婚后 我的诗仙身份曝光了丨逍遥小贵婿丨穿越架空逆袭", true},
		{"穿成大佬黑月光", "完结⭐穿成大佬黑月光| 穿越种田&悬疑推理&权谋迷局｜脑洞反转｜VIP免费多人剧", true},
		{"骨谈", "骨谈|悬疑多人有声剧|子铭&陌上&莱兮&追马演播", true},
		{"灵车", "灵车|惊悚悬疑猎奇民间怪谈|精品三播", true},
		// 只是同系列或同词根，不能算同一本。
		{"斩仙缘", "斩仙|重生复仇|杀伐果断|热血爽文", false},
		{"凤星", "穿越之嫡女邪妃 |爆笑灵宠|权谋复仇|凤星降世 |多播", false},
		{"凤星", "鬼医凤九、凤星转世", false},
		{"末世真的太好吃了", "末世真的太美味了丨末日降临丨苍耳出品", false},
		{"大宸谣", "大宸电台", false},
	}
	for _, c := range cases {
		if got := sameScrapeTitle(c.title, c.candidate); got != c.want {
			t.Errorf("sameScrapeTitle(%q, %q) = %v，想要 %v", c.title, c.candidate, got, c.want)
		}
	}
}

func TestSameScrapeHeadingIgnoresCandidateTags(t *testing.T) {
	cases := []struct {
		title     string
		candidate string
		want      bool
	}{
		{"中国绝密档案：东北怪事丨黄河捞尸", "中国绝密档案：东北怪事丨黄河捞尸", true},
		{"人间最得意", "人间最得意|古风仙侠热血同名动漫原著|半坛醋执导多人有声剧", true},
		// 区间号在平台标题里会被写成半角连字符。
		{"4~7岁睡前故事", "4-7岁睡前故事 | 弹弹和星星 | 宝宝巴士", true},
		// 平台会在书名后缀一两个字，书名够长时容忍。
		{"上下五千年：秒懂中国", "上下五千年：秒懂中国史丨狮子老爸儿童历史故事广播剧", true},
		// 书名可能落在平台标题的第二段。
		{"狮子老爸孙子兵法与三十六计", "免费|狮子老爸孙子兵法与三十六计|文韬武略统统拿下", true},
		{"末日蟑螂2：丧尸传", "末日蟑螂2：丧尸传丨正统续作9年重现", true},
		// 候选第一段和书名不同时不做后缀放宽，避免把挂名的节目算成原著。
		{"人间最得意", "最得意的人生|都市生活", false},
	}
	for _, c := range cases {
		if got := sameScrapeHeading(c.title, c.candidate); got != c.want {
			t.Errorf("sameScrapeHeading(%q, %q) = %v，想要 %v", c.title, c.candidate, got, c.want)
		}
	}
}

// 平台署名常写成多人组合或带 CV 前缀，不能因为这些写法判成演播冲突。
func TestMatchesNameCreditWithGroups(t *testing.T) {
	cases := []struct {
		wanted string
		actual string
		want   bool
	}{
		{"CV子铭", "子铭&陌上&莱兮&追马", true},
		{"cv半坛醋", "半坛醋执导", true},
		{"小夜光", "小夜光&云天河", true},
		{"牛大宝", "_牛大宝_", true},
		{"羽暮", "羽蓦", false},
		{"", "随便谁", true},
	}
	for _, c := range cases {
		if got := matchesNameCredit(c.wanted, c.actual); got != c.want {
			t.Errorf("matchesNameCredit(%q, %q) = %v，想要 %v", c.wanted, c.actual, got, c.want)
		}
	}
}

func TestTitleNamesCredit(t *testing.T) {
	cases := []struct {
		title string
		voice string
		want  bool
	}{
		{"人间最得意|古风仙侠热血同名动漫原著|半坛醋执导多人有声剧", "cv半坛醋", true},
		{"攻玉｜凝陇｜周默&沈念如领衔有声剧", "讲故事的周默", true},
		{"三体|刘慈欣", "王明军", false},
	}
	for _, c := range cases {
		if got := titleNamesCredit(c.title, c.voice); got != c.want {
			t.Errorf("titleNamesCredit(%q, %q) = %v，想要 %v", c.title, c.voice, got, c.want)
		}
	}
}
