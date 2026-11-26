package strm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Target 是 .strm 解析出来的播放目标。
type Target struct {
	// Path 对本地文件是绝对路径，对远程是完整 URL。
	Path string
	// Remote 表示 Path 是 http(s) 地址，需要走代理而不是直接读文件。
	Remote bool
}

// Resolve 读取 .strm 文件并解析出真正的媒体地址。
//
// 规则：
//   - 跳过空行和以 # 开头的注释行
//   - 取第一行有效内容
//   - http:// 或 https:// 视为远程
//   - file:// 剥掉协议当本地路径
//   - 相对路径相对于 .strm 文件所在目录解析
//
// 每次调用都重新读文件，所以链接换了不用重新扫描。
func Resolve(strmPath string) (Target, error) {
	raw, err := os.ReadFile(strmPath)
	if err != nil {
		return Target{}, fmt.Errorf("read strm file: %w", err)
	}

	line, ok := firstMeaningfulLine(string(raw))
	if !ok {
		return Target{}, errors.New("strm file contains no target")
	}

	lower := strings.ToLower(line)
	switch {
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		return Target{Path: line, Remote: true}, nil

	case strings.HasPrefix(lower, "file://"):
		path := strings.TrimPrefix(line, line[:7]) // 保留原始大小写，只去掉协议前缀
		return Target{Path: filepath.Clean(path)}, nil
	}

	if filepath.IsAbs(line) {
		return Target{Path: filepath.Clean(line)}, nil
	}

	// 相对路径：相对 .strm 文件所在目录。
	base := filepath.Dir(strmPath)
	return Target{Path: filepath.Clean(filepath.Join(base, line))}, nil
}

func firstMeaningfulLine(content string) (string, bool) {
	// 去掉 Windows 风格的 BOM，否则第一行会带上不可见字符。
	content = strings.TrimPrefix(content, "\ufeff")

	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return line, true
	}
	return "", false
}
