# Xylem installer for Windows (GitHub Releases) - single binary: gateway + agent setup CLI
#   irm https://raw.githubusercontent.com/eomecon/xylem-gateway/main/scripts/install.ps1 | iex
#
# Optional environment variables:
#   XYLEM_VERSION      pin a version, e.g. v0.4.0 (default: latest)
#   XYLEM_INSTALL_DIR  install directory (default: %LOCALAPPDATA%\xylem\bin)
#
# The release archive is unpacked with tar.exe, which ships with Windows 10 1803+
# (bsdtar). No administrator rights are needed: everything stays under the user profile.

$ErrorActionPreference = "Stop"

$Repo = "eomecon/xylem-gateway"
$Version = if ($env:XYLEM_VERSION) { $env:XYLEM_VERSION } else { "latest" }
$InstallDir = if ($env:XYLEM_INSTALL_DIR) { $env:XYLEM_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "xylem\bin" }

function Say($msg) { Write-Host $msg }
function Ok($msg)  { Write-Host "[ok] $msg" -ForegroundColor Green }
function Fail($msg) { Write-Host "[!!] $msg" -ForegroundColor Red; exit 1 }

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    "AMD64" { "amd64" }
    "ARM64" { "arm64" }
    default { Fail "不支持的架构: $($env:PROCESSOR_ARCHITECTURE)（支持 amd64 / arm64）" }
}

$asset = "xylem_windows_$arch.tar.gz"
$url = if ($Version -eq "latest") {
    "https://github.com/$Repo/releases/latest/download/$asset"
} else {
    "https://github.com/$Repo/releases/download/$Version/$asset"
}
$sumsUrl = if ($Version -eq "latest") {
    "https://github.com/$Repo/releases/latest/download/checksums.txt"
} else {
    "https://github.com/$Repo/releases/download/$Version/checksums.txt"
}

Say "==> 安装 xylem（windows/$arch, $Version）—— 网关 + CLI"
Say "    $url"

$work = Join-Path $env:TEMP ("xylem-install-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $work -Force | Out-Null
try {
    $archive = Join-Path $work $asset
    try {
        Invoke-WebRequest -Uri $url -OutFile $archive -UseBasicParsing
    } catch {
        Fail "下载失败: $($_.Exception.Message)"
    }

    # 校验下载的包：release 同时发布 checksums.txt，必须逐字节对上才解包。
    $sumsFile = Join-Path $work "checksums.txt"
    try {
        Invoke-WebRequest -Uri $sumsUrl -OutFile $sumsFile -UseBasicParsing
    } catch {
        Fail "下载校验和失败: $($_.Exception.Message)"
    }
    $expected = $null
    foreach ($line in Get-Content $sumsFile) {
        $parts = ($line.Trim() -split '\s+')
        if ($parts.Count -ge 2 -and $parts[-1].TrimStart('*') -eq $asset) {
            $expected = $parts[0].ToLower()
        }
    }
    if (-not $expected) { Fail "checksums.txt 里没有 $asset，已中止安装" }
    $got = (Get-FileHash -Path $archive -Algorithm SHA256).Hash.ToLower()
    if ($got -ne $expected) { Fail "校验和不匹配：下载的包与 release 不一致，已中止安装" }
    Ok "校验和通过"

    try {
        tar -xzf $archive -C $work
    } catch {
        Fail "解包失败（需要 Windows 10 1803+ 自带的 tar.exe）: $($_.Exception.Message)"
    }

    $exe = Join-Path $work "xylem.exe"
    if (-not (Test-Path $exe)) { Fail "压缩包中缺少 xylem.exe" }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $target = Join-Path $InstallDir "xylem.exe"
    if (Test-Path $target) {
        $stamp = Get-Date -Format "yyyyMMddHHmmss"
        Move-Item $target "$target.bak-$stamp" -Force
    }
    Copy-Item $exe $target -Force

    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if (-not $userPath) { $userPath = "" }
    if (($userPath -split ";") -notcontains $InstallDir) {
        $newPath = if ($userPath.TrimEnd(";")) { "$($userPath.TrimEnd(';'));$InstallDir" } else { $InstallDir }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        Say "[ok] 已把 $InstallDir 加入用户 PATH（新开终端生效）"
    }

    Ok "已安装: $target"
    Say ""
    Say "下一步:"
    Say "  xylem version                       # 确认版本"
    Say "  xylem serve                         # 启动网关（:10178）"
    Say "  xylem                              # TUI：选择 Agent 与模型"
} finally {
    Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}
