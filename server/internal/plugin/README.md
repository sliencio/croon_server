# 刮削插件

服务端支持两种插件，刮削时并发询问所有启用的插件，结果合并后交给用户挑选：

| 类型 | 运行方式 | 协议 |
| --- | --- | --- |
| `http` | 独立进程 / 容器（sidecar） | 服务端 `POST {base_url}/scrape` |
| `wasm` | 进程内 wazero 沙箱 | 调用插件导出的 `scrape` |

注册后都可以用 `PATCH /plugins/{id}` 改配置或停用。

## HTTP 插件

```http
POST /plugins
Content-Type: application/json

{"name":"xxx","base_url":"http://127.0.0.1:9000","token":"可选"}
```

插件实现 `POST /scrape`，请求 `{"title","author"}`，响应：

```json
{"candidates":[{"title":"...","author":"...","narrator":"...","summary":"...","cover_url":"..."}]}
```

## WASM 插件

WASM 插件是单个 `.wasm` 文件，在服务端进程内执行。模块必须是 **reactor** 模式：

- Go：`GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared`
- TinyGo：`tinygo build -target=wasip1 -buildmode=c-shared`
- Rust：`cargo build --target wasm32-wasip1`（`cdylib`）

服务端实例化后会调用可选的 `_initialize`，再调用 `scrape`。不要用 `_start`
的命令模块（Go 的普通 `wasm` 构建），那种模块会跑完 `main` 就退出。

注册：

```http
POST /plugins/wasm
Content-Type: multipart/form-data

name=example
config={"base_url":"https://example.com"}
file=@plugin.wasm
```

升级二进制：`PUT /plugins/{id}/wasm`，请求体直接是 wasm 字节。
注册和升级时都会先编译并检查导出签名，不合格直接 400 `invalid_wasm`。

### 导出（插件提供）

| 导出 | 签名 | 说明 |
| --- | --- | --- |
| `memory` | — | 线性内存，必须导出 |
| `alloc` | `(size i32) -> ptr i32` | 分配 `size` 字节；也接受 `malloc` |
| `scrape` | `(ptr i32, len i32) -> i64` | 处理查询，返回结果 |
| `_initialize` | `() -> ()` | 可选，reactor 初始化 |

`scrape` 的入参是 UTF-8 的 `{"title","author"}`，返回值是打包的
`(ptr << 32) | len`，指向 `{"candidates":[...]}`。返回 0 视为失败。

### 导入（服务端提供，模块名 `croon`）

| 函数 | 说明 |
| --- | --- |
| `http_get(url_ptr, url_len) -> i64` | GET，返回 `(ptr<<32)|len`，0 表示失败 |
| `http_post(url_ptr, url_len, body_ptr, body_len, ctype_ptr, ctype_len) -> i64` | POST |
| `log(level, ptr, len)` | `0` debug / `1` info / `2` warn / `3` error |
| `config() -> i64` | 注册时填的配置 JSON |
| `last_error() -> i64` | 最近一次 host 调用的错误文本 |

所有返回的指针都指向服务端通过 `alloc` 分配、已经写好的内存。
字符串都是 UTF-8，长度是字节数，不是字符数。

### 限制

- 单次刮削 30 秒，超时直接终止模块（`WithCloseOnContextDone`）
- 线性内存上限 256MiB
- 单次 HTTP 响应 / 插件返回值上限 4MiB
- 只允许 `http` / `https`，没有文件、环境变量、套接字等 WASI 能力
- 上传的 wasm 上限 32MiB

插件代码本身可信度等同于管理员：它能通过 `http_get` 访问内网地址，只应安装
自己信任的插件。

Go 示例见 `examples/wasm-plugin/`。
