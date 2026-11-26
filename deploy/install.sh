#!/usr/bin/env bash
# 安装 croon-server 为 systemd 服务。
# 用法：sudo ./install.sh [二进制路径]
set -euo pipefail

BIN="${1:-./croon-server}"
UNIT_SRC="$(cd "$(dirname "$0")" && pwd)/croon-server.service"
DATA_DIR="/var/lib/croon"

if [[ ! -f "$BIN" ]]; then
  echo "找不到二进制：$BIN" >&2
  echo "先在 server/ 下执行 make linux-amd64 或 make linux-arm64" >&2
  exit 1
fi

if [[ $EUID -ne 0 ]]; then
  echo "需要 root 权限，请用 sudo 运行" >&2
  exit 1
fi

install -Dm755 "$BIN" /usr/local/bin/croon-server
install -d -m 755 "$DATA_DIR"
install -d -m 755 /etc/croon

if ! id -u croon >/dev/null 2>&1; then
  useradd --system --home "$DATA_DIR" --shell /usr/sbin/nologin croon
fi
chown -R croon:croon "$DATA_DIR"

if [[ ! -f /etc/croon/croon.env ]]; then
  cat > /etc/croon/croon.env <<'ENV'
# 生产环境务必改掉，否则每次重启所有登录都会失效
CROON_JWT_SECRET=change_me_in_production
ENV
  chmod 600 /etc/croon/croon.env
  echo "已生成 /etc/croon/croon.env，记得改 JWT 密钥"
fi

install -Dm644 "$UNIT_SRC" /etc/systemd/system/croon-server.service
systemctl daemon-reload
systemctl enable --now croon-server

echo
echo "安装完成。"
echo "  访问： http://<本机IP>:8080"
echo "  账号： admin / admin123   （登录后立刻改密码）"
echo "  日志： journalctl -u croon-server -f"
echo "  媒体目录：在「管理 → 媒体源」里填写服务器上的有声书路径"
