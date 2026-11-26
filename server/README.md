# croon_server / server

自托管有声书服务端。Go + SQLite，单二进制，静态前端内嵌。

## 快速开始

### 本地

```bash
cd server
go run ./cmd/reader
```

打开 <http://localhost:8080>，默认管理员 `admin / admin123`。**登录后立刻改密码。**

### Docker

```bash
docker compose up -d --build
```

### 二进制 + systemd

```bash
cd server && make linux-amd64        # 或 linux-arm64
sudo ../deploy/install.sh bin/croon-server-linux-amd64
```

## 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `CROON_ADDR` | `0.0.0.0:8080` | 监听地址 |
| `CROON_DATA_DIR` | `./data` | 数据库、封面、转码缓存 |
| `CROON_JWT_SECRET` | 随机生成 | 不配则每次启动随机，重启后登录全失效 |
| `CROON_SCAN_WORKERS` | `4` | 扫描并发探测数 |
| `CROON_ALLOW_SIGNUP` | `0` | `1` 允许自助注册 |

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
| POST | `/library/sources` | 管理员 | 本地：`{title, kind:"local", root_path}`<br>远程：`{title, kind:"webdav", url, username, password}` |
| DELETE | `/library/sources/{id}` | 管理员 | 级联删作品 |
| POST | `/library/sources/{id}/scan` | 管理员 | 返回 `{works, tracks}` |

WebDAV 口令用 AES-GCM 加密后入库，密钥在数据目录的 `secret.key`。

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
| GET | `/works` | 用户 | `?q=&limit=&offset=`，搜索覆盖标题/作者/演播者/标签 |
| GET | `/works/{id}` | 用户 | 详情 + 标签 + 收藏状态 + 进度 |
| PATCH | `/works/{id}` | 管理员 | 改元数据 |
| GET | `/works/{id}/tracks` | 用户 | |
| GET / POST | `/works/{id}/cover` | 用户 / 管理员 | 封面 |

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
| GET / POST | `/works/{id}/bookmarks` |
| DELETE | `/bookmarks/{id}` |
| GET | `/works/{id}/read-marks` |
| PUT / DELETE | `/works/{id}/read-marks/{trackId}` |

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
- 生产必须设 `CROON_JWT_SECRET`。
- `secret.key` 丢失后，已存的 WebDAV 口令无法解密，需要重新填。
- 转码缓存放在 `data/transcode` 和 `data/hls`，备份时自动跳过；可以随时清空。

## 尚未实现

- 多架构镜像的 CI 流水线（`make docker` 手动 buildx 可用）
- 移动端客户端（另行开发）
- 元数据字段级的差异对比（现在是按字段覆盖）
