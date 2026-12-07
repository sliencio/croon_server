#!/usr/bin/env bash
# 沐声服务端 · macOS / Linux 本地启动
#
# 不打包、不改版本号，直接跑源码。数据留在仓库根的 data/，
# JWT 密钥首次生成后复用，重启不会掉登录。
#
#   ./scripts/dev.sh
#   CROON_PORT=5000 ./scripts/dev.sh
#   ./scripts/dev.sh --no-build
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
if [ "${1:-}" != "--no-build" ]; then
    (cd "$root/server" && go build -o "$bin" ./cmd/reader)
fi
if [ ! -x "$bin" ]; then
    echo "找不到 $bin，去掉 --no-build 先构建一次。" >&2
    exit 1
fi

echo
echo "沐声服务端（本地开发）  http://$CROON_ADDR"
echo "数据目录：$data    默认账号：admin / admin123"
echo "时长探测与转码需要 ffmpeg/ffprobe 在 PATH 里（macOS: brew install ffmpeg），没有也能用，只是时长为 0。"
echo
exec "$bin"
