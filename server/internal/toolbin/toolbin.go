// Package toolbin 决定外部工具（ffmpeg / ffprobe）从哪里来。
//
// 发布包只自带 ffprobe，放在可执行文件旁边的 bin/ 里；
// 转码用的 ffmpeg 由系统提供（NAS 上通常已经装了）。
// 两者的查找顺序一致：
//
//  1. 环境变量覆盖（CROON_FFMPEG / CROON_FFPROBE）
//  2. 可执行文件旁的 bin/<name>
//  3. 可执行文件同目录的 <name>
//  4. PATH
//
// 都没找到时返回裸名字，由调用方决定怎么降级。
package toolbin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Version 返回 FFmpeg 系工具的首行版本信息。
func Version(ctx context.Context, path string) (string, error) {
	output, err := exec.CommandContext(ctx, path, "-version").Output()
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(output), "\n")
	line, _, _ = strings.Cut(line, " Copyright")
	return strings.TrimSpace(line), nil
}

// Resolve 返回工具的路径，以及这个路径是否确实存在。
func Resolve(envVar, name string) (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	return resolve(filepath.Dir(exe), envVar, name)
}

// resolve 把可执行文件目录抽出来，便于测试。
func resolve(exeDir, envVar, name string) (string, bool) {
	if envVar != "" {
		if v := os.Getenv(envVar); v != "" {
			// 只有路径真的能用才采纳覆盖值。写错时继续往下找，
			// 避免 ffmpegOK 被误判成 true，把错误推迟到转码时才暴露。
			if isRunnable(v) {
				return v, true
			}
		}
	}

	if exeDir != "" && exeDir != "." {
		candidates := []string{
			filepath.Join(exeDir, "bin", name),
			filepath.Join(exeDir, name),
		}
		if runtime.GOOS == "windows" {
			candidates = append(candidates,
				filepath.Join(exeDir, "bin", name+".exe"),
				filepath.Join(exeDir, name+".exe"),
			)
		}
		for _, cand := range candidates {
			if isRunnable(cand) {
				return cand, true
			}
		}
	}

	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	return name, false
}

func isRunnable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	// Windows 不看执行位；其它平台要求可执行，避免把同名的数据文件当成工具。
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return false
	}
	return true
}
