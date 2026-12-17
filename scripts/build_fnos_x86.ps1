param(
    [Parameter(Position = 0)][string]$Version,
    # 本地已有的 Linux x86_64 静态 ffmpeg。给了就直接用它，不去 Release 下载。
    [string]$Ffmpeg,
    # 同理，用于 ffprobe；不给则优先用缓存，缓存缺失或哈希不符时才下载。
    [string]$Ffprobe,
    # 官方插件解包器依赖 cgo，Windows 上无法直接交叉编译，
    # 所以服务端在 WSL 里编译。这里指定用哪个发行版。
    [string]$WslDistro = 'croon-build',
    # 没有 WSL 时强制在本机编译：产物能启动，但装不了官方刮削插件。
    [switch]$NoWsl,
    # WSL 里拉 Go 模块用的代理。不填则优先用环境变量 GOPROXY，
    # 再退到国内镜像（WSL 直连 proxy.golang.org 通常不通）。
    [string]$GoProxy
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$root = Split-Path -Parent $PSScriptRoot
$cache = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Croon/fpk-tools'
$tempRoot = [IO.Path]::GetTempPath().TrimEnd('\', '/')
$utf8 = New-Object System.Text.UTF8Encoding($false)
$repoApi = 'https://api.github.com/repos/sliencio/croon_server'
$ffprobeName = 'ffprobe-musl-9.1-x86_64'
# musl 静态版：glibc 静态链接的产物要在运行时 dlopen 目标系统的 NSS 模块，
# 域名解析会段错误，所以两个工具统一用 Alpine/musl 编译。
$ffprobeHash = '2a355a07611cdf93f423362574d380b1b9b8c32aca119d27950aff40db0e198f'
# 精简版 ffmpeg：由 .github/workflows/ffmpeg.yml 发布，哈希随 .sha256 资产一起校验。
$ffmpegName = 'ffmpeg-musl-9.1-x86_64'
$fnpackHash = 'd7af4bd716b009c58f5bcd931615f39db121e7d4b75dc759e575c4fb2879b6ee'

function New-BuildDirectory([string]$Parent) {
    $name = 'croon-fpk-' + [guid]::NewGuid().ToString('N')
    return [IO.Directory]::CreateDirectory((Join-Path $Parent $name)).FullName
}

function Remove-BuildDirectory([string]$Path, [string]$Parent) {
    $dir = Get-Item -LiteralPath $Path -ErrorAction SilentlyContinue
    if ($dir -and $dir.Name -match '^croon-fpk-[a-f0-9]{32}$' -and
        $dir.Parent.FullName -eq [IO.Path]::GetFullPath($Parent) -and
        -not ($dir.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        Remove-Item -LiteralPath $dir.FullName -Recurse -Force
    }
}

function Test-FileHash([string]$Path, [string]$Hash) {
    if (-not [IO.File]::Exists($Path)) { return $false }
    $stream = [IO.File]::OpenRead($Path)
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        return [BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-', '') -eq $Hash
    } finally {
        $sha.Dispose()
        $stream.Dispose()
    }
}

function Publish-File([string]$Source, [string]$Destination) {
    $pending = $Destination + '.' + [guid]::NewGuid().ToString('N') + '.tmp'
    try {
        [IO.File]::Copy($Source, $pending)
        if ([IO.File]::Exists($Destination)) {
            [IO.File]::Replace($pending, $Destination, [NullString]::Value)
        } else {
            [IO.File]::Move($pending, $Destination)
        }
    } finally {
        if ([IO.File]::Exists($pending)) { [IO.File]::Delete($pending) }
    }
}

function Receive-VerifiedFile([string]$Uri, [string]$Destination, [string]$Hash, [hashtable]$Headers = @{}) {
    $download = Join-Path $stage ([guid]::NewGuid().ToString('N'))
    if ($Headers.Count) {
        Invoke-WebRequest -UseBasicParsing -Uri $Uri -Headers $Headers -OutFile $download -TimeoutSec 120
    } else {
        curl.exe --fail --location --silent --show-error --retry 2 --connect-timeout 15 --max-time 300 --output $download $Uri
        if ($LASTEXITCODE -ne 0) { throw "下载失败：$Uri" }
    }
    if (-not (Test-FileHash $download $Hash)) {
        throw "下载文件的 SHA256 不匹配：$Destination"
    }
    Publish-File $download $Destination
    [IO.File]::Delete($download)
}

function Get-ReleaseTool([string]$Tag, [string]$Name, [string]$Destination) {
    # 二进制和它发布出来的 .sha256 一起下载，用后者校验前者。
    $headers = Get-GitHubHeaders
    $release = Invoke-RestMethod -Uri "$repoApi/releases/tags/$Tag" -Headers $headers -TimeoutSec 30
    $asset = $release.assets | Where-Object name -EQ $Name | Select-Object -First 1
    $sumAsset = $release.assets | Where-Object name -EQ ($Name + '.sha256') | Select-Object -First 1
    if (-not $asset) { throw "Release $Tag 中未找到 $Name。" }
    if (-not $sumAsset) { throw "Release $Tag 中缺少 $Name.sha256，无法校验。" }

    $sumFile = Join-Path $stage ([guid]::NewGuid().ToString('N') + '.sha256')
    try {
        $headers.Accept = 'application/octet-stream'
        Invoke-WebRequest -UseBasicParsing -Uri "$repoApi/releases/assets/$($sumAsset.id)" `
            -Headers $headers -OutFile $sumFile -TimeoutSec 60
        $hash = ([IO.File]::ReadAllText($sumFile) -split '\s+')[0].Trim().ToLowerInvariant()
        if ($hash -notmatch '^[0-9a-f]{64}$') { throw "$Name.sha256 格式不正确。" }
        # 缓存命中就跳过下载。ffmpeg 会随构建参数换代（比如新加编解码器），
        # 只判断文件存在会把旧产物一直打进去，所以必须对哈希。
        if ((Test-FileHash $Destination $hash)) { return }
        Receive-VerifiedFile "$repoApi/releases/assets/$($asset.id)" $Destination $hash $headers
    } finally {
        if ([IO.File]::Exists($sumFile)) { [IO.File]::Delete($sumFile) }
    }
}

function Get-GoVersion([string]$Path) {
    $reported = & $Path version
    if ($LASTEXITCODE -ne 0 -or $reported -notmatch '^go version go(\d+\.\d+(?:\.\d+)?)\s') {
        throw "无法识别 Go 版本：$Path"
    }
    return [version]$Matches[1]
}

function Get-GoExecutable([version]$Minimum) {
    if ($env:CROON_GO) {
        $explicit = (Get-Item -LiteralPath $env:CROON_GO).FullName
        if ((Get-GoVersion $explicit) -lt $Minimum) { throw "CROON_GO 需要 Go $Minimum 或更新版本。" }
        return $explicit
    }
    $installed = Get-Command go.exe -ErrorAction SilentlyContinue
    if ($installed -and (Get-GoVersion $installed.Source) -ge $Minimum) { return $installed.Source }

    foreach ($dir in Get-ChildItem -LiteralPath $cache -Directory -Filter 'go1.*') {
        if ($dir.Name -match '^go(\d+\.\d+\.\d+)$' -and [version]$Matches[1] -ge $Minimum) {
            $cached = Join-Path $dir.FullName 'bin/go.exe'
            if (Test-Path -LiteralPath $cached -PathType Leaf) { return $cached }
        }
    }

    $releases = curl.exe --fail --location --silent --show-error --retry 2 --max-time 30 'https://go.dev/dl/?mode=json'
    if ($LASTEXITCODE -ne 0) { throw '无法读取官方 Go SDK 下载列表。' }
    $archive = ($releases | Out-String | ConvertFrom-Json) |
        Where-Object { $_.stable -and [version]$_.version.Substring(2) -ge $Minimum } |
        ForEach-Object { $_.files } |
        Where-Object { $_.os -eq 'windows' -and $_.arch -eq 'amd64' -and $_.kind -eq 'archive' } |
        Select-Object -First 1
    if (-not $archive -or $archive.version -notmatch '^go\d+\.\d+\.\d+$' -or
        $archive.filename -ne ($archive.version + '.windows-amd64.zip')) {
        throw "找不到满足 Go $Minimum 要求的 Windows x64 SDK。"
    }

    Write-Host "下载并校验 Go SDK：$($archive.version)"
    $zip = Join-Path $stage $archive.filename
    Receive-VerifiedFile "https://go.dev/dl/$($archive.filename)" $zip $archive.sha256
    $extract = New-BuildDirectory $cache
    try {
        tar.exe -xf $zip -C $extract
        if ($LASTEXITCODE -ne 0) { throw '解压 Go SDK 失败。' }
        $sdk = Join-Path $cache $archive.version
        $candidate = Join-Path $sdk 'bin/go.exe'
        try {
            [IO.Directory]::Move((Join-Path $extract 'go'), $sdk)
        } catch {
            if (-not (Test-Path -LiteralPath $candidate -PathType Leaf)) { throw }
        }
        return $candidate
    } finally {
        Remove-BuildDirectory $extract $cache
    }
}

function Assert-Wsl {
    if (-not (Get-Command wsl.exe -ErrorAction SilentlyContinue)) {
        throw '没有找到 WSL。请安装 WSL 并准备一个带 gcc 的发行版，或用 -NoWsl 打不含插件解包支持的包。'
    }
    & wsl.exe -d $WslDistro -e true
    if ($LASTEXITCODE -ne 0) {
        throw "WSL 发行版 $WslDistro 不可用。改用 -WslDistro 指定，或用 -NoWsl 跳过。"
    }
}

function ConvertTo-WslPath([string]$Path) {
    $converted = & wsl.exe -d $WslDistro -e wslpath -a $Path
    if ($LASTEXITCODE -ne 0 -or -not $converted) { throw "无法把路径转换成 WSL 路径：$Path" }
    return ($converted | Select-Object -First 1).Trim()
}

function Invoke-WslScript([string]$Name, [string]$Content) {
    # 把 bash 脚本落到 stage 目录再交给 WSL 执行，避免多层引号转义出错。
    $file = Join-Path $stage $Name
    [IO.File]::WriteAllText($file, $Content.Replace("`r`n", "`n"), $utf8)
    & wsl.exe -d $WslDistro -e bash (ConvertTo-WslPath $file)
    return $LASTEXITCODE
}

function Get-WslGo([version]$Minimum) {
    # 依次尝试：CROON_WSL_GO、WSL 里 PATH 上的 go、本脚本自己装过的 Go。
    $listed = & wsl.exe -d $WslDistro -e bash -c 'ls -d "$HOME"/.cache/croon/go/*/bin/go 2>/dev/null; command -v go 2>/dev/null'
    $candidates = @($env:CROON_WSL_GO) + @($listed)
    foreach ($entry in $candidates) {
        if (-not $entry) { continue }
        $candidate = $entry.Trim()
        $reported = & wsl.exe -d $WslDistro -e $candidate version
        if ($LASTEXITCODE -eq 0 -and ($reported -join ' ') -match 'go(\d+\.\d+(?:\.\d+)?)\s') {
            if ([version]$Matches[1] -ge $Minimum) { return $candidate }
        }
    }

    $releases = curl.exe --fail --location --silent --show-error --retry 2 --max-time 30 'https://go.dev/dl/?mode=json'
    if ($LASTEXITCODE -ne 0) { throw '无法读取官方 Go SDK 下载列表。' }
    $archive = ($releases | Out-String | ConvertFrom-Json) |
        Where-Object { $_.stable -and [version]$_.version.Substring(2) -ge $Minimum } |
        ForEach-Object { $_.files } |
        Where-Object { $_.os -eq 'linux' -and $_.arch -eq 'amd64' -and $_.kind -eq 'archive' } |
        Select-Object -First 1
    if (-not $archive -or $archive.filename -ne ($archive.version + '.linux-amd64.tar.gz')) {
        throw "找不到满足 Go $Minimum 要求的 Linux x64 SDK。"
    }

    Write-Host "WSL 中缺少合适的 Go，下载并校验 $($archive.version)。"
    $tarball = Join-Path $cache $archive.filename
    Receive-VerifiedFile "https://go.dev/dl/$($archive.filename)" $tarball $archive.sha256
    $script = @'
set -e
dest="$HOME/.cache/croon/go/{0}"
mkdir -p "$dest"
tar -xzf '{1}' -C "$dest" --strip-components=1
test -x "$dest/bin/go"
'@ -f $archive.version, (ConvertTo-WslPath $tarball)
    if ((Invoke-WslScript 'install-go.sh' $script) -ne 0) { throw '在 WSL 中解压 Go SDK 失败。' }

    $wslHome = (& wsl.exe -d $WslDistro -e bash -c 'printf %s "$HOME"') -join ''
    return "$wslHome/.cache/croon/go/$($archive.version)/bin/go"
}

function Build-ServerInWsl([string]$Output, [string]$Version, [version]$Minimum) {
    Assert-Wsl
    $go = Get-WslGo $Minimum
    $proxy = if ($GoProxy) { $GoProxy }
             elseif ($env:GOPROXY) { $env:GOPROXY }
             else { 'https://goproxy.cn,direct' }
    Write-Host "在 WSL（$WslDistro）中用 cgo 编译服务端。"
    $script = @'
set -euo pipefail
cd '{0}'
export GOTOOLCHAIN=local GOOS=linux GOARCH=amd64 CGO_ENABLED=1
export GOPROXY='{4}'
export GOCACHE="$HOME/.cache/croon/gocache"
'{1}' build -trimpath -ldflags '-s -w -X main.version={2}' -o '{3}' ./cmd/reader
'@ -f (ConvertTo-WslPath (Join-Path $root 'server')), $go, $Version, (ConvertTo-WslPath $Output), $proxy
    if ((Invoke-WslScript 'build-server.sh' $script) -ne 0) { throw '在 WSL 中编译服务端失败。' }
}

function Get-Unpacker([string]$Destination) {
    # 解包器在公开的 releases 仓库里，不需要令牌。
    $repo = 'sliencio/croon_scraper_releases'
    $name = 'croon-unpacker-linux-amd64.so'
    try {
        # 仓库是公开的，但匿名访问 GitHub API 容易被限流成 403，用登录凭据更稳。
        $releases = Invoke-RestMethod -Uri "https://api.github.com/repos/$repo/releases?per_page=30" `
            -Headers (Get-GitHubHeaders) -TimeoutSec 30
        $release = $releases | Where-Object { -not $_.draft -and $_.tag_name -like 'unpacker-*' } |
            Select-Object -First 1
        if (-not $release) { throw '没有找到 unpacker-* 的 Release。' }
        $asset = $release.assets | Where-Object name -EQ $name | Select-Object -First 1
        $sum = $release.assets | Where-Object name -EQ ($name + '.sha256') | Select-Object -First 1
        if (-not $asset -or -not $sum) { throw "Release $($release.tag_name) 里缺少 $name 或它的 .sha256。" }

        $sumFile = Join-Path $stage 'unpacker.sha256'
        curl.exe --fail --location --silent --show-error --retry 2 --max-time 60 `
            --output $sumFile $sum.browser_download_url
        if ($LASTEXITCODE -ne 0) { throw '下载 .sha256 失败。' }
        $hash = ([IO.File]::ReadAllText($sumFile) -split '\s+')[0].Trim().ToLowerInvariant()
        if ($hash -notmatch '^[0-9a-f]{64}$') { throw '解包器 .sha256 格式不正确。' }

        $target = Join-Path $Destination 'croon-unpacker.so'
        Receive-VerifiedFile $asset.browser_download_url $target $hash
        Write-Host "官方插件解包器：$($release.tag_name)"
        return $target
    } catch {
        Write-Warning "没有拿到官方插件解包器（$($_.Exception.Message)），装官方刮削插件时会提示缺少解包支持。"
        return $null
    }
}

function Get-GitHubHeaders {
    $token = $env:GH_TOKEN
    if (-not $token) { $token = $env:GITHUB_TOKEN }
    if (-not $token) {
        $env:GIT_TERMINAL_PROMPT = '0'
        $env:GCM_INTERACTIVE = 'Never'
        # 往子进程标准输入写内容时 GCM 收到的是空的，报
        # "refusing to work with credential missing protocol field"；
        # 管道又会被 PowerShell 补 CRLF。落地成临时文件让 cmd 重定向最稳。
        $request = Join-Path $stage ([guid]::NewGuid().ToString('N') + '.cred')
        try {
            [IO.File]::WriteAllText($request,
                "protocol=https`nhost=github.com`npath=sliencio/croon_server.git`n`n",
                (New-Object System.Text.UTF8Encoding($false)))
            $out = cmd.exe /c "git credential fill < `"$request`" 2>nul"
            if ($LASTEXITCODE -eq 0) {
                $line = ($out -split "`n") | Where-Object { $_.StartsWith('password=') } | Select-Object -First 1
                if ($line) { $token = $line.Substring(9).Trim() }
            }
        } finally {
            if ([IO.File]::Exists($request)) { [IO.File]::Delete($request) }
        }
    }
    if (-not $token) { throw '无法读取 Release 资产。请先通过 Git 登录 GitHub，或设置 GH_TOKEN。' }
    return @{ Authorization = 'Bearer ' + $token; 'User-Agent' = 'Croon-fnOS-builder' }
}

function Copy-Template([string]$Destination, [string]$PackageVersion) {
    $tracked = git -C $root ls-files -- packaging/fpk
    if ($LASTEXITCODE -ne 0 -or -not $tracked) { throw '无法读取飞牛包模板。' }

    foreach ($entry in $tracked) {
        $relative = $entry.Substring('packaging/fpk/'.Length)
        if ($relative -match '(^|/)\.(gitignore|gitkeep)$') { continue }
        $source = Join-Path $root $entry
        $target = Join-Path $Destination $relative
        [void][IO.Directory]::CreateDirectory((Split-Path -Parent $target))
        if ($relative -eq 'manifest' -or $relative -match '^(cmd|config|i18n|wizard)/' -or $relative -eq 'app/ui/config') {
            $content = [IO.File]::ReadAllText($source).Replace("`r`n", "`n")
            if ($relative -eq 'manifest') {
                $content = $content -replace '(?m)^version\s*=.*$', "version = $PackageVersion"
                $content = $content -replace '(?m)^platform\s*=.*$', 'platform = x86'
            }
            [IO.File]::WriteAllText($target, $content, $utf8)
        } else {
            [IO.File]::Copy($source, $target)
        }
    }
}

if (-not $Version) {
    $tag = git -C $root tag --merged HEAD --sort=-version:refname --list 'v*' |
        Where-Object { $_ -match '^v\d+\.\d+\.\d+$' } | Select-Object -First 1
    if ($LASTEXITCODE -ne 0) { throw '无法读取当前分支的发布标签。' }
    if ($tag) {
        $last = [version]$tag.Substring(1)
        $Version = '{0}.{1}.{2}' -f $last.Major, $last.Minor, ($last.Build + 1)
    } else {
        $Version = '0.0.1'
    }
}
$Version = $Version -creplace '^v', ''
if ($Version -notmatch '^\d+\.\d+\.\d+$') { throw '版本号格式为 0.1.20 或 v0.1.20。' }

$stage = New-BuildDirectory $tempRoot
Push-Location $root
try {
    [void][IO.Directory]::CreateDirectory($cache)
    $env:GOTOOLCHAIN = 'local'
    $mod = [IO.File]::ReadAllText((Join-Path $root 'server/go.mod'))
    if ($mod -notmatch '(?m)^go\s+(\d+\.\d+(?:\.\d+)?)\s*$') { throw '无法读取服务端要求的 Go 版本。' }
    $goMin = [version]$Matches[1]
    $go = Get-GoExecutable $goMin

    $fnpack = Join-Path $cache 'fnpack-1.2.3-windows-amd64.exe'
    if (-not (Test-FileHash $fnpack $fnpackHash)) {
        Write-Host '下载并校验 Windows 版 fnpack。'
        Receive-VerifiedFile 'https://static2.fnnas.com/fnpack/fnpack-1.2.3-windows-amd64' $fnpack $fnpackHash
    }

    $ffprobe = if ($Ffprobe) {
        $local = (Get-Item -LiteralPath $Ffprobe -ErrorAction Stop).FullName
        Write-Host "使用本地 ffprobe：$local"
        $local
    } else {
        $cached = Join-Path $cache $ffprobeName
        if (-not (Test-FileHash $cached $ffprobeHash)) {
            Write-Host '下载并校验 Linux x86_64 版 ffprobe。'
            $headers = Get-GitHubHeaders
            $release = Invoke-RestMethod -Uri "$repoApi/releases/tags/ffprobe-musl-9.1" -Headers $headers -TimeoutSec 30
            $asset = $release.assets | Where-Object name -EQ $ffprobeName | Select-Object -First 1
            if (-not $asset) { throw "Release 中未找到 $ffprobeName。" }
            $headers.Accept = 'application/octet-stream'
            Receive-VerifiedFile "$repoApi/releases/assets/$($asset.id)" $cached $ffprobeHash $headers
        }
        $cached
    }

    $package = Join-Path $stage 'package'
    Copy-Template $package $Version
    $bin = Join-Path $package 'app/server'
    [void][IO.Directory]::CreateDirectory((Join-Path $bin 'bin'))
    [IO.File]::Copy($ffprobe, (Join-Path $bin 'bin/ffprobe'))

    $ffmpeg = if ($Ffmpeg) {
        $local = (Get-Item -LiteralPath $Ffmpeg -ErrorAction Stop).FullName
        Write-Host "使用本地 ffmpeg：$local"
        $local
    } else {
        $cached = Join-Path $cache $ffmpegName
        Write-Host '校验 Linux x86_64 版 ffmpeg（缺失或过期时下载）。'
        Get-ReleaseTool 'ffmpeg-musl-9.1' $ffmpegName $cached
        $cached
    }
    [IO.File]::Copy($ffmpeg, (Join-Path $bin 'bin/ffmpeg'))

    Write-Host "构建 Croon $Version，目标为飞牛 x86_64。"
    $server = Join-Path $bin 'croon-server'
    if ($NoWsl) {
        Write-Warning '按 -NoWsl 编译：产物不包含官方插件解包支持，装不了官方刮削插件。'
        Push-Location (Join-Path $root 'server')
        try {
            $env:CGO_ENABLED = '0'
            $env:GOOS = 'linux'
            $env:GOARCH = 'amd64'
            & $go build -trimpath "-ldflags=-s -w -X main.version=$Version" -o $server ./cmd/reader
            if ($LASTEXITCODE -ne 0) { throw '服务端编译失败。' }
        } finally {
            Pop-Location
        }
    } else {
        Build-ServerInWsl -Output $server -Version $Version -Minimum $goMin
        [void](Get-Unpacker $bin)
    }

    Push-Location $stage
    try {
        & $fnpack build --directory $package
        if ($LASTEXITCODE -ne 0) { throw 'fnpack 组包失败。' }
        $env:GOOS = 'windows'
        $env:GOARCH = 'amd64'
        $corrected = Join-Path $stage 'linux-modes.fpk'
        & $go run (Join-Path $PSScriptRoot 'fpk_modes.go') (Join-Path $stage 'croon-server.fpk') $corrected
        if ($LASTEXITCODE -ne 0) { throw '修正 Linux 执行权限失败。' }
    } finally {
        Pop-Location
    }

    $dist = Join-Path $root 'dist'
    [void][IO.Directory]::CreateDirectory($dist)
    $output = Join-Path $dist "croon-server_${Version}_x86_64.fpk"
    Publish-File $corrected $output
    Write-Host "打包完成：$output"
} finally {
    Pop-Location
    Remove-BuildDirectory $stage $tempRoot
}
