package httpapi

import (
	"strings"
	"unicode"
)

// scrapeTitleKey 保留完整的英文单词；中文标题后常带作者、演播或序号。
func scrapeTitleKey(title string) string {
	title = strings.TrimSpace(title)
	if strings.HasPrefix(title, "《") {
		if i := strings.Index(title, "》"); i > 0 {
			return strings.TrimSpace(title[len("《"):i])
		}
	}
	runes := []rune(title)
	han := false
	for i, r := range runes {
		if unicode.Is(unicode.Han, r) {
			han = true
		}
		if i == 0 {
			continue
		}
		if r == '-' || r == '_' || r == '—' || r == '–' || r == '|' || unicode.IsDigit(r) || (unicode.IsSpace(r) && (han || (i+1 < len(runes) && unicode.IsDigit(runes[i+1])))) {
			return strings.TrimSpace(string(runes[:i]))
		}
	}
	return title
}

// scrapeSeriesQuery 从「盗墓笔记2之秦岭树」这类标题里取出系列名「盗墓笔记2」，
// 用来多一次搜索。很多专辑名只写系列，不带「之」后面的副标题。
func scrapeSeriesQuery(title string) string {
	title = strings.TrimSpace(title)
	if i := strings.Index(title, "之"); i > 0 {
		prefix := strings.TrimRight(title[:i], "-_—–·| ")
		if len([]rune(prefix)) >= 2 {
			return prefix
		}
	}
	return ""
}

func sameScrapeTitle(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	if strings.EqualFold(a, b) {
		return true
	}
	keyA, keyB := scrapeTitleKey(a), scrapeTitleKey(b)
	if len([]rune(keyA)) >= 2 && strings.EqualFold(keyA, keyB) {
		numberA, numberB := titleNumber(a, keyA), titleNumber(b, keyB)
		if numberA == "" || numberB == "" || numberA == numberB {
			// 系列名和编号都一样时还要看副标题：
			// 「盗墓笔记2之秦岭树」和「盗墓笔记2之云顶天宫」是两本书。
			tailA, tailB := titleTail(a, keyA, numberA), titleTail(b, keyB, numberB)
			if tailA == "" || tailB == "" || looseTailsMatch(tailA, tailB) {
				return true
			}
		}
	}
	// 兜底：标题里常混着「广播剧」「原著」「完结」、演播者名字和系列号，
	// 把制作信息剥掉再比一次，差一个字（秦岭树 / 秦岭神树）也算同一本。
	looseA, looseB := looseScrapeTitle(a), looseScrapeTitle(b)
	short := min(len([]rune(looseA)), len([]rune(looseB)))
	if short < 2 {
		return false
	}
	if strings.EqualFold(looseA, looseB) {
		return true
	}
	// 两边都带数字时，不把不同编号的续作或分卷当成同一本。
	numberA, numberB := scrapeNumbers(looseA), scrapeNumbers(looseB)
	if numberA != "" && numberB != "" && numberA != numberB {
		return false
	}
	return short >= 6 && editDistance(looseA, looseB) <= 1
}

// looseScrapeTitle 只留下书名内容：去掉制作信息、演播者、分隔符和「之」。
func looseScrapeTitle(title string) string {
	title = strings.TrimSpace(title)
	cut := len(title)
	for _, marker := range []string{
		"广播剧", "有声书", "有声小说", "有声剧", "多人剧", "多人有声", "广播剧社",
		"演播", "播讲", "主播", "讲述", "出品", "制作", "原著", "完结", "全集", "全本", "合集",
	} {
		if i := strings.Index(title, marker); i > 0 && i < cut {
			cut = i
		}
	}
	title = strings.TrimSpace(title[:cut])
	title = stripNarratorSuffix(title)

	const separators = "·・|丨︱:：,，.。-_—–/\\()（）【】[]！!?？\"“”'‘’ \t"
	var b strings.Builder
	for _, r := range title {
		if strings.ContainsRune(separators, r) || r == '之' {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// stripNarratorSuffix 去掉「书名-周建龙)」这类演播者后缀。
// 连字符前面是数字时不当分隔符，否则「盗墓笔记2-秦岭神树」会被截断。
func stripNarratorSuffix(title string) string {
	runes := []rune(title)
	for i := len(runes) - 1; i > 0; i-- {
		r := runes[i]
		if i == len(runes)-1 && (r == ')' || r == '）') {
			continue
		}
		if r != '-' && r != '_' && r != '—' && r != '–' {
			continue
		}
		if unicode.IsDigit(runes[i-1]) {
			return title
		}
		suffix := strings.TrimRight(strings.TrimSpace(string(runes[i+1:])), ")）")
		if n := len([]rune(suffix)); n > 0 && n <= 6 {
			return strings.TrimSpace(string(runes[:i]))
		}
		return title
	}
	return title
}

// titleTail 取系列名和编号之后的副标题，用来区分同系列的下一本。
func titleTail(title, key, number string) string {
	t, k := []rune(title), []rune(key)
	if len(t) < len(k) || !strings.EqualFold(string(t[:len(k)]), key) {
		return ""
	}
	rest := strings.TrimLeftFunc(string(t[len(k):]), isTitleSeparator)
	if number != "" && strings.HasPrefix(rest, number) {
		rest = rest[len(number):]
	}
	rest = strings.TrimLeftFunc(rest, isTitleSeparator)
	return looseScrapeTitle(rest)
}

func isTitleSeparator(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("-_:：·・|丨︱", r)
}

func looseTailsMatch(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	short := min(len([]rune(a)), len([]rune(b)))
	return short >= 2 && editDistance(a, b) <= 1
}

// scrapeNumbers 取出字符串里的数字串，用来区分不同卷。
func scrapeNumbers(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// editDistance 是两次编辑以内的 Levenshtein 距离，够了就提前返回。
func editDistance(a, b string) int {
	ar, br := []rune(a), []rune(b)
	if len(ar) > len(br) {
		ar, br = br, ar
	}
	prev := make([]int, len(ar)+1)
	curr := make([]int, len(ar)+1)
	for i := range prev {
		prev[i] = i
	}
	for j := 1; j <= len(br); j++ {
		curr[0] = j
		best := curr[0]
		for i := 1; i <= len(ar); i++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			curr[i] = min(prev[i]+1, curr[i-1]+1, prev[i-1]+cost)
			best = min(best, curr[i])
		}
		if best > 2 {
			return 3
		}
		prev, curr = curr, prev
	}
	return prev[len(ar)]
}

// 两边都带数字时，不把不同编号的续作或分卷当成同一本。
func titleNumber(title, key string) string {
	if !strings.HasPrefix(strings.ToLower(title), strings.ToLower(key)) {
		return ""
	}
	suffix := strings.TrimLeftFunc(title[len(key):], func(r rune) bool { return unicode.IsSpace(r) || r == '-' || r == '_' || r == '—' || r == '–' })
	var digits []rune
	for _, r := range suffix {
		if !unicode.IsDigit(r) {
			break
		}
		digits = append(digits, r)
	}
	return string(digits)
}
