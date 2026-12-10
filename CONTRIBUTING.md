# 参与开发

README 只讲怎么用；从源码构建、跑测试、打包这些放这里。

## 环境

- Go 版本以 `server/go.mod` 里的 `go` 指令为准。
- 需要官方插件解包支持的构建要开 `CGO_ENABLED=1`（`internal/officialplugin` 用 `purego` 加载解包器，该实现受 `linux && cgo` 构建标签约束）。不开 cgo 也能编译，但装不了官方 `.croonplugin`，只能上传自定义 `.wasm`。

## 本地运行

```bash
# macOS / Linux
./scripts/dev.sh

# Windows
./scripts/dev.ps1
```

两者都不打包、不改版本号，数据留在仓库根的 `data/`。JWT 密钥首次生成后会复用，重启不会掉登录。

## 测试

```bash
cd server
go test ./...
```

改行为时一起补测试。涉及网络和外部站点的抓取逻辑在 `internal/httpapi` 下有成套的 httptest 用例，照着现有写法加。

## 构建

```bash
cd server
CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -X main.version=0.0.0-dev" -o croon-server ./cmd/reader
```

## 打包

| 目标 | 做法 |
|---|---|
| 飞牛 `.fpk` | `scripts/build_fnos_x86.ps1 -Version x.y.z`，在 WSL 里用 cgo 编译并组包 |
| OpenWrt `.ipk` / `.apk` | 先准备对应版本的 SDK，再执行 `scripts/package_openwrt.sh <SDK 目录> <二进制> <版本> <输出目录>` |
| Docker | `docker-compose.yml` 直接构建，或看 `.github/workflows/docker.yml` |

打包脚本会自动拉取并校验 `ffprobe` / `ffmpeg` 的静态版本，一般不需要手工准备。

## 目录

```
server/cmd/reader        入口
server/internal          各功能包（httpapi / catalog / hls / officialplugin …）
server/internal/httpapi/web   内置网页端（无构建步骤，直接由服务端下发）
packaging/fpk            飞牛包模板
packaging/openwrt        OpenWrt 包模板
deploy                   systemd / 安装脚本 / 部署说明
```

## 提交

- 一个提交做一件事，说明写清楚改了什么、为什么。
- 改了行为就带测试；只改注释和文档的单独提交。
- 安全相关问题不要发公开 issue，按 [`SECURITY.md`](SECURITY.md) 的渠道报告。
