# --- 构建阶段 ---
FROM golang:1.27-alpine AS build

WORKDIR /src

# 先只拷依赖清单，命中缓存时不用重下模块。
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG CROON_VERSION=dev
ARG TARGETARCH
RUN set -eu; \
    mkdir -p /out; \
    cgo=0; \
    if [ -f ".plugin-unpackers/croon-unpacker-${TARGETARCH}.so" ]; then \
      apk add --no-cache build-base; \
      cp ".plugin-unpackers/croon-unpacker-${TARGETARCH}.so" /out/croon-unpacker.so; \
      cp ".plugin-unpackers/croon-unpacker-${TARGETARCH}.so.OPENSSL-LICENSE.txt" /out/OPENSSL-LICENSE.txt; \
      cgo=1; \
    fi; \
    CGO_ENABLED="$cgo" GOOS=linux go build \
      -trimpath -ldflags="-s -w -X main.version=${CROON_VERSION#v}" \
      -o /out/croon-server ./cmd/reader

# --- 运行阶段 ---
FROM alpine:3.21

# ffmpeg 提供 ffprobe，用来读音频时长；没有它时长会显示成 0。
RUN apk add --no-cache ffmpeg ca-certificates tzdata

WORKDIR /app
COPY --from=build /out/ /app/

ENV CROON_ADDR=0.0.0.0:4966 \
    CROON_DATA_DIR=/app/data

RUN mkdir -p /app/data
VOLUME ["/app/data"]
EXPOSE 4966

ENTRYPOINT ["/app/croon-server"]
