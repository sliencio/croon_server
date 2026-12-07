# 沐声服务端（croon_server / server）

自托管有声书与音乐服务端，为沐声（Croon）客户端提供媒体库、播放进度与账号服务。Go + SQLite，单二进制，静态前端内嵌。

内置网页按浏览器首选语言的顺序选择界面文字，无需位置权限。支持中文（简体和繁体）、英语、西班牙语、印地语、阿拉伯语、法语、葡萄牙语、俄语、日语和德语。没有匹配的语言时使用英语。API 根据 `Accept-Language` 翻译常见错误文案，保留原有 HTTP 状态和错误码。

客户端可在 `POST /session` 请求中加入 `remember: true` 来取得设备令牌。设备令牌仅用于 `POST /session/restore` 和 `POST /session/revoke` 的 JSON 请求体，不用于访问媒体或其他 API。修改账号密码或删除账号会撤销该账号的所有设备令牌。

有声书媒体源扫描完毕后会将未归组的作品按书名归入系列。现有归组保持原样。客户端可通过 `/collections` 读取这些系列，并用 `/works/{id}/tracks?limit=60&offset=0` 分页读取章节。传入 `content_type=music` 时，`/recent` 按歌曲返回收听历史。

客户端保存播放进度时可附带 `platform` 和 `device_name`。服务端将它们与这条播放记录一起保存，有声书和音乐的历史均从 `position` 返回这两个可选字段。浏览器可根据请求识别平台，旧记录没有设备信息时留空。

## 快速开始

服务端不自带任何刮削插件。管理员可以在「刮削插件」上传自定义 `.wasm`，也可以上传已签名的官方 `.croonplugin`。「刮削插件」支持停用、删除和替换 WASM，已有插件及其设置在升级后保留。

使用支持官方插件的 Croon Server 发行包时，解包组件随服务端一起安装。管理员从[刮削器下载页](https://github.com/sliencio/croon_scraper_releases/releases)下载所需的 `.croonplugin`，再到「刮削插件」上传。自定义插件可以直接上传 `.wasm`。

自行构建服务端时，Linux 需要用 `CGO_ENABLED=1` 构建才能加载官方解包器。发行构建将动态库放在服务端可执行文件旁，也可通过 `CROON_PLUGIN_UNPACKER` 指定路径。自定义 `.wasm` 可继续用于纯 Go 构建。正式发行构建通过仓库变量 `CROON_UNPACKER_REPO` 和 `CROON_UNPACKER_TAG` 从公开 Release 下载解包器；不配置时产物不含官方插件支持。

### 本地（Windows / macOS）

日常调试不需要打包，也不用动版本号——`version` 默认为 `dev`，只有正式打包时才注入。

```powershell
# Windows，仓库根目录执行
powershell -ExecutionPolicy Bypass -File scripts/dev.ps1
powershell -ExecutionPolicy Bypass -File scripts/dev.ps1 -Port 5000
```

```bash
# macOS / Linux
./scripts/dev.sh
CROON_PORT=5000 ./scripts/dev.sh
```

打开 <http://127.0.0.1:4966>，默认管理员 `croon / croon123`。**登录后立刻改密码。**

数据存在仓库根的 `data/`（已在 `.gitignore` 里），JWT 密钥首次启动生成后复用，重启不会掉登录。
`--no-build` / `-NoBuild` 跳过编译直接启动上次的产物，改完代码去掉即可。
时长探测和转码需要 `ffmpeg`、`ffprobe` 在 PATH 里（macOS 可 `brew install ffmpeg`）；没有也能跑，只是时长为 0、不能转码。

也可以不分平台地直接跑：

```bash
cd server
go run ./cmd/reader
```

### Docker

```bash
docker compose up -d --build
```

### 二进制 + systemd

```bash
cd server && make linux-amd64        # 或 linux-arm64
sudo ../deploy/install.sh bin/croon-server-linux-amd64
```

### 在 Windows 上打飞牛 x86_64 安装包

在服务器仓库根目录双击 `scripts\build_fnos_x86.bat`，或在命令行指定版本：

```bat
scripts\build_fnos_x86.bat 0.1.20
```

省略版本时，脚本取当前提交可达的最新正式标签，将补丁版本加一。产物为 `dist/croon-server_<版本>_x86_64.fpk`，可在飞牛应用中心手动安装。

脚本使用 Windows 原生工具交叉编译 Linux x86_64 服务端，无需 WSL 或 Docker。首次运行会缓存官方 fnpack 和 Release 中的 Linux ffprobe。Go 版本过旧时会下载符合 `server/go.mod` 要求的 Windows SDK，也可用 `CROON_GO` 指定自己的 `go.exe`。下载 Release 资产时使用 GitHub 登录凭据，也可通过环境变量 `GH_TOKEN` 提供令牌。

### OpenWrt

正式版本的 GitHub Release 包含 `x86_64` 和 `aarch64_generic` 的 OpenWrt 安装包。24.10 选择 `.ipk`，25.12 选择 `.apk`。ARM64 设备请确认包架构是 `aarch64_generic`。在 Actions 中手动运行「OpenWrt」可下载测试产物。

```sh
# OpenWrt 24.10
opkg install /tmp/croon-server_<版本>_openwrt-24.10_<架构>.ipk

# OpenWrt 25.12
apk add --allow-untrusted /tmp/croon-server_<版本>_openwrt-25.12_<架构>.apk
```

安装包通过 `procd` 以 `croon` 用户运行，默认只监听路由器本机的 `127.0.0.1:4966`。可从电脑用 `ssh -L 4966:127.0.0.1:4966 root@路由器地址` 打开网页，先修改默认管理员密码，再在 `/etc/config/croon` 把 `listen` 改成路由器的局域网地址和端口。改配置后运行 `/etc/init.d/croon restart`。

默认数据目录为 `/srv/croon`。长期使用可把 `data_dir` 改为已挂载的外置盘子目录，并让 `croon` 用户有写权限。媒体目录至少需要读取权限。裁剪版固件若没有系统 CA 证书，使用 HTTPS 音源和刮削器前请安装 `ca-bundle`。需要时长探测或转码时，按固件架构安装 `ffprobe` 或 `ffmpeg`，再到「设置 → 运维 → 开发者测试」验证。日志可用 `logread -e croon` 查看。

## 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `CROON_ADDR` | `0.0.0.0:4966` | 监听地址 |
| `CROON_DATA_DIR` | `./data` | 数据库、封面、转码缓存 |
| `CROON_JWT_SECRET` | 随机生成 | 不配则每次启动随机，重启后登录全失效 |
| `CROON_SCAN_WORKERS` | `4` | 扫描并发探测数 |
| `CROON_ALLOW_SIGNUP` | `0` | `1` 允许自助注册 |
| `CROON_GATEWAY_PREFIX` | 空 | fnOS 网关前缀（如 `/app/croon-server`）；非空时服务端先剥掉再路由，并给页面注入 `<base>` |
| `CROON_FFMPEG` | 自动查找 | 转码用的 ffmpeg，发布包**不再内置** |
| `CROON_FFPROBE` | 自动查找 | 时长探测用的 ffprobe，发布包内置 |
| `CROON_LOG_LEVEL` | `info` | 服务端记录级别，排查分段读取等细节时可在启动前设为 `debug` |

外部工具（`ffmpeg` / `ffprobe`）的查找顺序：

1. 环境变量 `CROON_FFMPEG` / `CROON_FFPROBE`
2. 可执行文件旁的 `bin/`（发布包把 ffprobe 放在这里）
3. 可执行文件同目录
4. `PATH`

找不到 ffprobe 时扫描照常进行，只是时长显示为 0；找不到 ffmpeg 时转码与 HLS
不可用，启动日志会给出提示。`.fpk` 只带 ffprobe，ffmpeg 请装到系统上
（飞牛等 NAS 一般已自带）。

管理员可在「设置 → 运维 → 日志」查看或导出最近 2,000 条内存日志，按系统日志或插件日志分开清空。清空操作只影响网页所读的缓冲，服务进程已写到标准输出的日志由宿主保存。播放日志包含音轨编号、音源类型、HTTP 状态和错误码，并在 `debug` 级别记录更细的分段读取。

「设置 → 运维 → 开发者测试」可以检查数据库、数据目录写权限、FFmpeg 和 FFprobe。转码测试走正式的 AAC 转码参数，将一秒内置样音转为可试听的 AAC，测试文件随请求清理。测试通过说明服务端的基础转码链路可用，具体音轨的可读性及 WebDAV 转码支持仍取决于音源。

## 功能

- **媒体源**：本地目录 + WebDAV（Alist/PikPak 类）+ `.strm` 指针文件，多源，扫描幂等
- **书架 / 搜索 / 收藏 / 书单 / 最近收听**
- **播放**：HTTP Range 直出；浏览器放不了的格式自动转码（整段 AAC 或 HLS）
- **进度**：revision 乐观并发，多设备不互相覆盖，SSE 实时推送
- **整理**：标签、系列、书签、已读标记、元数据编辑、封面上传
- **扫描刮削**：插件以独立进程登记，服务端并发询问，结果供用户挑选应用
- **Webhook**：事件异步投递，支持 HMAC 签名
- **运维**：备份下载、`-restore` 恢复、统计面板
- **多用户**：admin / user 两级，可开关注册

## 接口

除公开接口外都要 `Authorization: Bearer <token>`。
长连接（`/tracks/{id}/audio`、`/events`、`/tracks/{id}/transcode`、HLS）额外接受 `?token=`。

### 公开

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/healthz` | 健康检查 |
| POST | `/session` | 登录 |
| POST | `/signup` | 注册（需开启） |

### 账号

| 方法 | 路径 | 权限 |
|---|---|---|
| GET / PATCH | `/me` | 用户 |
| GET / POST | `/members` | 管理员 |
| PATCH / DELETE | `/members/{id}` | 管理员（PATCH 本人也可） |

### 媒体源

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/library/sources` | 用户 | |
| POST | `/library/sources` | 管理员 | 本地：`{title, kind:"local", root_path, content_type?, layout?}`<br>远程：`{title, kind:"webdav", url, username, password, content_type?, layout?}` |
| PATCH | `/library/sources/{id}` | 管理员 | 改标题/路径/分组/启用/内容类型 |
| DELETE | `/library/sources/{id}` | 管理员 | 级联删作品 |
| POST | `/library/sources/{id}/scan` | 管理员 | 返回 `{works, tracks}` |

WebDAV 口令用 AES-GCM 加密后入库，密钥在数据目录的 `secret.key`。

#### 内容类型

媒体源的 `content_type` 是 `audiobook`（默认）或 `music`，扫描时写到作品上，
之后可用 `?content_type=` 在作品、收藏、最近收听、历史汇总和系列作品里筛选；
`/stats` 会额外返回 `audiobook_works`、`music_albums`、`music_tracks`、`audiobook_tracks`。

- 有声书沿用原来的分组规则（`layout` 默认 `book`）。
- 音乐约定 **目录 = 专辑（作品）、文件 = 歌曲（音轨）**，`layout` 固定为 `dir`，
  歌手复用 `works.author`；旧数据在迁移时全部按有声书回填。
- 改源的类型会级联改它下面所有作品（单独改过的作品也会被覆盖）；
  单部作品的类型可以用 `PATCH /works/{id}` 的 `content_type` 改。

### `.strm` 指针文件

媒体目录里放 `01.strm`，内容写目标地址即可，扫描时会当成一个音轨：

```
https://cdn.example.com/audio/01.mp3
```

- 跳过空行和 `#` 开头的注释行，取第一行有效内容
- `http(s)://` 走服务端代理（保住 Range，拖进度可用）
- `file://` 或本地路径直接读；相对路径相对 `.strm` 所在目录解析
- **每次播放都重新读文件**，所以链接过期了直接改 `.strm` 内容，不用重新扫描
- 扫描时不探测时长（避免为了读时长去连外网），显示为 0

转码也支持 `.strm`：指向本地文件或 http 地址都能直接交给 ffmpeg。

### 作品

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/works` | 用户 | `?q=&content_type=&limit=&offset=`，搜索覆盖标题/作者/演播者/标签 |
| GET | `/works/{id}` | 用户 | 详情 + 标签 + 收藏状态 + 进度 |
| PATCH | `/works/{id}` | 管理员 | 改元数据（含 `content_type`） |
| GET | `/works/{id}/tracks` | 用户 | |
| GET / POST | `/works/{id}/cover` | 用户 / 管理员 | 封面 |

### 音乐浏览

专辑就是 `content_type=music` 的作品（`GET /works?content_type=music`）；
以下两个接口提供歌手聚合和歌曲平铺视图，均受 `allowed_sources` 权限约束。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/music/artists` | `?q=&limit=&offset=`，按 `works.author` 聚合，返回专辑数 / 歌曲数 / 总时长 |
| GET | `/music/songs` | `?q=&artist=&album_id=&limit=&offset=`，返回歌曲及其专辑、歌手、封面 |

- 歌手为空的作品归到 `name: ""` 下，由客户端决定怎么显示（「未知歌手」）。
- 歌曲按专辑名、`ordinal` 排序；封面是专辑级的 `cover_path`。
- `q` 同时匹配歌曲名、专辑名和歌手。

### 播放

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/tracks/{id}/audio` | 原文件，支持 Range；WebDAV 源自动代理 |
| GET | `/tracks/{id}/transcode` | 整段转 AAC（通用，所有浏览器） |
| GET | `/tracks/{id}/hls/playlist.m3u8` | HLS 播放列表（Safari 原生） |
| GET | `/tracks/{id}/hls/{segment}` | HLS 分片 |
| GET / PUT | `/works/{id}/position` | 进度读写 |
| GET | `/events` | SSE 进度推送 |

### 个人列表

| 方法 | 路径 |
|---|---|
| GET | `/favorites` |
| PUT / DELETE | `/favorites/{workId}` |
| GET / DELETE | `/recent` |
| GET / POST | `/playlists` |
| GET / PATCH / DELETE | `/playlists/{id}` |
| PUT / DELETE | `/playlists/{id}/items/{workId}` |
| PUT / DELETE | `/playlists/{id}/tracks/{trackId}` |
| PUT | `/playlists/{id}/tracks/order` |
| GET / POST | `/works/{id}/bookmarks` |
| DELETE | `/bookmarks/{id}` |
| GET | `/works/{id}/read-marks` |
| PUT / DELETE | `/works/{id}/read-marks/{trackId}` |

书单和歌单是两种列表，由 `content_type` 区分：

- 书单（`audiobook`，默认）：条目是作品，用 `/items/{workId}`；读取时返回 `works`。
- 歌单（`music`）：条目是音轨，用 `/tracks/{trackId}`；读取时返回 `songs`，
  重排用 `/tracks/order`（body：`{track_ids: [...]}`）。
- `GET /playlists?content_type=music` 可按类型筛选。
- 往歌单加作品、往书单加音轨、往歌单加有声书音轨都会返回 400。
- 两种列表都受 `allowed_sources` 权限过滤。

### 分类

| 方法 | 路径 | 权限 |
|---|---|---|
| GET | `/labels`、`/collections` | 用户 |
| POST | `/labels`、`/collections` | 管理员 |
| DELETE | `/labels/{id}`、`/collections/{id}` | 管理员 |
| PATCH | `/collections/{id}` | 管理员 |
| GET / PUT | `/works/{id}/labels` | 用户 / 管理员 |

### 插件与刮削

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET / POST | `/plugins` | 管理员 | 登记插件 |
| DELETE | `/plugins/{id}` | 管理员 | |
| POST | `/works/{id}/scrape` | 管理员 | 并发询问所有插件 |
| POST | `/works/{id}/scrape/apply` | 管理员 | 应用选中的字段 |

插件协议：服务端 `POST {base_url}/scrape`，body `{"title","author"}`，
响应 `{"candidates":[{title,author,narrator,summary,cover_url}]}`。插件是独立进程，实现随意。

### Webhook

| 方法 | 路径 | 权限 |
|---|---|---|
| GET / POST | `/webhooks` | 管理员 |
| DELETE | `/webhooks/{id}` | 管理员 |
| POST | `/webhooks/{id}/test` | 管理员 |

事件：`library.scanned`、`member.created`、`work.updated`、`test`。
配了 `secret` 时，请求头带 `X-Croon-Signature: sha256=<hmac>`。

### 运维

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/stats` | 统计 |
| GET | `/admin/backup` | 下载 tar.gz |
| GET | `/` | 内嵌界面 |

恢复：

```bash
systemctl stop croon-server
croon-server -restore backup.tar.gz     # 读 CROON_DATA_DIR
systemctl start croon-server
```

## 进度的并发语义

`PUT /works/{id}/position` 是乐观并发：请求带客户端已知的 `revision`，服务端只接受
`revision >= 已存值`，成功后悔增 1；落后的写入返回 `409` 并带 `current`。
两台设备同时听同一本书时，慢的那台不会把快的冲掉。

## 目录结构

```
server/
├── cmd/reader/           进程入口
├── internal/
│   ├── auth/             bcrypt + JWT
│   ├── account/          账号与角色
│   ├── catalog/          源/作品/音轨/进度/收藏/书签/标签/系列/书单/插件
│   ├── scanner/          本地与 WebDAV 扫描
│   ├── dav/              WebDAV 客户端与凭据封装
│   ├── vault/            AES-GCM 凭据加密
│   ├── hls/              HLS 与会话管理、整段转码
│   ├── plugin/           插件协议客户端
│   ├── webhook/          事件派发
│   ├── backup/           tar.gz 打包与安全解包
│   ├── events/           SSE 广播
│   ├── httpapi/          路由、中间件、handler、内嵌 web/
│   ├── config/           环境变量
│   └── store/            SQLite + 内嵌迁移
├── Dockerfile
└── Makefile
```

## 测试

```bash
go test ./...
```

端到端：建临时目录、真扫描、真 HTTP 请求。覆盖权限、分组、幂等、Range 206、
进度冲突、收藏、书签、标签搜索、成员约束、注册开关、WebDAV 凭据加密。

## 部署注意

- **不要给音频流设 `WriteTimeout`**，长连接会被掐断。
- SQLite 开 WAL：读并发、写串行，不支持多实例共享同一库。
- 生产必须设 `CROON_JWT_SECRET`。留空也能启动，但每次重启都会随机生成，
  所有登录失效；占位值 `change_me_in_production` 会被直接拒绝启动。
- `secret.key` 丢失后，已存的 WebDAV 口令无法解密，需要重新填。
- 转码缓存放在 `data/transcode` 和 `data/hls`，备份时自动跳过；可以随时清空。

## 许可证

MIT，见 [LICENSE](LICENSE)。发行包里附带的 ffmpeg / ffprobe / OpenSSL
适用各自许可证，详见 [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md)。

## 尚未实现

- 多架构镜像的 CI 流水线（`make docker` 手动 buildx 可用）
- 移动端客户端（另行开发）
- 元数据字段级的差异对比（现在是按字段覆盖）
