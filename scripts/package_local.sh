#!/bin/bash
set -euo pipefail

usage() {
  cat <<'USAGE'
在 macOS 本地打包 Croon

用法
  ./scripts/package_local.sh fnos  v0.1.47
  ./scripts/package_local.sh macos v0.3.2
  ./scripts/package_local.sh all   v0.1.47 v0.3.2

版本号支持 1.2.3 或 v1.2.3。all 按飞牛、macOS 的顺序接收两个版本号。
产物写入 croon_server/dist/。需要重打同一版本时，在目标前加 --replace。
默认从服务端仓库旁边的 croon_client 构建 macOS。
如果客户端在其他位置，可设置 CROON_CLIENT_DIR 为它的绝对路径。
USAGE
}

fail() {
  printf '错误：%s\n' "$*" >&2
  exit 1
}

version_number() {
  local value="${1#v}"
  [[ "$value" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "版本号应为 1.2.3 或 v1.2.3（收到 $1）"
  printf '%s\n' "$value"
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
fnos_version=
macos_version=
case "${1:-}" in
  -h|--help|'') usage; exit 0 ;;
  fnos)  [[ "$#" == 2 ]] || { usage >&2; exit 2; }; fnos_version="$(version_number "$2")" ;;
  macos) [[ "$#" == 2 ]] || { usage >&2; exit 2; }; macos_version="$(version_number "$2")" ;;
  all)
    [[ "$#" == 3 ]] || { usage >&2; exit 2; }
    fnos_version="$(version_number "$2")"
    macos_version="$(version_number "$3")"
    ;;
  *) usage >&2; exit 2 ;;
esac

[[ "$(uname -s)" == Darwin ]] || fail "请在 macOS 上运行此脚本。"
server_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
client_dir="${CROON_CLIENT_DIR:-"$server_dir/../croon_client"}"
dist="$server_dir/dist"
fnos_output="$dist/croon-server_${fnos_version}_x86_64.fpk"
macos_output="$dist/croon-client_${macos_version}_macos.zip"
require_tools git tar shasum

if [[ -n "$fnos_version" ]]; then
  require_tools go gh curl md5 file
  [[ "$replace" == true || ! -e "$fnos_output" ]] || fail "产物已存在，可用 --replace 重打：$fnos_output"
fi
if [[ -n "$macos_version" ]]; then
  require_tools flutter xcodebuild ditto unzip codesign lipo
  [[ -f "$client_dir/pubspec.yaml" && -d "$client_dir/macos" ]] || fail "找不到客户端工程：$client_dir"
  if [[ -z "${DEVELOPER_DIR:-}" && -d /Applications/Xcode.app/Contents/Developer ]]; then
    export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
  fi
  xcodebuild -checkFirstLaunchStatus || fail "请先安装完整的 Xcode 并完成首次配置。"
  [[ "$replace" == true || ! -e "$macos_output" ]] || fail "产物已存在，可用 --replace 重打：$macos_output"
fi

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
  copy_sources "$server_dir" "$work" packaging/fpk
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
    "s/^version[[:space:]]*=.*/version = $fnos_version/; s/^arch[[:space:]]*=.*/arch = x86/" \
    "$pkg/manifest"
  printf '正在编译飞牛 x86 %s…\n' "$fnos_version"
  (cd "$server_dir/server" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -trimpath -ldflags="-s -w -X main.version=$fnos_version" \
    -o "$pkg/app/server/croon-server" ./cmd/reader)
  chmod +x "$pkg/app/server/croon-server" "$pkg"/cmd/*
  (cd "$work" && COPYFILE_DISABLE=1 ./fnpack build --directory "$pkg")

  local check="$work/check" binary
  mkdir -p "$check"
  tar -xf "$work/croon-server.fpk" -C "$check"
  [[ "$(awk -F '= *' '/^version[[:space:]]*=/{print $2}' "$check/manifest")" == "$fnos_version" &&
     "$(awk -F '= *' '/^arch[[:space:]]*=/{print $2}' "$check/manifest")" == x86 &&
     "$(awk -F '= *' '/^checksum[[:space:]]*=/{print $2}' "$check/manifest")" == "$(md5 -q "$check/app.tgz")" ]] ||
    fail "FPK 的版本、架构或包内校验和不符。"
  tar -xf "$check/app.tgz" -C "$check"
  for binary in croon-server bin/ffmpeg bin/ffprobe; do
    [[ -x "$check/server/$binary" ]] || fail "FPK 缺少可执行文件：$binary"
    file "$check/server/$binary" | grep -q 'ELF 64-bit.*x86-64.*static' ||
      fail "FPK 中的 $binary 不是静态 Linux x86-64 程序。"
  done
  publish "$work/croon-server.fpk" "$fnos_output"
}

build_macos() {
  local work="$stage/macos" app plist executable
  copy_sources "$client_dir" "$work"
  printf '正在编译 macOS %s…\n' "$macos_version"
  (cd "$work" && flutter build macos --release --build-name="$macos_version")
  app="$work/build/macos/Build/Products/Release/croon_client.app"
  plist="$app/Contents/Info.plist"
  [[ "$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' "$plist")" == "$macos_version" ]] ||
    fail "应用内的版本号不符。"
  executable="$(/usr/libexec/PlistBuddy -c 'Print CFBundleExecutable' "$plist")"
  printf '应用架构：%s\n' "$(lipo -archs "$app/Contents/MacOS/$executable")"
  codesign --verify --deep --strict "$app"
  ditto -c -k --norsrc --noextattr --keepParent "$app" "$stage/macos.zip"
  unzip -tq "$stage/macos.zip"
  publish "$stage/macos.zip" "$macos_output"
}

if [[ -n "$fnos_version" ]]; then build_fnos; fi
if [[ -n "$macos_version" ]]; then build_macos; fi
