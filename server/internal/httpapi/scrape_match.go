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
	if len([]rune(keyA)) < 2 || !strings.EqualFold(keyA, keyB) {
		return false
	}
	numberA, numberB := titleNumber(a, keyA), titleNumber(b, keyB)
	if numberA != "" && numberB != "" && numberA != numberB {
		return false
	}
	return true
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
