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
			return true
		}
	}
	// 兜底：标题里常混着「广播剧」「原著」「完结」和系列号，
	// 把制作信息剥掉再比一次，「鬼吹灯2·黄皮子坟」能和「鬼吹灯·黄皮子坟」对齐。
	looseA, looseB := looseScrapeTitle(a), looseScrapeTitle(b)
	return len([]rune(looseA)) >= 2 && strings.EqualFold(looseA, looseB)
}

// looseScrapeTitle 只留下书名内容：去掉制作信息、分隔符和系列号。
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
	title = title[:cut]

	const separators = "·・|丨︱:：,，.。-_—–/\\()（）【】[]！!?？\"“”'‘’ \t"
	runes := []rune(title)
	var b strings.Builder
	for i, r := range runes {
		if strings.ContainsRune(separators, r) {
			continue
		}
		// 「鬼吹灯2·黄皮子坟」里的 2 是部数，不是书名的一部分。
		if unicode.IsDigit(r) && i+1 < len(runes) && strings.ContainsRune(separators, runes[i+1]) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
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
