package httpapi

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"croon/server/internal/catalog"
	"croon/server/internal/plugin"
)

var (
	// 只取署名后的姓名，避免把逗号后的个人简介也存入资料。
	bookCredit      = regexp.MustCompile(`(?:^|[\n\r;；|｜丨，,。】（(])\s*【?(作者|原著|作家|演播者?|播讲者?|主播|播音|旁白(?:/[^：:\n】]{1,16})?|朗读者?)\s*(?:】[ \t]*[:：]?|[:：])[ \t]*([^\n\r，,。；;：:|｜丨【】《》（()）]+)`)
	bookTitleCredit = regexp.MustCompile(`^([\p{Han}a-zA-Z0-9·_]{2,16}?)(原著|演播|播讲|著|演播版|播讲版|单播(?:版本?)?|配音多播(?:版本?)?|领衔(?:多人|全明星|演播|配音|主演).*)$`)
	bookOriginal    = regexp.MustCompile(`(?:^|[\n|｜丨【（])\s*(?:原著\s*([\p{Han}]{2,10})|([\p{Han}]{2,10})原著)(?:[，,。；;|｜丨】）\s]|$)`)
	bookAuthorBio   = regexp.MustCompile(`【作者简介】\s*([\p{Han}]{2,10})[，,]`)
	bookVoiceGroup  = regexp.MustCompile(`(?:[-–—|｜丨︱])\s*([\p{Han}a-zA-Z0-9·_]{1,16}(?:\s*[&＆、+/]\s*[\p{Han}a-zA-Z0-9·_]{1,16})+)\s*[)）】]?$`)
	voiceSeparator  = regexp.MustCompile(`\s*[&＆、+/]\s*`)
)

// 先使用插件的明确字段，再从同一候选的标题和简介补缺。
// 本地书名只用来核对已有演播署名，不能把普通副标题或作者猜成演播。
func fillAudiobookCredits(work catalog.Work, c *plugin.Candidate) {
	if work.ContentType != catalog.ContentAudiobook {
		return
	}
	author, voice := strings.TrimSpace(c.Author), strings.TrimSpace(c.Narrator)
	if author != "" && voice != "" {
		return
	}
	source := c.Summary + "\n" + c.Title
	for _, m := range bookCredit.FindAllStringSubmatch(source, -1) {
		name := strings.TrimSpace(m[2])
		if name == "" || utf8.RuneCountInString(name) > 64 {
			continue
		}
		switch m[1] {
		case "作者", "作家", "原著":
			if author == "" {
				author = name
			}
		default:
			if voice == "" {
				voice = name
			}
		}
	}
	parts := strings.FieldsFunc(c.Title, func(r rune) bool { return strings.ContainsRune("|｜丨（()）【】", r) })
	// 第一段为作品名，其余部分才可能是“某某原著”“某某演播”。
	for i, part := range parts {
		if i == 0 {
			continue
		}
		m := bookTitleCredit.FindStringSubmatch(strings.TrimSpace(part))
		if m == nil {
			continue
		}
		if m[2] == "著" || m[2] == "原著" {
			if author == "" {
				author = m[1]
			}
		} else if voice == "" {
			voice = m[1]
		}
	}
	if author == "" {
		if m := bookOriginal.FindStringSubmatch(source); m != nil {
			author = m[1] + m[2]
		} else if m := bookAuthorBio.FindStringSubmatch(source); m != nil {
			author = m[1]
		}
	}
	if strings.TrimSpace(c.Narrator) == "" {
		for _, title := range []string{c.Title, work.Title} {
			m := bookVoiceGroup.FindStringSubmatch(strings.TrimSpace(title))
			if m == nil {
				continue
			}
			names := voiceSeparator.Split(m[1], -1)
			groupInCandidate := voice == "" && title == c.Title && strings.ContainsAny(m[1], "&＆、")
			if groupInCandidate || slices.Contains(names, voice) {
				voice = strings.Join(names, "、")
				break
			}
		}
	}
	c.Author, c.Narrator = author, voice
}
