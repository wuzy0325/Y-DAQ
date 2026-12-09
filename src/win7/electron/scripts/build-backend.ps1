$ErrorActionPreference = 'Stop'

$electronDir = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$srcRoot = (Resolve-Path (Join-Path $electronDir '..\..')).Path
$frontendDir = Join-Path $srcRoot 'frontend'
$backendDir = Join-Path $electronDir 'backend'
$backendExe = Join-Path $backendDir 'yx-daq-backend.exe'

Write-Host '[1/3] 构建前端（Vite production）' -ForegroundColor Cyan
Push-Location $frontendDir
try {
    npm run build
    if ($LASTEXITCODE -ne 0) { throw "前端构建失败，退出码 $LASTEXITCODE" }
} finally {
    Pop-Location
}

Write-Host '[2/3] 使用 Go 1.20.14 构建 Win7 后端' -ForegroundColor Cyan
$go = 'C:\go-versions\go1.20.14\bin\go.exe'
if (-not (Test-Path $go)) {
    throw "未找到 Go 1.20.14: $go。请先运行 src/win7/scripts/install-go1.20.14.ps1"
}
$goVersion = (& $go version) -join ' '
if ($goVersion -notmatch 'go1\.20\.14') {
    throw "Win7 构建必须使用 Go 1.20.14，当前: $goVersion"
}
$env:GOROOT = 'C:\go-versions\go1.20.14'
$env:PATH = "$env:GOROOT\bin;$env:PATH"
$env:GOWORK = 'off'
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
New-Item -ItemType Directory -Force -Path $backendDir | Out-Null
Push-Location $srcRoot
try {
    & $go build -trimpath -buildvcs=false -ldflags '-s -w' -o $backendExe .
    if ($LASTEXITCODE -ne 0) { throw "后端构建失败，退出码 $LASTEXITCODE" }
} finally {
    Pop-Location
}
if (-not (Test-Path $backendExe)) { throw "后端产物不存在: $backendExe" }

Write-Host '[3/3] 完成' -ForegroundColor Green
Write-Host "后端: $backendExe"
Write-Host "下一步: npm run dist:win7（生成 NSIS 安装包）"
