#!/usr/bin/env bash
# 沐声服务端 · macOS / Linux 本地启动
#
# 不打包、不改版本号，直接跑源码。数据留在仓库根的 data/，
# JWT 密钥首次生成后复用，重启不会掉登录。
#
#   ./scripts/dev.sh
#   CROON_PORT=5000 ./scripts/dev.sh
#   CROON_ADDR=0.0.0.0:4966 ./scripts/dev.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
data="$root/data"
mkdir -p "$data"

# 密钥只生成一次，之后重启沿用，已登录的客户端不会失效。
secret_file="$data/.jwt-secret"
if [ ! -s "$secret_file" ]; then
    if command -v openssl >/dev/null 2>&1; then
        openssl rand -hex 32 > "$secret_file"
    else
        head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$secret_file"
    fi
fi

export CROON_ADDR="${CROON_ADDR:-127.0.0.1:${CROON_PORT:-4966}}"
export CROON_DATA_DIR="$data"
export CROON_JWT_SECRET="$(cat "$secret_file")"

bin="$root/dist/croon-server-dev"
# 兼容旧启动命令，避免更新源码后继续运行旧服务端。
if [ "${1:-}" = "--no-build" ]; then
    echo "已忽略 --no-build，将编译当前工作区的服务端。" >&2
fi
mkdir -p "$root/dist"
echo "正在编译沐声服务端…"
(cd "$root/server" && go build -o "$bin" ./cmd/reader)

echo
echo "沐声服务端（本地开发）  http://$CROON_ADDR"
echo "数据目录：$data    默认账号：croon / croon123"
echo "时长探测与转码需要 ffmpeg/ffprobe 在 PATH 里（macOS: brew install ffmpeg），没有也能用，只是时长为 0。"
echo
exec "$bin"
