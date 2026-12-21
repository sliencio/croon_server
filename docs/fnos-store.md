# 飞牛商店上传

[FPK 工作流](https://github.com/sliencio/croon_server/actions/workflows/fpk.yml) 默认保持原来的 GitHub 打包发布行为。开启商店上传后，单独用 fnpack 1.3.4 签名 x86_64 和 arm64 两个包，同一批次上传并等待解析。GitHub Release 仍沿用原来的包。签名包可在 Actions 的 `fnos-signed-版本号` 下载。审核和正式上架由开发者在后台确认。

商店、GitHub 和本地构建统一使用 `croon-server`，沿用原版应用数据目录。不同包名的数据互相独立，不会自动迁移。

## 网关与端口

x86 和 ARM 安装包共用 `packaging/fpk/manifest`，统一网关要求 fnOS 1.1.3100 或更高版本。桌面入口通过 Unix Socket 转发，客户端直连端口（默认 4966/TCP）仅监听 IPv4。请使用防火墙将直连端口限制在可信网络内。

如曾在应用数据目录的 `croon.env` 手动设置 `CROON_ADDR`，升级后仍会使用该值。绑定 `[::]` 可能直接向公网 IPv6 暴露服务。删除该覆盖项并重启应用即可恢复默认设置。

## 一次性准备

1. 在[开发者中心](https://developer.fnnas.com/console/apps)创建包名为 `croon-server` 的应用，记下应用记录 ID。已有同名应用可直接沿用。若原登记包名不同，请先核对后台登记及 `FNOS_APP_ID`，再运行只读检查。确认仓库的 `CROON_UNPACKER_TAG` 和 `CROON_UNPACKER_REPO` 已配置。
2. 已有有效证书和私钥就直接使用。首次申请请在仓库外的新目录按[应用签名指南](https://developer.fnnas.com/docs/quick-started/app-signing/)生成密钥，只提交 `developer.csr`，下载配套的 `developer.crt`。妥善离线备份私钥。
3. 在 [GitHub Environments](https://github.com/sliencio/croon_server/settings/environments) 创建 `fnos-store`，限制部署到受保护的 main 分支和可信 v* 标签，建议启用人工批准。设置环境变量 `FNOS_APP_ID` 为应用记录 ID，设置环境 Secret `FNOS_COOKIE` 为专用开发者账号当前会话的 Cookie 值（不含 Cookie: 前缀）。这项凭据可以代表账号操作，仅授权可信工作流使用，切勿发到聊天或日志。
4. 选择下方一种签名方式。仓库变量在 [Actions Variables](https://github.com/sliencio/croon_server/settings/variables/actions) 配置。

### 本地保管私钥

飞牛建议私钥只保存在本地。将仓库变量 `FNOS_LOCAL_SIGNING` 设为 `true`，使用带 `fnos-signing` 标签的专用 Linux x64 自托管 runner，安装 Python 3.10+、curl、tar 和 coreutils。把私钥和证书放在 runner 账号的 `~/.fnos/croon-signing/developer.key` 和 `developer.crt`，文件权限 600。仅允许受信的发布工作流使用此 runner，无法隔离来自公开仓库的其他任务时不要挂载私钥。

### GitHub 托管签名

这种方式需要把私钥托管给 GitHub，只有接受这一点时才选用。保持 `FNOS_LOCAL_SIGNING` 未设置。在 `fnos-store` 环境中分别添加 `FNOS_KEY_BASE64` 和 `FNOS_CERT_BASE64` 两个 Secret。Base64 只用于编码。以下 PowerShell 命令在密钥目录中逐行执行，每次执行后将剪贴板内容粘贴到对应的 Secret，最后清空剪贴板。请关闭剪贴板历史和跨设备同步。

```powershell
[Convert]::ToBase64String([IO.File]::ReadAllBytes((Resolve-Path ./developer.key).Path)) | Set-Clipboard
[Convert]::ToBase64String([IO.File]::ReadAllBytes((Resolve-Path ./developer.crt).Path)) | Set-Clipboard
Set-Clipboard -Value ' '
```

## 仅签名，手动上传

在 main 手动运行 FPK，填写版本号，只勾选「仅生成飞牛签名包供手动下载」。下载本次运行中的 `fnos-signed-版本号`，解压后将两个 .fpk 文件手动上传到同一批次。此模式不会上传商店或创建 GitHub Release。

## 发布

先在 main 手动运行 FPK，填写未使用的正式版本号，如 `0.2.8`，勾选商店上传。无需勾选 GitHub Release。确认双架构解析成功后，可将仓库变量 `FNOS_STORE_AUTO` 设为 `true`，此后推送新的 v* 正式版本标签自动触发。不要重复上传同一版本。手动测试与后续标签应使用不同的版本号。

上传依赖[控制台分片上传协议](https://github.com/XiGeMaX/fnos-devcenter/blob/main/docs/fnos-developer-center-api/references/api.md)，接口可能变化。登录过期需更新环境 Secret。若出现超时或单架构成功，先在后台核对已有版本，仅补传缺失的签名包。按[上架指南](https://developer.fnnas.com/docs/quick-started/publish-application/)检查应用资料并提交审核。
