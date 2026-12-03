# 沐声服务端 · Windows 本地启动
#
# 不打包、不改版本号，直接跑源码。数据留在仓库根的 data/，
# JWT 密钥首次生成后复用，重启不会掉登录。
#
#   powershell -ExecutionPolicy Bypass -File scripts/dev.ps1
#   powershell -ExecutionPolicy Bypass -File scripts/dev.ps1 -Port 5000
#   powershell -ExecutionPolicy Bypass -File scripts/dev.ps1 -NoBuild
param(
    [int]$Port = 4966,
    [switch]$NoBuild
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$data = Join-Path $root 'data'
New-Item -ItemType Directory -Force -Path $data | Out-Null

# 密钥只生成一次，之后重启沿用，已登录的客户端不会失效。
$secretFile = Join-Path $data '.jwt-secret'
if (-not (Test-Path $secretFile) -or -not (Get-Content $secretFile -Raw).Trim()) {
    $bytes = New-Object byte[] 32
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($bytes)
    ($bytes | ForEach-Object { $_.ToString('x2') }) -join '' | Set-Content -NoNewline -Encoding ascii $secretFile
}

$env:CROON_ADDR = if ($env:CROON_ADDR) { $env:CROON_ADDR } else { "127.0.0.1:$Port" }
$env:CROON_DATA_DIR = $data
$env:CROON_JWT_SECRET = (Get-Content $secretFile -Raw).Trim()

$bin = Join-Path $root 'dist/croon-server-dev.exe'
if (-not $NoBuild) {
    Push-Location (Join-Path $root 'server')
    try {
        go build -o $bin ./cmd/reader
        if ($LASTEXITCODE -ne 0) { throw 'go build 失败' }
    } finally {
        Pop-Location
    }
}
if (-not (Test-Path $bin)) {
    throw "找不到 $bin，去掉 -NoBuild 先构建一次。"
}

Write-Host ""
Write-Host "沐声服务端（本地开发）  http://127.0.0.1:$Port"
Write-Host "数据目录：$data    默认账号：admin / admin123"
Write-Host "时长探测与转码需要 ffmpeg/ffprobe 在 PATH 里，没有也能用，只是时长为 0。"
Write-Host ""
& $bin
