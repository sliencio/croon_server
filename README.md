# 沐声服务端（croon_server）

[![最新版本](https://img.shields.io/github/v/release/sliencio/croon_server?style=flat-square)](https://github.com/sliencio/croon_server/releases)
[![许可证](https://img.shields.io/github/license/sliencio/croon_server?style=flat-square)](LICENSE)
![平台](https://img.shields.io/badge/平台-Linux%20·%20macOS%20·%20Windows%20·%20Docker%20·%20OpenWrt%20·%20fnOS-blue?style=flat-square)

**整个书库，一个可执行文件。**

自托管的有声书、音乐与播客服务端。挂上 NAS 上的目录、WebDAV 或播客订阅，它把散落一地的文件变成能搜索、能续听、能和家人共享的媒体库。Go + SQLite 编译成单个二进制，网页界面内嵌——不用 Docker 也能跑，不用装数据库，拷过去就能启动。

## 适合谁

- NAS 上已经躺着几个 T 的有声书和音乐，缺一个浏览器、手机、桌面都能进的入口
- 不想为了听自己买的书再开一份会员，也不想库跟着某个平台的曲库一起消失
- 一家人共用一套库：进度、收藏、书单各算各的
- 音源在 WebDAV（Alist / PikPak 之类）或播客上，懒得先把文件再搬一遍

## 功能

**媒体库**
- 本地目录、WebDAV（Alist / PikPak 等）、`.strm` 指针文件，多个源并存
- 扫描幂等：改名、挪目录、重扫都不会长出重复条目
- 有声书按书名自动归入系列，音乐按艺术家与歌曲归档；系列可一键续听
- 标签、书单、收藏、书签、已读标记、元数据编辑、封面上传
- 播客订阅、刷新与离线下载

**播放**
- 拖动进度条即取即播：HTTP Range 直出，不等文件下载完
- 浏览器放不了的格式现场转成 AAC 或 HLS，不必事先转码整个库
- 多设备进度同步，revision 乐观并发——慢设备不会冲掉快设备
- 每条播放记录带平台与设备名，一眼看出是谁、在哪台设备上听的

**刮削**
- 插件跑在独立进程里，坏插件拖不垮服务本身；官方插件一键安装，自定义 `.wasm` 直接上传
- 批量刮削带进度与失败清单，结果按字段挑着应用；扫完自动归组系列

**收听数据**
- 收听历史、最近播放、收听活动与统计面板

**运维**
- 备份下载与还原、定时备份、定时扫描
- 内存日志查看与导出，数据库、数据目录、FFmpeg、转码链路一键自检
- Webhook 事件异步投递，支持 HMAC 签名

**多人共享**
- admin / user 两级角色，注册可开关；设备令牌可远程注销，改密或删号即刻失效
- 10 种界面语言（简体中文、繁体中文、英语、西班牙语、印地语、阿拉伯语、法语、葡萄牙语、俄语、日语、德语），按浏览器首选语言自动切换；API 错误文案跟着翻译，HTTP 状态与错误码原样保留

## 界面

下面是用[沐声客户端](https://github.com/sliencio/croon_client)连上这个服务端之后的样子——封面、进度角标和系列都来自服务端。

<p align="center">
  <img src="docs/library-audiobooks.png" width="300" alt="有声书书架，封面底部带听书进度">
  <img src="docs/library-music.png" width="300" alt="音乐专辑列表">
</p>

## 快速开始

刮削插件不内置：在「刮削插件」上传自定义 `.wasm`，或从[刮削器下载页](https://github.com/sliencio/croon_scraper_releases/releases)安装官方插件。构建与部署细节见 [`deploy/`](deploy/)。

### Docker / NAS

在 NAS 的容器管理器中新建 Compose 项目，粘贴下面的配置。使用 SSH 时，把它保存为 `compose.yaml`。预构建镜像支持 x86_64 和 ARM64。

```yaml
services:
  croon-server:
    image: ghcr.io/sliencio/croon-server:latest
    restart: unless-stopped
    ports:
      - "4966:4966"
    volumes:
      - ./data:/app/data
      - ./media:/media:ro
    environment:
      CROON_JWT_SECRET: ${CROON_JWT_SECRET:-}
```

把 `./data` 和 `./media` 改成 NAS 上的实际目录。`latest` 跟随 GHCR 上最新的正式 Docker 镜像。升级时沿用原来的数据挂载和已设置的密钥，然后重新拉取并启动容器。

```bash
docker compose pull
docker compose up -d --no-build
```

`CROON_JWT_SECRET` 用于签名和验证登录令牌。`${CROON_JWT_SECRET:-}` 会读取 Compose 环境或同目录 `.env` 中的值，缺省时传空字符串。空值可以直接部署，服务端每次启动会生成临时密钥，已有会话需要重新登录。要在重启后保留登录会话，运行 `openssl rand -hex 32`，将生成的值填入 Compose 项目环境变量或同目录 `.env` 的 `CROON_JWT_SECRET`，后续升级继续使用同一个值。

在浏览器打开 `http://NAS_IP:4966`，默认管理员为 `croon / croon123`，**登录后立刻改密码**。在「媒体源」添加 `/media` 后，首次扫描大媒体库仍可能需要较长时间。

如果 NAS 拉取 GHCR 太慢或提示无权访问，可以下载对应架构的离线镜像包，传到 NAS 后导入。先把 Compose 的 `image` 改为离线包的版本标签，例如 `ghcr.io/sliencio/croon-server:0.2.2`，再执行下面的命令。[GitHub Release](https://github.com/sliencio/croon_server/releases)

```bash
# x86_64 示例。ARM64 用文件名带 linux_arm64 的包。
docker load -i croon-server_0.2.2_linux_amd64.tar.gz
docker compose up -d --no-build --pull never
```

仓库根目录的 `docker-compose.yml` 用于源码构建和开发调试。执行 `docker compose up -d --build` 会在当前设备上编译服务端，NAS 部署可直接使用上面的预构建镜像。

### 本地（Windows / macOS / Linux）

日常调试不需要打包，也不用动版本号——`version` 默认为 `dev`。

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

开发时浏览器同样打开 <http://127.0.0.1:4966>。数据存在仓库根的 `data/`，JWT 密钥首次启动生成后复用，重启不会掉登录。macOS 和 Linux 的 `dev.sh` 每次启动前都会编译当前工作区的源码，即使旧命令带有 `--no-build` 也会编译。编译失败时脚本退出。Windows 仍可用 `-NoBuild` 跳过编译。

时长探测和转码需要 `ffmpeg`、`ffprobe` 在 PATH 里（macOS 可 `brew install ffmpeg`）；没有也能跑，只是时长为 0、不能转码。

也可以不分平台直接跑：

```bash
cd server
go run ./cmd/reader
```

### 二进制 + systemd

```bash
cd server && make linux-amd64        # 或 linux-arm64
sudo ../deploy/install.sh bin/croon-server-linux-amd64
```

包管理和 NAS / 路由器的部署细节（飞牛 `.fpk`、OpenWrt `.ipk` / `.apk`、systemd、官方插件解包器）见 [`deploy/`](deploy/)。

## 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `CROON_ADDR` | `0.0.0.0:4966` | 默认仅监听 IPv4。显式绑定 `[::]:4966` 可能将服务直接暴露到公网 IPv6，请先配置防火墙。 |
| `CROON_DATA_DIR` | `./data` | 数据库、封面、转码缓存 |
| `CROON_JWT_SECRET` | 随机生成 | 不配则每次启动随机，重启后登录全失效 |
| `CROON_SCAN_WORKERS` | `4` | 扫描并发探测数 |
| `CROON_ALLOW_SIGNUP` | `0` | `1` 允许自助注册 |
| `CROON_OFFICIAL_PLUGIN_REPO` | `sliencio/croon_scraper_releases` | 官方插件 Release 仓库（`owner/name`） |
| `CROON_GATEWAY_PREFIX` | 空 | fnOS 网关前缀（如 `/app/croon-server`），服务端先剥掉再路由 |
| `CROON_FFMPEG` | 自动查找 | 转码用的 ffmpeg，发布包不含，需自行安装 |
| `CROON_FFPROBE` | 自动查找 | 时长探测用的 ffprobe，发布包内置 |
| `CROON_LOG_LEVEL` | `info` | 排查分段读取等细节时可设为 `debug` |

`ffmpeg` / `ffprobe` 依次从环境变量、可执行文件旁的 `bin/`、同目录、`PATH` 查找。缺 ffprobe 时扫描照常，只是时长为 0；缺 ffmpeg 时转码与 HLS 不可用，启动日志会提示。

## 部署注意

- **不要给音频流设 `WriteTimeout`**，长连接会被掐断。
- SQLite 开 WAL：读并发、写串行，不支持多实例共享同一库。
- 需要在重启后保留登录会话时，请设置固定的随机 `CROON_JWT_SECRET`。占位值 `change_me_in_production` 会被拒绝启动。
- `secret.key` 丢失后，已存的 WebDAV 口令无法解密，需要重新填。
- 转码缓存放在 `data/transcode` 和 `data/hls`，备份时自动跳过，可随时清空。

## 许可证

MIT，见 [LICENSE](LICENSE)。发行包里附带的 ffmpeg / ffprobe / OpenSSL 适用各自许可证，详见 [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md)。
