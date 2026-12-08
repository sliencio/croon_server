//go:build amd64

package officialplugin

// checkCPU 返回 nil；解包器现在是纯 C 编译（-march=x86-64），无 AVX 指令，
// 任何 x86-64 CPU（包括 Celeron J4125 等无 AVX 的 NAS 处理器）均可加载。
func checkCPU() error { return nil }
