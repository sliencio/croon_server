#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 4 ]]; then
  echo '用法：bash scripts/package_openwrt.sh <SDK 目录> <Linux 二进制> <版本> <输出目录>' >&2
  exit 2
fi

root=$(cd "$(dirname "$0")/.." && pwd)
sdk=$(realpath "$1")
binary=$(realpath "$2")
export CROON_VERSION="$3"
output=$(realpath -m "$4")
recipe="$sdk/package/croon-server"

[[ "$CROON_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo '版本必须为 x.y.z' >&2; exit 2; }
test -f "$sdk/include/package.mk"
test -f "$binary"
mkdir -p "$recipe/files" "$output"
install -m 644 "$root/packaging/openwrt/Makefile" "$recipe/Makefile"
install -m 644 "$root"/packaging/openwrt/files/croon.* "$recipe/files/"
install -m 755 "$binary" "$recipe/files/croon-server"

printf 'CONFIG_PACKAGE_croon-server=m\n' >> "$sdk/.config"
make -C "$sdk" defconfig
make -C "$sdk" package/croon-server/compile V=s

mapfile -t packages < <(find "$sdk/bin/packages" -type f \( -name 'croon-server-*.apk' -o -name 'croon-server_*.ipk' \))
if [[ ${#packages[@]} -ne 1 ]]; then
  echo 'OpenWrt SDK 未产出唯一的 Croon 安装包' >&2
  exit 1
fi
install -m 644 "${packages[0]}" "$output/"
