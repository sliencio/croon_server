// 最小的 WASM 刮削插件：不联网，固定返回一个候选。
// 用来确认 ABI 和构建方式，实际插件在 scrape 里调 croon.http_get 抓站点即可。
package main

import "unsafe"

// arena 是给服务端写查询 JSON 的缓冲区。这里用一个固定数组，
// 真实插件可以直接复用；够放 title/author 就行。
var arena [64 << 10]byte

//go:wasmexport alloc
func alloc(size uint32) uint32 {
	if size > uint32(len(arena)) {
		return 0
	}
	return uint32(uintptr(unsafe.Pointer(&arena[0])))
}

const result = `{"candidates":[{"title":"真实 wasm 插件","author":"测试作者"}]}`

//go:wasmexport scrape
func scrape(ptr, size uint32) uint64 {
	p := unsafe.StringData(result)
	return uint64(uint32(uintptr(unsafe.Pointer(p))))<<32 | uint64(len(result))
}

func main() {}
