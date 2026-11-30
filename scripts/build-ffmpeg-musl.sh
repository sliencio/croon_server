#!/bin/sh
# 在 Alpine（musl）里编译精简版 ffmpeg。
#
# 为什么要 musl：glibc 静态链接出来的二进制，域名解析时仍要 dlopen
# 目标系统的 NSS 模块（libnss_dns.so.2 等）。构建机与部署机 glibc 版本
# 不一致就会段错误。musl 的解析是内置的，产物才真正自包含。
#
# 本地和 CI 共用这一份，避免两边参数漂移。
#
# 用法：chroot /opt/alpine /bin/sh /build/build.sh <ffmpeg 版本>
set -e

VERSION="${1:-9.1}"
cd "/build/ffmpeg-${VERSION}"

# 服务端只用两种输出：/transcode 的整段 mp4 或 mp3，和 /hls 的 mpegts 分片。
# 输入覆盖 scanner.go 的 audioExts，外加 .strm 指向的 http(s) 远程音源。
./configure \
    --disable-everything \
    --disable-doc \
    --disable-ffplay \
    --disable-ffprobe \
    --disable-autodetect \
    --disable-avdevice \
    --disable-swscale \
    --disable-indevs \
    --disable-outdevs \
    --disable-protocols \
    --enable-protocol=file,pipe,http,https \
    --enable-openssl \
    --enable-libmp3lame \
    --disable-filters \
    --enable-filter=aresample,aformat,anull \
    --disable-demuxers \
    --enable-demuxer=mp3,aac,flac,ogg,wav,mov,aiff,ape,asf \
    --disable-parsers \
    --enable-parser=mpegaudio,aac,flac,vorbis,opus \
    --disable-decoders \
    --enable-decoder=mp3,aac,flac,vorbis,opus,alac,ape,pcm_s16le,pcm_s24le,pcm_f32le,pcm_s16be,pcm_s24be,pcm_s32be,wmav1,wmav2,wmapro \
    --disable-encoders \
    --enable-encoder=aac,libmp3lame \
    --disable-muxers \
    --enable-muxer=mp4,mpegts,hls,mp3 \
    --enable-bsf=aac_adtstoasc \
    --disable-shared \
    --enable-static \
    --extra-cflags="-Os" \
    --extra-ldflags="-s -static"

make -j"$(nproc)"
strip ffmpeg

file ffmpeg
ls -lh ffmpeg
./ffmpeg -version | head -1
