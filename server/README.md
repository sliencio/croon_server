# croon_server / server

自托管有声书服务端。Go + SQLite，单二进制。

## 环境要求

- Go 1.27+
- 可选：`ffprobe`（在 PATH 里就会用来读音频时长；没有也能跑，只是时长显示 0）

## 运行

```bash
cd server
go run ./cmd/reader
```

首次启动会在数据目录里建库，并创建一个默认管理员：

```
handle: admin
secret: admin123
```

**登录后立刻改掉。** 日志里会打一条 WARN 提醒。

## 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `CROON_ADDR` | `0.0.0.0:8080` | 监听地址 |
| `CROON_DATA_DIR` | `./data` | 数据目录（SQLite 库在这里） |
| `CROON_JWT_SECRET` | 随机生成 | 不配则每次启动随机，重启后旧 token 失效 |
| `CROON_SCAN_WORKERS` | `4` | 扫描时并发探时长的 worker 数 |

## 接口

除 `/healthz` 和 `/session` 外都需要 `Authorization: Bearer <token>`。

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/healthz` | 公开 | 健康检查 |
| POST | `/session` | 公开 | 登录，body: `{"handle","secret"}` |
| GET | `/me` | 用户 | 当前账号 |
| GET | `/library/sources` | 用户 | 媒体源列表 |
| POST | `/library/sources` | 管理员 | 新增媒体源，body: `{"title","root_path"}` |
| DELETE | `/library/sources/{id}` | 管理员 | 删除媒体源（级联删作品） |
| POST | `/library/sources/{id}/scan` | 管理员 | 扫描，返回 `{"works","tracks"}` |
| GET | `/works` | 用户 | 作品列表，支持 `?q=&limit=&offset=` |
| GET | `/works/{id}` | 用户 | 作品详情 |
| GET | `/works/{id}/tracks` | 用户 | 音轨列表 |
| GET | `/works/{id}/position` | 用户 | 收听进度 |
| PUT | `/works/{id}/position` | 用户 | 上报进度，body: `{"track_id","offset_ms","revision","finished"}` |
| GET | `/tracks/{id}/audio` | 用户 | 音频流，支持 Range；也接受 `?token=` |

### 进度的并发语义

`PUT /works/{id}/position` 是乐观并发：

- 请求带客户端已知的 `revision`
- 服务端只接受 `revision >= 已存值` 的写入，成功后悔增 1
- 落后于服务端的写入返回 `409`，body 里带 `current` 当前状态

这样两台设备同时听同一本书时，慢的那台不会把快的进度冲掉。

## 目录结构

```
server/
├── cmd/reader/          进程入口：配置、启动、优雅关闭
├── internal/
│   ├── auth/            bcrypt + JWT + context 身份
│   ├── account/         账号数据访问
│   ├── catalog/         媒体源 / 作品 / 音轨 / 收听进度
│   ├── scanner/         目录扫描 + 时长探测 + 自然序排序
│   ├── httpapi/         路由、中间件、handler
│   ├── config/          环境变量
│   └── store/           SQLite 连接与内嵌迁移
```

## 测试

```bash
go test ./...
```

测试是端到端的：建临时目录、真扫描、真发 HTTP 请求。覆盖了权限、分组、幂等、Range 206、进度冲突。

## 部署注意

- **不要给音频流设 `WriteTimeout`**。这是长连接，超时会把播放掐断。代码里已经注明。
- SQLite 开了 WAL，读可以并发，写串行。多实例共享同一个库是不支持的。
- 镜像里建议装 `ffmpeg`（顺带就有 `ffprobe`），否则时长全为 0。
