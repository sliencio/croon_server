//go:build amd64

package officialplugin

import (
	"errors"

	"golang.org/x/sys/cpu"
)

// checkCPU 在 dlopen 之前确认 CPU 能跑解包器。
//
// 解包器是 c-shared 库，里面有 AVX/AVX2 指令。在不支持的 CPU 上
// 加载会直接触发 SIGILL，而 SIGILL 发生在 cgo 调用里，Go 的
// recover 抓不到，整个进程会立刻退出——表现为应用启动几秒后就崩。
func checkCPU() error {
	if !cpu.X86.HasAVX || !cpu.X86.HasAVX2 {
		return errors.New("当前 CPU 不支持 AVX2，官方插件解包器无法在这台机器上加载")
	}
	return nil
}
