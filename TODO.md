# 有声书服务端 · 开发计划

自托管有声书平台。Go 后端 + Flutter 客户端（客户端界面与交互由本人重新设计，不复用第三方实现）。

---

## 技术选型

| 层 | 选择 | 说明 |
|---|---|---|
| 后端 | Go 1.2x + 标准库 `net/http` | 单二进制、低内存、交叉编译一条命令 |
| 存储 | SQLite（纯 Go 驱动 `modernc.org/sqlite`） | 免 cgo，方便交叉编译到 arm64 |
| 鉴权 | JWT（HS256）+ bcrypt | 无状态，客户端带 Bearer |
| 实时同步 | SSE（`text/event-stream`） | 比 WebSocket 简单，断线自动重连 |
| 媒体 | HTTP Range 直出 + ffmpeg 转码（可选） | 不转码时零 CPU 成本 |
| 客户端 | Flutter（iOS / Android / 桌面） | 后台播放用 `just_audio` + `audio_service` |
| 鸿蒙 | ArkTS 壳套 ArkWeb | 复用同一套 web 资源 |

## 数据模型

刻意不用 `books / chapters / libraries / users / progress` 这套命名，重新按「源 → 作品 → 音轨 → 收听状态」建模：

```
sources       媒体源（本地目录 / WebDAV）
works         作品（一本书）
tracks        音轨（一章一个文件）
collections   系列
labels        标签
members       用户
listening     收听状态（含 revision 冲突保护）
```

对外接口走资源式风格，例如 `PUT /works/{id}/position`、`GET /tracks/{id}/audio`。

---

## 里程碑

### M1 — 能听（最小闭环）✅

- [x] 项目骨架：`cmd/` + `internal/` 分层，配置加载（纯 env）
- [x] SQLite 连接 + 内嵌迁移（`migrations/*.sql`），启动自动建表
- [x] 数据模型落地：sources / works / tracks / members / listening
- [x] 媒体源：新增本地目录、列表、删除
- [x] 扫描：遍历目录 → ffprobe 读时长 → 落库（worker 池并发，幂等可重入）
- [x] 音频直出：`GET /tracks/{id}/audio`，支持 HTTP Range（拖动进度必需）
- [x] 作品接口：列表（分页/搜索）、详情、音轨列表
- [x] 收听进度：`GET/PUT /works/{id}/position`，带 revision 防旧覆盖新
- [x] 鉴权：登录发 JWT、中间件校验、admin/user 两级
- [x] 健康检查 + 结构化日志 + 统一错误响应
- [x] 单测：自然序、扫描分组、幂等、Range/206、revision 冲突、权限

**M1 已知限制**

- ffprobe 缺失时时长记为 0（不影响播放，只影响展示）。部署镜像里要带上 ffmpeg。
- WebDAV 源返回 501，留给 M4。
- JWT 里带了 `adm` 声明，降权后旧 token 到期前仍按管理员处理。要修的话在中间件里回查 DB 一次。
- 封面、标签、系列字段已在 schema 里，但没有写入接口。

### M2 — 能多人 ✅

- [x] 注册（可开关）/ 用户管理（admin 建号、改角色、删号）
- [x] 收藏
- [x] 全局搜索（标题 / 作者 / 演播者 / 标签）
- [x] 最近收听列表
- [x] SSE 实时进度同步 + 多设备冲突策略
- [ ] 书单（playlists）—— 延后，与标签/系列重叠，等有实际需求再定

### M3 — 能整理 ✅（刮削除外）

- [x] 元数据编辑（书名/作者/演播者/简介/系列）
- [x] 标签、系列管理
- [x] 已读/未读、书签与备注
- [x] 封面上传与代理
- [ ] 刮削：源管理、结果预览 diff、选择性应用 —— 延后，更适合做成插件能力

### M4 — 能远程

- [ ] WebDAV 媒体源（Alist / PikPak 类）
- [ ] 封面代理（避免客户端直连远程暴露凭据）
- [ ] HLS 转码与切片、seek
- [ ] 转码缓存与并发上限

### M5 — 能扩展

- [ ] 插件模型：进程外 sidecar（HTTP 协议），不做内嵌 WASM
- [ ] 插件商店 / 能力发现
- [ ] 外挂播放器组件（嵌入网页，吸底 / 悬浮）
- [ ] Webhook 事件通知

### M6 — 能装（部分完成）

- [x] Docker 镜像（`server/Dockerfile` + `docker-compose.yml`，内含 ffmpeg）
- [x] 统计报表
- [ ] 多架构构建（amd64 / arm64，交给 buildx）
- [ ] 交互式部署脚本 + systemd 单元
- [ ] 备份 / 恢复 / 升级 / 卸载
- [ ] 系统日志查看

---

## 当前进度

- [x] 技术选型确认
- [x] 数据模型设计
- [x] M1 骨架与核心链路（可跑通：登录 → 建库 → 扫描 → 播放 → 记进度）
- [ ] M2 多用户与同步

> 维护约定：每完成一项就打勾，里程碑全部完成后在上面写一行结论（踩到什么坑、和预期差在哪）。
