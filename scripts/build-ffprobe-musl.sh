#!/bin/sh
# 在 Alpine（musl）里编译精简版 ffprobe，与服务端同源、同样自包含。
# 用法：chroot /opt/alpine /bin/sh /build/build-probe.sh <ffmpeg 版本>
set -e

VERSION="${1:-9.1}"
cd "/build/ffmpeg-${VERSION}"

# 只保留「读容器头拿时长」需要的部分：
# 音频 demuxer + 解析器，关掉编解码、滤镜、网络、设备。
./configure \
    --disable-everything \
    --disable-doc \
    --disable-ffmpeg \
    --disable-ffplay \
    --disable-network \
    --disable-autodetect \
    --disable-avdevice \
    --disable-avfilter \
    --disable-swscale \
    --disable-encoders \
    --disable-decoders \
    --disable-filters \
    --disable-muxers \
    --disable-indevs \
    --disable-outdevs \
    --disable-protocols \
    --enable-protocol=file \
    --enable-demuxer=mp3,aac,flac,ogg,wav,mov,aiff,ape,asf \
    --enable-parser=mpegaudio,aac,flac,vorbis,opus \
    --disable-shared \
    --enable-static \
    --extra-cflags="-Os" \
    --extra-ldflags="-s -static"

make -j"$(nproc)"
strip ffprobe

file ffprobe
ls -lh ffprobe
./ffprobe -version | head -1
