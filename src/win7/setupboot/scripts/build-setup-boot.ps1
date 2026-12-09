<#
.SYNOPSIS
  构建单文件 Win7 安装启动器（内嵌 NSIS 安装包，自动设置可写 TEMP）。
#>
[CmdletBinding()]
param(
    [string]$GoExe = "C:\go-versions\go1.20.14\bin\go.exe"
)

$ErrorActionPreference = "Stop"
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$projectDir = Split-Path -Parent $here
$electronDir = Join-Path $here "..\..\electron"
$installer = Join-Path $electronDir "dist\yx-daq-0.1.0-win7.1-amd64-installer.exe"
$embedded = Join-Path $projectDir "yx-daq-installer.exe"
$output = Join-Path $electronDir "dist\YX-DAQ-win7-Setup.exe"

if (-not (Test-Path $GoExe)) { throw "未找到 Go 1.20.14: $GoExe" }
if (-not (Test-Path $installer)) { throw "未找到 NSIS 安装包: $installer" }
Copy-Item -LiteralPath $installer -Destination $embedded -Force

$env:GOROOT = Split-Path -Parent (Split-Path -Parent $GoExe)
$env:PATH = "$env:GOROOT\bin;$env:PATH"
$env:GOWORK = "off"
$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"

Push-Location $projectDir
try {
    & $GoExe build -trimpath -buildvcs=false -ldflags "-H windowsgui -s -w" -o $output .
} finally {
    Pop-Location
}
Write-Host "单文件安装启动器: $output" -ForegroundColor Green
