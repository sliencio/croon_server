param(
    [Parameter(Position = 0)][string]$Version,
    # 本地已有的 Linux x86_64 静态 ffmpeg。给了就直接用它，不去 Release 下载。
    [string]$Ffmpeg,
    # 同理，用于 ffprobe；不给则优先用缓存，缓存缺失或哈希不符时才下载。
    [string]$Ffprobe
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

function Get-GitHubHeaders {
    $token = $env:GH_TOKEN
    if (-not $token) { $token = $env:GITHUB_TOKEN }
    if (-not $token) {
        $env:GIT_TERMINAL_PROMPT = '0'
        $env:GCM_INTERACTIVE = 'Never'
        # PowerShell 管道输出给原生程序时会补 CRLF，git 会把 \r 当成字段值的一部分，
        # 报 "credential missing protocol field"。这里显式用 LF 写标准输入。
        $psi = New-Object Diagnostics.ProcessStartInfo
        $psi.FileName = 'git'
        $psi.Arguments = 'credential fill'
        $psi.RedirectStandardInput = $true
        $psi.RedirectStandardOutput = $true
        $psi.RedirectStandardError = $true
        $psi.UseShellExecute = $false
        $psi.CreateNoWindow = $true
        $proc = [Diagnostics.Process]::Start($psi)
        $proc.StandardInput.Write("protocol=https`nhost=github.com`npath=sliencio/croon_server.git`n`n")
        $proc.StandardInput.Close()
        $out = $proc.StandardOutput.ReadToEnd()
        $null = $proc.StandardError.ReadToEnd()
        $proc.WaitForExit()
        if ($proc.ExitCode -eq 0) {
            $line = ($out -split "`n") | Where-Object { $_.StartsWith('password=') } | Select-Object -First 1
            if ($line) { $token = $line.Substring(9).Trim() }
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
                $content = $content -replace '(?m)^arch\s*=.*$', 'arch = x86'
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
    $go = Get-GoExecutable ([version]$Matches[1])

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
    Push-Location (Join-Path $root 'server')
    try {
        $env:CGO_ENABLED = '0'
        $env:GOOS = 'linux'
        $env:GOARCH = 'amd64'
        & $go build -trimpath "-ldflags=-s -w -X main.version=$Version" -o (Join-Path $bin 'croon-server') ./cmd/reader
        if ($LASTEXITCODE -ne 0) { throw '服务端编译失败。' }
    } finally {
        Pop-Location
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
