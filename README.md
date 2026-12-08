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

官方插件解包器要加载原生共享库，服务端必须带 cgo 编译，所以脚本把编译这一步交给 WSL，默认用名为 `croon-build` 的发行版（`-WslDistro` 可改）。WSL 里需要 gcc 和一个 Go SDK，没有合适的 Go 时脚本会自动下载官方 Linux SDK 并校验。

WSL 发行版的 libc 版本要**低于**目标系统：飞牛是 Debian 12（glibc 2.36），用 Ubuntu 24.04（glibc 2.39）编出来的二进制会因为符号版本过高而启动失败，新版工具链还会带上 x86-64-v3 要求。Ubuntu 22.04 是合适的基线。

没有 WSL 时加 `-NoWsl` 仍可打包，走 Windows 原生交叉编译，产物能启动但装不了官方刮削插件。

首次运行会缓存官方 fnpack 和 Release 中的 Linux ffprobe。Go 版本过旧时会下载符合 `server/go.mod` 要求的 Windows SDK，也可用 `CROON_GO`（Windows 侧）和 `CROON_WSL_GO`（WSL 侧）指定自己的 Go。下载 Release 资产时使用 GitHub 登录凭据，也可通过环境变量 `GH_TOKEN` 提供令牌。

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
| `CROON_OFFICIAL_PLUGIN_REPO` | `sliencio/croon_scraper_releases` | 官方插件 Release 仓库（`owner/name`），管理后台可直接下载安装 |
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
