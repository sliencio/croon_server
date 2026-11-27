// Package wasmtest 构造极小的 wasm 模块，只给测试用。
//
// 模块不依赖任何工具链，手工编码 wasm 二进制：
//   - Static        scrape 返回固定的 JSON（存在 data 段里）
//   - NoScrape      只有 alloc/memory，没有 scrape（测校验）
//   - InfiniteLoop  scrape 死循环（测超时终止）
package wasmtest

const (
	i32 = 0x7F
	i64 = 0x7E
)

// Static 返回一个导出 memory/alloc/scrape 的模块，
// scrape 忽略入参，直接返回存放在内存偏移 0 的 payload。
func Static(payload string) []byte {
	data := []byte(payload)
	return build(i64Const(int64(len(data))), true, data)
}

// NoScrape 返回一个缺少 scrape 导出的模块。
func NoScrape() []byte {
	return build(nil, false, nil)
}

// InfiniteLoop 返回一个 scrape 永不返回的模块。
func InfiniteLoop() []byte {
	// loop; br 0; end; unreachable
	return build([]byte{0x03, 0x40, 0x0C, 0x00, 0x0B, 0x00}, true, nil)
}

func build(scrapeInstr []byte, includeScrape bool, data []byte) []byte {
	types := vec(
		functype([]byte{i32, i32}, []byte{i64}), // 0: scrape
		functype([]byte{i32}, []byte{i32}),      // 1: alloc
	)

	var funcs [][]byte
	if includeScrape {
		funcs = append(funcs, uleb(0))
	}
	funcs = append(funcs, uleb(1))

	var exports [][]byte
	exports = append(exports, exportEntry("memory", 0x02, 0))
	next := uint32(0)
	if includeScrape {
		exports = append(exports, exportEntry("scrape", 0x00, 0))
		next = 1
	}
	exports = append(exports, exportEntry("alloc", 0x00, next))

	var bodies [][]byte
	if includeScrape {
		bodies = append(bodies, codeBody(scrapeInstr))
	}
	// alloc 永远返回固定的 4096，够放查询 JSON。
	bodies = append(bodies, codeBody(i32Const(4096)))

	out := []byte{0x00, 0x61, 0x73, 0x6D, 0x01, 0x00, 0x00, 0x00}
	out = append(out, section(1, types)...)
	out = append(out, section(3, vec(funcs...))...)
	out = append(out, section(5, vec([]byte{0x00, 0x01}))...) // 1 页内存，无上限
	out = append(out, section(7, vec(exports...))...)
	out = append(out, section(10, vec(bodies...))...)

	if len(data) > 0 {
		seg := []byte{0x00, 0x41, 0x00, 0x0B} // flags 0, i32.const 0, end
		seg = append(seg, uleb(uint32(len(data)))...)
		seg = append(seg, data...)
		out = append(out, section(11, vec(seg))...)
	}
	return out
}

func functype(params, results []byte) []byte {
	out := []byte{0x60}
	out = append(out, uleb(uint32(len(params)))...)
	out = append(out, params...)
	out = append(out, uleb(uint32(len(results)))...)
	return append(out, results...)
}

func exportEntry(name string, kind byte, idx uint32) []byte {
	out := append(uleb(uint32(len(name))), name...)
	out = append(out, kind)
	return append(out, uleb(idx)...)
}

func codeBody(instr []byte) []byte {
	expr := make([]byte, 0, len(instr)+2)
	expr = append(expr, 0x00) // 无局部变量
	expr = append(expr, instr...)
	expr = append(expr, 0x0B) // end

	out := uleb(uint32(len(expr)))
	return append(out, expr...)
}

func i32Const(n int32) []byte {
	return append([]byte{0x41}, sleb(int64(n))...)
}

func i64Const(n int64) []byte {
	return append([]byte{0x42}, sleb(n)...)
}

func section(id byte, payload []byte) []byte {
	out := []byte{id}
	out = append(out, uleb(uint32(len(payload)))...)
	return append(out, payload...)
}

func vec(items ...[]byte) []byte {
	out := uleb(uint32(len(items)))
	for _, item := range items {
		out = append(out, item...)
	}
	return out
}

func uleb(n uint32) []byte {
	var out []byte
	for {
		b := byte(n & 0x7F)
		n >>= 7
		if n != 0 {
			b |= 0x80
		}
		out = append(out, b)
		if n == 0 {
			return out
		}
	}
}

func sleb(n int64) []byte {
	var out []byte
	for {
		b := byte(n & 0x7F)
		n >>= 7
		sign := b&0x40 != 0
		done := (n == 0 && !sign) || (n == -1 && sign)
		if !done {
			b |= 0x80
		}
		out = append(out, b)
		if done {
			return out
		}
	}
}

// HTTPRequest 返回一个调用宿主结构化 HTTP 接口的测试模块。
func HTTPRequest(request string) []byte {
	data := []byte(request)
	types := vec(functype([]byte{i32, i32}, []byte{i64}), functype([]byte{i32}, []byte{i32}))
	field := func(s string) []byte { return append(uleb(uint32(len(s))), []byte(s)...) }
	imported := append(field("croon"), field("http_request")...)
	imported = append(imported, 0x00, 0x00)
	functions := vec(uleb(0), uleb(1))
	exports := vec(exportEntry("memory", 0x02, 0), exportEntry("scrape", 0x00, 1), exportEntry("alloc", 0x00, 2))
	instructions := append(i32Const(0), i32Const(int32(len(data)))...)
	instructions = append(instructions, 0x10, 0x00)
	code := vec(codeBody(instructions), codeBody(i32Const(4096)))
	segment := []byte{0x00, 0x41, 0x00, 0x0b}
	segment = append(segment, uleb(uint32(len(data)))...)
	segment = append(segment, data...)
	out := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	out = append(out, section(1, types)...)
	out = append(out, section(2, vec(imported))...)
	out = append(out, section(3, functions)...)
	out = append(out, section(5, vec([]byte{0x00, 0x01}))...)
	out = append(out, section(7, exports)...)
	out = append(out, section(10, code)...)
	return append(out, section(11, vec(segment))...)
}
