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

## 音乐插件

适用类型为音乐的插件逐首接收查询。HTTP 和 WASM 使用同一套 JSON 字段：

```json
{"title":"潮汐之间","author":"林屿","content_type":"music","album":"潮汐之间","duration_ms":208000}
```

`author` 和 `album` 可为空，`duration_ms` 是可选的本地音轨时长。返回的 `title` 是歌曲名，`author` 是歌曲艺人。插件可返回来源的 `duration_ms`，用于校验歌曲版本。
可补充 `album`（专辑名）、`album_artist`（专辑艺人）、`album_id`（插件提供方的专辑 ID）、
`cover_url`（封面 URL）和 `lyrics`（纯文本或带时间戳的 LRC 文本）。
同一插件中的同一专辑应提供相同的 `album_id`。没有 ID 时，服务端使用专辑名和专辑艺人
归组。歌曲资料保存在音轨上，归组不会改变文件位置和音轨 ID。

对本地音频，服务端优先用 ffprobe 读取文件内嵌的曲名、歌手和专辑作为匹配线索。开启多源补全后，其他已启用的音乐插件可继续补齐缺失字段，并用同步歌词替换纯文本歌词。补充来源的封面须与已确认的专辑一致。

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
| `http_request(json_ptr, json_len) -> i64` | 接收 JSON 请求，返回 JSON 响应；0 表示失败 |
| `log(level, ptr, len)` | `0` debug / `1` info / `2` warn / `3` error |
| `config() -> i64` | 注册时填的配置 JSON |
| `last_error() -> i64` | 最近一次 host 调用的错误文本 |

所有返回的指针都指向服务端通过 `alloc` 分配、已经写好的内存。
字符串都是 UTF-8，长度是字节数，不是字符数。

### 结构化 HTTP 请求

`http_request` 的输入是 UTF-8 JSON，例如：

```json
{"method":"GET","url":"https://example.com/search?q=book","headers":{"Platform":"10","AppId":"50"},"timeout_ms":10000}
```

`method` 可省略，默认 `GET`，支持 `GET`、`HEAD`、`POST`、`PUT`、`PATCH`、`DELETE`、`OPTIONS`。`headers` 是字符串键值表；`body` 是 UTF-8 字符串，二进制请求体可用 `body_base64`，两者不能同时提供。`timeout_ms` 默认为 15000，上限 15000。`url` 必须是 HTTP(S)，不能包含用户名或密码。保留的连接控制请求头不能由插件设置。

成功时返回 UTF-8 JSON，包含 HTTP `status`、`headers`（每个头对应字符串数组），以及文本 `body` 或二进制 `body_base64`。非 2xx 状态也会作为响应返回，由插件自行判断。请求失败返回 0，可通过 `last_error` 读取错误；不会自动跟随重定向，插件可根据状态和响应头决定如何处理。请求体上限 1 MiB，响应体上限 4 MiB，请求头最多 32 个、合计 16 KiB。旧的 `http_get` 和 `http_post` 接口保持不变。
### 限制

- 单次刮削 30 秒，超时直接终止模块（`WithCloseOnContextDone`）
- 线性内存上限 256MiB
- 单次 HTTP 响应 / 插件返回值上限 4MiB
- 只允许 `http` / `https`，没有文件、环境变量、套接字等 WASI 能力
- 上传的 wasm 上限 32MiB

插件代码本身可信度等同于管理员：它能通过 `http_get` 访问内网地址，只应安装
自己信任的插件。

Go 示例见 `examples/wasm-plugin/`。
