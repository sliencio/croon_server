# WASM 刮削插件示例

一个能跑通的最小插件：不访问网络，`scrape` 固定返回一个候选。

## 构建

需要 Go 1.24+（wasip1 的 `c-shared` 是 reactor 模式，服务端会调用 `_initialize`）：

```sh
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
```

## 注册

```sh
curl -X POST http://localhost:4966/plugins/wasm \
  -H "Authorization: Bearer $TOKEN" \
  -F name=example \
  -F config='{"base_url":"https://example.com"}' \
  -F file=@plugin.wasm
```

注册时服务端会编译一遍并检查导出：`memory`、`alloc(size)->ptr`、`scrape(ptr,len)->i64`。

## 写真实插件

`scrape` 收到的是 `{"title":"...","author":"..."}`，需要返回
`{"candidates":[...]}`。抓站用服务端提供的 host 函数，插件本身没有网络能力：

```go
//go:wasmimport croon http_get
func httpGet(ptr, size uint32) uint64
```

返回值同样是 `(ptr<<32 | len)`，0 表示失败，错误文本用 `croon.last_error()` 取。
注册时的配置用 `croon.config()` 读取。完整 ABI 见 `server/internal/plugin/README.md`。
