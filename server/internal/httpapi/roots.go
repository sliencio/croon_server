package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// rootEntry 是界面下拉里的一项可选目录。
type rootEntry struct {
	Path     string `json:"path"`
	Source   string `json:"source"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
}

// accessibleRoots 返回管理员可以选作媒体源的目录。
//
// 飞牛（fnOS）在启动应用时会注入 TRIM_DATA_ACCESSIBLE_PATHS / TRIM_DATA_SHARE_PATHS，
// 只有这些目录对应用可读写；其它环境没有这个限制，退回到常见挂载点。
func accessibleRoots() []rootEntry {
	if roots := fnosRoots(); len(roots) > 0 {
		return roots
	}

	out := make([]rootEntry, 0, 8)
	for _, p := range startRoots() {
		out = append(out, rootEntry{Path: p, Source: "system", Readable: true, Writable: true})
	}
	return out
}

// fnosRoots 解析飞牛给的授权目录。两个变量都可能有，按出现顺序合并。
func fnosRoots() []rootEntry {
	seen := map[string]bool{}
	out := []rootEntry{}

	appendPaths := func(raw, source string) {
		for _, p := range splitRootPaths(raw) {
			if seen[p] {
				continue
			}
			seen[p] = true

			e := rootEntry{Path: p, Source: source}
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				e.Readable = true
				e.Writable = writableByOwner(info)
			}
			out = append(out, e)
		}
	}

	appendPaths(os.Getenv("TRIM_DATA_ACCESSIBLE_PATHS"), "fnos")
	appendPaths(os.Getenv("TRIM_DATA_SHARE_PATHS"), "fnos-share")
	return out
}

// splitRootPaths 按冒号切开，去掉空项与重复项。
// 飞牛用的是 POSIX 路径，所以冒号是安全的分隔符。
func splitRootPaths(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	out := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, p := range strings.Split(raw, ":") {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, filepath.Clean(p))
	}
	return out
}

func writableByOwner(info os.FileInfo) bool {
	// Windows 的权限位不可靠，直接当作可写。
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o200 != 0
}

// withinAuthorizedRoots 判断目录是否落在授权范围内。
// 没有授权列表（非飞牛环境）时不限制，返回 true。
func withinAuthorizedRoots(absPath string, roots []rootEntry) bool {
	if len(roots) == 0 {
		return true
	}

	target := filepath.Clean(absPath)
	for _, r := range roots {
		root := filepath.Clean(r.Path)
		if target == root || strings.HasPrefix(target, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// listRoots 给界面的目录下拉用：返回当前可选的根目录。
// 兼作权限说明——飞牛上只会出现被授权的目录。
func (s *Server) listRoots(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"roots": accessibleRoots()})
}
