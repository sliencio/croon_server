# croon_server / server

自托管有声书服务端。Go + SQLite，单二进制，静态前端内嵌。

## 快速开始

### 本地

```bash
cd server
go run ./cmd/reader
```

打开 <http://localhost:8080>，用默认管理员登录：

```
账号：admin
密码：admin123
```

**登录后立刻改密码。**

### Docker

```bash
docker compose up -d --build
```

默认把 `./data` 挂到 `/app/data`，`./media` 只读挂到 `/media`。
启动后在界面「管理 → 媒体源」里填 `/media`，然后点扫描。

## 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `CROON_ADDR` | `0.0.0.0:8080` | 监听地址 |
| `CROON_DATA_DIR` | `./data` | 数据目录（数据库、封面） |
| `CROON_JWT_SECRET` | 随机生成 | 不配则每次启动随机，重启后所有登录失效 |
| `CROON_SCAN_WORKERS` | `4` | 扫描时并发探测时长的 worker 数 |
| `CROON_ALLOW_SIGNUP` | `0` | `1` 允许自助注册 |

## 功能

- 媒体源：本地目录，多源，扫描幂等
- 书架、搜索（书名/作者/演播者/标签）、收藏、最近收听
- 作品详情：元数据、章节、封面上传
- 播放：HTTP Range 流式，可选倍速，断点续播
- 进度：revision 乐观并发，多设备不互相覆盖，SSE 实时推送
- 标签、系列、书签、已读标记
- 多用户：admin / user 两级，可关闭注册
- 统计面板

## 接口

除公开接口外都要 `Authorization: Bearer <token>`。

### 公开

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/healthz` | 健康检查 |
| POST | `/session` | 登录 `{handle, secret}` |
| POST | `/signup` | 注册（需开启） |

### 账号

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/me` | 用户 | 当前账号 |
| PATCH | `/me` | 用户 | 改自己的显示名/密码 |
| GET | `/members` | 管理员 | 用户列表 |
| POST | `/members` | 管理员 | 创建用户 |
| PATCH | `/members/{id}` | 管理员/本人 | 改显示名、密码、角色 |
| DELETE | `/members/{id}` | 管理员 | 删用户（不能删自己、不能删最后一个管理员） |

### 媒体源

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/library/sources` | 用户 | 列表 |
| POST | `/library/sources` | 管理员 | 新增 `{title, root_path}` |
| DELETE | `/library/sources/{id}` | 管理员 | 删除（级联） |
| POST | `/library/sources/{id}/scan` | 管理员 | 扫描，返回 `{works, tracks}` |

### 作品

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/works` | 用户 | `?q=&limit=&offset=` |
| GET | `/works/{id}` | 用户 | 详情 + 标签 + 是否收藏 + 进度 |
| PATCH | `/works/{id}` | 管理员 | 改元数据 |
| GET | `/works/{id}/tracks` | 用户 | 章节列表 |
| GET | `/works/{id}/cover` | 用户 | 封面 |
| POST | `/works/{id}/cover` | 管理员 | 上传封面（multipart `file`） |

### 播放与进度

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/tracks/{id}/audio` | 音频流，支持 Range；也收 `?token=` |
| GET | `/works/{id}/position` | 读进度 |
| PUT | `/works/{id}/position` | 写进度 `{track_id, offset_ms, revision, finished}` |
| GET | `/events` | SSE 进度推送，收 `?token=` |

### 个人列表

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/favorites` | 收藏列表 |
| PUT/DELETE | `/favorites/{workId}` | 加/取消收藏 |
| GET | `/recent` | 最近收听 |
| DELETE | `/recent` | 清空记录 |
| GET | `/works/{id}/bookmarks` | 书签 |
| POST | `/works/{id}/bookmarks` | 新建书签 |
| DELETE | `/bookmarks/{id}` | 删书签 |
| GET | `/works/{id}/read-marks` | 已读音轨 id |
| PUT/DELETE | `/works/{id}/read-marks/{trackId}` | 标记已读/未读 |

### 分类

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/labels` | 用户 | 标签列表 |
| POST | `/labels` | 管理员 | 新建标签 |
| DELETE | `/labels/{id}` | 管理员 | 删标签 |
| GET/PUT | `/works/{id}/labels` | 用户/管理员 | 读/整体替换标签 |
| GET | `/collections` | 用户 | 系列列表 |
| POST | `/collections` | 管理员 | 新建系列 |
| PATCH/DELETE | `/collections/{id}` | 管理员 | 改名/删除 |

### 其他

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/stats` | 统计 |
| GET | `/` | 内嵌 Web 界面 |

## 进度的并发语义

`PUT /works/{id}/position` 是乐观并发：

- 请求带上客户端已知的 `revision`
- 服务端只接受 `revision >= 已存值`，成功后悔增 1
- 落后于服务端的写入返回 `409`，body 里带 `current`

两台设备同时听同一本书时，慢的那台不会把快的冲掉。界面收到 409 会直接采用服务端状态。

## 目录结构

```
server/
├── cmd/reader/           进程入口：配置、启动、优雅关闭
├── internal/
│   ├── auth/             bcrypt + JWT + context 身份
│   ├── account/          账号与角色
│   ├── catalog/          源 / 作品 / 音轨 / 进度 / 收藏 / 书签 / 标签 / 系列
│   ├── scanner/          目录扫描、ffprobe、自然序
│   ├── events/           SSE 广播
│   ├── httpapi/          路由、中间件、handler、内嵌 web/
│   ├── config/           环境变量
│   └── store/            SQLite + 内嵌迁移
```

## 测试

```bash
go test ./...
```

端到端：建临时目录、真扫描、真 HTTP 请求。覆盖权限、分组、幂等、Range 206、
进度冲突、收藏、书签、标签搜索、成员约束、注册开关。

## 部署注意

- **不要给音频流设 `WriteTimeout`**，长连接会被掐断。代码里已注明。
- SQLite 开 WAL：读并发、写串行。不支持多实例共享同一个库。
- 镜像里已经装了 ffmpeg；自建镜像时记得装，否则时长全是 0。
- 生产环境必须设 `CROON_JWT_SECRET`，否则每次重启登录全失效。

## 尚未实现

这些在 TODO 里排着，接口目前不提供：

- WebDAV 媒体源（现在只有本地目录）
- HLS 转码 / 服务端格式转换
- 插件系统
- Webhook 通知
- 元数据在线刮削
- 书单（playlists）
