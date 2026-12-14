# 第三方组件声明

Croon Server 本体以 MIT 协议发布，但发行包和 Docker 镜像里包含以下第三方组件，
它们各自适用自己的许可证。

## FFmpeg / ffprobe

发布包（`croon-server-*.tar.gz`、FPK、OpenWrt ipk）中的 `ffmpeg`、`ffprobe`
是由 `scripts/build-ffmpeg-musl.sh`、`scripts/build-ffprobe-musl.sh` 针对 musl
静态编译的精简构建，编译选项见这两个脚本。

- 许可证：**LGPL v2.1 或更新版本**（构建未启用 `--enable-gpl`，也未启用 `--enable-nonfree`）
- 源码：<https://ffmpeg.org/download.html>，版本号见发布说明
- 随附的 libmp3lame 编码器（`--enable-libmp3lame`）同样为 LGPL v2.1
- OpenSSL 以 Apache License 2.0 分发，对应的许可证文本随 musl 解包器一起放在
  `croon-unpacker-*.so.OPENSSL-LICENSE.txt`

LGPL 要求：静态链接分发时，需要让接收方有能力用修改过的 FFmpeg 重新链接本程序。
因此 `ffmpeg-musl-*`、`ffprobe-musl-*` 这类构建产物所在 Release 里会同时上传
`ffmpeg-<版本>-src-<架构>.tar.gz`（含 `config.h`、`config.mak` 和实际使用的构建脚本），
与二进制一一对应。如果某次发布漏了，可以在对应 Release 下提 issue 索取。

## Go 依赖

Go 模块依赖见 `server/go.mod`，均为 MIT / BSD / Apache-2.0 许可。

## 前端资源

网页端没有引入第三方 UI 框架、图标库或字体，样式与脚本均在 `server/internal/httpapi/web/` 内。
`icon.png`、`apple-touch-icon.png` 为项目自有素材。

## go-pinyin v0.21.0

The MIT License (MIT)

Copyright (c) 2016 mozillazg

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
