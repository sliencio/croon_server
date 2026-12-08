//go:build !amd64

package officialplugin

// checkCPU 只对 x86_64 有意义：其它架构上的解包器本来就是按本机指令集编译的。
func checkCPU() error {
	return nil
}
