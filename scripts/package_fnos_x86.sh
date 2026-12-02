#!/bin/bash
set -euo pipefail

usage() {
  cat <<'USAGE'
在 macOS 上本地打包 Croon 服务端的飞牛 x86 FPK

用法：./scripts/package_fnos_x86.sh [--replace] 版本号
版本号支持 1.2.3 或 v1.2.3。产物写入本仓库的 dist/。
使用 --replace 可重打并替换同名文件。
USAGE
}

fail() {
  printf '错误：%s\n' "$*" >&2
  exit 1
}

require_tools() {
  local tool
  for tool in "$@"; do
    command -v "$tool" >/dev/null || fail "找不到 $tool，请先安装并加入 PATH。"
  done
}

replace=false
if [[ "${1:-}" == --replace ]]; then
  replace=true
  shift
fi
case "${1:-}" in
  -h|--help|'') usage; exit 0 ;;
esac
[[ "$#" == 1 ]] || { usage >&2; exit 2; }
version="${1#v}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] ||
  fail "版本号应为 1.2.3 或 v1.2.3（收到 $1）"
[[ "$(uname -s)" == Darwin ]] || fail "请在 macOS 上运行此脚本。"
project="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
dist="$project/dist"
output="$dist/croon-server_${version}_x86_64.fpk"
require_tools git tar shasum go gh curl md5 file
[[ "$replace" == true || ! -e "$output" ]] ||
  fail "产物已存在，可用 --replace 重打：$output"

stage="$(mktemp -d "${TMPDIR:-/tmp}/croon-package.XXXXXXXX")"
pending=
cleanup() {
  if [[ -n "$pending" ]]; then rm -f -- "$pending"; fi
  rm -rf -- "$stage"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# 复制当前工作区中的源码，Flutter 或 fnpack 生成的文件只会写入临时目录。
copy_sources() (
  local source="$1" destination="$2" entry
  shift 2
  mkdir -p "$destination"
  cd "$source"
  git ls-files -z --cached --others --exclude-standard -- "$@" |
    while IFS= read -r -d '' entry; do
      if [[ -e "$entry" || -L "$entry" ]]; then printf '%s\0' "$entry"; fi
    done |
    COPYFILE_DISABLE=1 tar -cf - --null -T - |
    tar -xf - -C "$destination"
)

publish() {
  local source="$1" destination="$2"
  mkdir -p "$dist"
  pending="$(mktemp "$dist/.croon-package.XXXXXXXX")"
  install -m 644 "$source" "$pending"
  # 先完整写入，再在同一文件系统内发布。
  if [[ "$replace" == true ]]; then
    [[ ! -d "$destination" ]] || fail "产物路径是目录：$destination"
    mv -f "$pending" "$destination"
  else
    [[ ! -e "$destination" ]] && ln "$pending" "$destination" ||
      fail "无法写入产物，可能已有同名文件：$destination"
    rm -f -- "$pending"
  fi
  pending=
  printf '打包完成：%s\n' "$destination"
  shasum -a 256 "$destination"
}

build_fnos() {
  local suffix tool asset
  case "$(uname -m)" in
    arm64) suffix=darwin-arm64 ;;
    x86_64) suffix=darwin-amd64 ;;
    *) fail "当前 Mac 架构没有可用的 fnpack。" ;;
  esac

  local work="$stage/fnos" pkg="$stage/fnos/packaging/fpk"
  copy_sources "$project" "$work" packaging/fpk
  mkdir -p "$pkg/app/server/bin"
  curl --fail --location --silent --show-error --retry 3 \
    "https://static2.fnnas.com/fnpack/fnpack-1.2.3-$suffix" -o "$work/fnpack"
  chmod +x "$work/fnpack"

  for tool in ffprobe ffmpeg; do
    asset="$tool-musl-9.1-x86_64"
    mkdir -p "$work/$tool"
    gh release download "$tool-musl-9.1" -R sliencio/croon_server \
      --pattern "$asset" --pattern "$asset.sha256" --dir "$work/$tool"
    (cd "$work/$tool" && shasum -a 256 -c "$asset.sha256")
    install -m 755 "$work/$tool/$asset" "$pkg/app/server/bin/$tool"
  done

  sed -i '' -E \
    "s/^version[[:space:]]*=.*/version = $version/; s/^arch[[:space:]]*=.*/arch = x86/" \
    "$pkg/manifest"
  printf '正在编译飞牛 x86 %s…\n' "$version"
  (cd "$project/server" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -trimpath -ldflags="-s -w -X main.version=$version" \
    -o "$pkg/app/server/croon-server" ./cmd/reader)
  chmod +x "$pkg/app/server/croon-server" "$pkg"/cmd/*
  (cd "$work" && COPYFILE_DISABLE=1 ./fnpack build --directory "$pkg")

  local check="$work/check" binary
  mkdir -p "$check"
  tar -xf "$work/croon-server.fpk" -C "$check"
  [[ "$(awk -F '= *' '/^version[[:space:]]*=/{print $2}' "$check/manifest")" == "$version" &&
     "$(awk -F '= *' '/^arch[[:space:]]*=/{print $2}' "$check/manifest")" == x86 &&
     "$(awk -F '= *' '/^checksum[[:space:]]*=/{print $2}' "$check/manifest")" == "$(md5 -q "$check/app.tgz")" ]] ||
    fail "FPK 的版本、架构或包内校验和不符。"
  tar -xf "$check/app.tgz" -C "$check"
  for binary in croon-server bin/ffmpeg bin/ffprobe; do
    [[ -x "$check/server/$binary" ]] || fail "FPK 缺少可执行文件：$binary"
    file "$check/server/$binary" | grep -q 'ELF 64-bit.*x86-64.*static' ||
      fail "FPK 中的 $binary 不是静态 Linux x86-64 程序。"
  done
  publish "$work/croon-server.fpk" "$output"
}

build_fnos
