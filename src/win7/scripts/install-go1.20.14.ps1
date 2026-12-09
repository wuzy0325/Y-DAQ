<#
.SYNOPSIS
  安装 Go 1.20.14（最后支持 Windows 7 的 Go 版本）到独立目录，不污染系统 Go 安装。
#>
[CmdletBinding()]
param(
    [string]$InstallDir = "C:\go-versions\go1.20.14",
    [string]$Version = "1.20.14"
)

$ErrorActionPreference = "Stop"
if ($Version -ne "1.20.14") { throw "本脚本仅支持 Go 1.20.14（最后支持 Win7 的版本）" }
$expectedSha256 = "0E0D0190406EAD891D94ECF00F961BB5CFA15DDD47499D2649F12EEE80AEE110"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$sources = @(
    "https://golang.google.cn/dl/go$Version.windows-amd64.zip",
    "https://go.dev/dl/go$Version.windows-amd64.zip",
    "https://mirrors.aliyun.com/golang/go$Version.windows-amd64.zip"
)

$zip = Join-Path $env:TEMP "go$Version.windows-amd64.zip"

if (Test-Path (Join-Path $InstallDir "bin\go.exe")) {
    Write-Host "[skip] Go $Version already installed at $InstallDir" -ForegroundColor Yellow
    & (Join-Path $InstallDir "bin\go.exe") version
    return
}

$downloaded = $false
foreach ($url in $sources) {
    Write-Host "[try ] download $url" -ForegroundColor Cyan
    try {
        Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing -TimeoutSec 120
        $downloaded = $true
        Write-Host "[ok   ] downloaded" -ForegroundColor Green
        break
    } catch {
        Write-Host "[fail] $($_.Exception.Message)" -ForegroundColor Yellow
    }
}
if (-not $downloaded) { throw "all mirrors failed" }
$actualSha256 = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash
if ($actualSha256 -ne $expectedSha256) {
    Remove-Item -LiteralPath $zip -Force
    throw "Go 安装包 SHA256 校验失败: 期望 $expectedSha256，实际 $actualSha256"
}

$tempExtract = Join-Path $env:TEMP "go$Version-extract"
if (Test-Path $tempExtract) { Remove-Item -LiteralPath $tempExtract -Recurse -Force }
Expand-Archive -Path $zip -DestinationPath $tempExtract -Force
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
Copy-Item -Path (Join-Path $tempExtract "go\*") -Destination $InstallDir -Recurse -Force
Remove-Item -LiteralPath $tempExtract -Recurse -Force
Remove-Item -LiteralPath $zip -Force

& (Join-Path $InstallDir "bin\go.exe") version
Write-Host "Go $Version installed at $InstallDir" -ForegroundColor Green
