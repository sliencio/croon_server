# --- 构建阶段 ---
FROM golang:1.27-alpine AS build

WORKDIR /src

# 先只拷依赖清单，命中缓存时不用重下模块。
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG CROON_VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath -ldflags="-s -w -X main.version=${CROON_VERSION#v}" \
    -o /out/croon-server ./cmd/reader

# --- 运行阶段 ---
FROM alpine:3.21

# ffmpeg 提供 ffprobe，用来读音频时长；没有它时长会显示成 0。
RUN apk add --no-cache ffmpeg ca-certificates tzdata

WORKDIR /app
COPY --from=build /out/croon-server /app/croon-server

ENV CROON_ADDR=0.0.0.0:4966 \
    CROON_DATA_DIR=/app/data

RUN mkdir -p /app/data
VOLUME ["/app/data"]
EXPOSE 4966

ENTRYPOINT ["/app/croon-server"]
