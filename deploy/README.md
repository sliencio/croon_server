# 部署与打包

主 README 只保留使用说明；自行构建发行包、在 NAS 或路由器上部署的细节放在这里。

## 二进制 + systemd

```bash
cd server && make linux-amd64        # 或 linux-arm64
sudo ../deploy/install.sh bin/croon-server-linux-amd64
```

## 官方刮削插件支持

官方插件解包器要加载原生共享库，因此需要 cgo：

- 自行构建 Linux 服务端时用 `CGO_ENABLED=1`，动态库放在服务端可执行文件旁，或用 `CROON_PLUGIN_UNPACKER` 指定路径。
- 纯 Go 构建仍可使用自定义 `.wasm` 插件，只是装不了官方插件。
- 正式发行构建通过仓库变量 `CROON_UNPACKER_REPO` 和 `CROON_UNPACKER_TAG` 从公开 Release 下载解包器；不配置时产物不含官方插件支持。

## 飞牛 x86_64

在仓库根目录双击 `scripts\build_fnos_x86.bat`，或在命令行指定版本：

```bat
scripts\build_fnos_x86.bat 0.1.20
```

省略版本时，脚本取当前提交可达的最新正式标签，将补丁版本加一。产物为 `dist/croon-server_<版本>_x86_64.fpk`，可在飞牛应用中心手动安装。

飞牛包名沿用 `croon-server`。升级前请备份应用数据，保留原安装目录。

构建需要 cgo，脚本默认把编译交给 WSL（默认发行版 `croon-build`，`-WslDistro` 可改）。WSL 里需要 gcc 和 Go SDK，没有合适的 Go 时脚本会自动下载官方 Linux SDK 并校验。

WSL 发行版的 libc 版本要**低于**目标系统：飞牛是 Debian 12（glibc 2.36），用 Ubuntu 24.04（glibc 2.39）编出来的二进制会因符号版本过高而启动失败，新版工具链还会带上 x86-64-v3 要求。Ubuntu 22.04 是合适的基线。

没有 WSL 时加 `-NoWsl` 仍可打包，走 Windows 原生交叉编译，产物能启动但装不了官方刮削插件。

首次运行会缓存官方 fnpack 和 Release 中的 Linux ffprobe。Go 版本过旧时会下载符合 `server/go.mod` 要求的 Windows SDK，也可用 `CROON_GO`（Windows 侧）和 `CROON_WSL_GO`（WSL 侧）指定自己的 Go。下载 Release 资产时使用 GitHub 登录凭据，也可通过环境变量 `GH_TOKEN` 提供令牌。

## OpenWrt

正式版本的 GitHub Release 包含 `x86_64` 和 `aarch64_generic` 的 OpenWrt 安装包。24.10 选择 `.ipk`，25.12 选择 `.apk`。ARM64 设备请确认包架构是 `aarch64_generic`。在 Actions 中手动运行「OpenWrt」可下载测试产物。

```sh
# OpenWrt 24.10
opkg install /tmp/croon-server_<版本>_openwrt-24.10_<架构>.ipk

# OpenWrt 25.12
apk add --allow-untrusted /tmp/croon-server_<版本>_openwrt-25.12_<架构>.apk
```

安装包通过 `procd` 以 `croon` 用户运行，默认只监听路由器本机的 `127.0.0.1:4966`。可从电脑用 `ssh -L 4966:127.0.0.1:4966 root@路由器地址` 打开网页，先修改默认管理员密码，再在 `/etc/config/croon` 把 `listen` 改成路由器的局域网地址和端口。改配置后运行 `/etc/init.d/croon restart`。

默认数据目录为 `/srv/croon`。长期使用可把 `data_dir` 改为已挂载的外置盘子目录，并让 `croon` 用户有写权限；媒体目录至少需要读取权限。裁剪版固件若没有系统 CA 证书，使用 HTTPS 音源和刮削器前请安装 `ca-bundle`。需要时长探测或转码时，按固件架构安装 `ffprobe` 或 `ffmpeg`，再到「设置 → 运维 → 开发者测试」验证。日志可用 `logread -e croon` 查看。
