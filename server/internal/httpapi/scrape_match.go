package httpapi

import (
	"regexp"
	"strings"
	"unicode"
)

func audiobookCompatibilityLookup(title, narrator string) (string, string) {
	if book, credit, ok := strings.Cut(title, " - "); ok {
		if _, last, found := strings.Cut(credit, " - "); found && !strings.Contains(last, " - ") {
			credit = last
		}
		credit = strings.TrimSpace(credit)
		if book = strings.TrimSpace(book); book != "" && credit != "" {
			if strings.TrimSpace(narrator) != "" {
				credit = strings.TrimSpace(narrator)
			}
			return book, credit
		}
	}
	return strings.TrimSpace(title), strings.TrimSpace(narrator)
}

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
	for i := 0; i < len(runes); {
		r := runes[i]
		if unicode.Is(unicode.Han, r) {
			han = true
		}
		if i == 0 {
			i++
			continue
		}
		if r == '-' || r == '_' || r == '—' || r == '–' || r == '|' || r == '｜' || r == '丨' || r == '︱' ||
			r == '(' || r == '（' || r == '[' || r == '【' {
			return strings.TrimSpace(string(runes[:i]))
		}
		if unicode.IsDigit(r) && han {
			end := i
			for end < len(runes) && unicode.IsDigit(runes[end]) {
				end++
			}
			followedByHan := end < len(runes) && unicode.Is(unicode.Han, runes[end]) && runes[end] != '之'
			// 年份等夹在书名里的多位数字保留；单字卷号或后接分隔/「之」的序号才算书名后缀。
			if end-i == 1 || !followedByHan {
				return strings.TrimSpace(string(runes[:i]))
			}
			i = end
			continue
		}
		if unicode.IsSpace(r) && (han || (i+1 < len(runes) && unicode.IsDigit(runes[i+1]))) {
			return strings.TrimSpace(string(runes[:i]))
		}
		i++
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

var numberedBook = regexp.MustCompile(`^(.+?)([0-9]+)之(.+)$`)

// 以单卷名搜索时，合集必须在同一系列中明确列出该卷，不能只凭系列名命中。
func matchesBookVolume(wanted, candidate string) bool {
	parts := numberedBook.FindStringSubmatch(wanted)
	if parts == nil {
		return true
	}
	heading := candidate
	if i := strings.IndexAny(heading, "|丨｜"); i >= 0 {
		heading = heading[:i]
	}
	heading = strings.TrimSpace(heading)
	if heading == parts[1] {
		if containsBookVolume(candidate, parts[3]) {
			return true
		}
		// 分成上下两册的单卷在全集目录里常合并标成“上下”。
		base := strings.TrimSuffix(strings.TrimSuffix(parts[3], "上"), "下")
		return base != parts[3] && base != "" && containsBookVolume(candidate, base+"上下")
	}
	suffix, ok := strings.CutPrefix(heading, parts[1]+parts[2])
	return ok && strings.HasPrefix(strings.TrimLeft(suffix, " 之-–—·：:"), parts[3])
}

// 合集目录偶尔写错一个字（秦岭树 / 秦岭神树），按《》里的卷名核对时容忍一处差异。
func containsBookVolume(candidate, volume string) bool {
	rest := candidate
	for {
		start := strings.Index(rest, "《")
		if start < 0 {
			return false
		}
		rest = rest[start+len("《"):]
		end := strings.Index(rest, "》")
		if end < 0 {
			return false
		}
		name := rest[:end]
		if name == volume || len([]rune(volume)) >= 3 && editDistance(name, volume) <= 1 {
			return true
		}
		rest = rest[end:]
	}
}

func sameScrapeTitle(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	if strings.EqualFold(a, b) {
		return true
	}
	// 系列大合集常把“系列大合集”直接写在主标题后面。
	if heading, _, ok := strings.Cut(b, "系列大合集"); ok && strings.TrimSpace(heading) == a {
		return true
	}
	keyA, keyB := scrapeTitleKey(a), scrapeTitleKey(b)
	if len([]rune(keyA)) >= 2 && strings.EqualFold(keyA, keyB) {
		numberA, numberB := titleNumber(a, keyA), titleNumber(b, keyB)
		// 系列名一致、卷号不冲突就算同一本。副标题不同也放行：
		// 宁可多匹配让人手动改名，也不要把一整个系列都判成未匹配。
		if numberA == "" || numberB == "" || numberA == numberB {
			return true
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
	if short >= 6 && editDistance(looseA, looseB) <= 1 {
		return true
	}
	return sameScrapeHeading(a, b)
}

// 平台专辑名常写成「免费|书名|卖点标签|演播者」，书名可能落在任意一段，
// 前面还常挂「完结」「精品」这类标签，所以逐段比一次。
func sameScrapeHeading(a, b string) bool {
	looseA := looseScrapeTitle(a)
	if len([]rune(looseA)) < 2 {
		return false
	}
	if looseB := looseScrapeTitle(b); len([]rune(looseB)) >= 2 && strings.EqualFold(looseA, looseB) {
		return true
	}
	runesA := len([]rune(looseA))
	segments := strings.FieldsFunc(b, func(r rune) bool { return strings.ContainsRune("|｜丨", r) })
	for _, segment := range segments {
		parts := []string{strings.TrimSpace(segment)}
		if trimmed := parts[0]; strings.HasPrefix(trimmed, "【") {
			if _, rest, ok := strings.Cut(trimmed, "】"); ok && strings.TrimSpace(rest) != "" {
				parts = append(parts, strings.TrimSpace(rest))
			}
		}
		for _, part := range parts {
			looseB := looseScrapeTitle(part)
			if len([]rune(looseB)) < 2 {
				continue
			}
			if strings.EqualFold(looseA, looseB) {
				return true
			}
			extra := len([]rune(looseB)) - runesA
			if extra <= 0 {
				continue
			}
			// 「完结⭐穿成大佬黑月光」这类前挂标签，去掉后就是同一个书名。
			if extra <= 4 && strings.HasSuffix(looseB, looseA) {
				return true
			}
			// 「上下五千年：秒懂中国」对「…秒懂中国史」这种只多一两个字的平台写法，
			// 书名本身够长才放宽，免得「斩仙缘」被判成「斩仙」。
			if runesA >= 4 && extra <= 2 && strings.HasPrefix(looseB, looseA) {
				return true
			}
		}
	}
	return false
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

	const separators = "·・|｜丨︱:：,，.。-_—–~～〜/\\()（）【】[]！!?？\"“”'‘’ \t"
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
