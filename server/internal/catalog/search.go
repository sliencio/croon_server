package catalog

import (
	"database/sql/driver"
	"strings"
	"sync"

	"github.com/mozillazg/go-pinyin"
	"modernc.org/sqlite"
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("croon_pinyin", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, _ := args[0].(string)
		key, _ := args[1].(string)
		return pinyinMatch(text, key), nil
	})
}

// 保留原有 LIKE 语义，仅在输入拼音时增加匹配，计数和分页共用同一条件。
func searchFields(args *[]any, q string, fields ...string) string {
	key := strings.Join(strings.Fields(strings.ToLower(q)), "")
	usePinyin := len(key) >= 2 && len(key) <= 128 && strings.IndexFunc(key, func(r rune) bool { return r < 'a' || r > 'z' }) < 0
	var clauses []string
	for _, field := range fields {
		clauses = append(clauses, field+" LIKE ?")
		*args = append(*args, "%"+q+"%")
		if usePinyin {
			clauses = append(clauses, "croon_pinyin("+field+", ?)")
			*args = append(*args, key)
		}
	}
	return "(" + strings.Join(clauses, " OR ") + ")"
}

// 只按单字缓存读音，避免缓存整座媒体库的标题。
var syllables sync.Map

func pinyinMatch(text, key string) bool {
	var full, short strings.Builder
	for _, r := range text {
		if r < '一' || r > '鿿' {
			continue
		}
		value, ok := syllables.Load(r)
		if !ok {
			parts := pinyin.SinglePinyin(r, pinyin.NewArgs())
			if len(parts) == 0 {
				continue
			}
			value = parts[0]
			syllables.Store(r, value)
		}
		part := value.(string)
		full.WriteString(part)
		short.WriteByte(part[0])
	}
	f, s := full.String(), short.String()
	if strings.Contains(f, key) || strings.Contains(s, key) {
		return true
	}
	// 短码只对整个首字母串容错，避免两三个字母命中过多无关条目。
	if len(key) >= 3 && len(s) >= 3 && oneEdit(s, key) {
		return true
	}
	if len(key) < 5 {
		return false
	}
	for i := 0; i+len(key)-1 <= len(f); i++ {
		for n := len(key) - 1; n <= len(key)+1 && i+n <= len(f); n++ {
			if oneEdit(f[i:i+n], key) {
				return true
			}
		}
	}
	return false
}

// 允许一次增删、替换或相邻字母颠倒。
func oneEdit(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	for i := 0; i < len(a); i++ {
		if a[i] == b[i] {
			continue
		}
		if len(a) < len(b) {
			return a[i:] == b[i+1:]
		}
		return a[i+1:] == b[i+1:] || (i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && a[i+2:] == b[i+2:])
	}
	return true
}
