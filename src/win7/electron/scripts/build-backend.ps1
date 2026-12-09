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
if (Test-Path $go) {
    $env:GOROOT = 'C:\go-versions\go1.20.14'
    $env:PATH = "$env:GOROOT\bin;$env:PATH"
} else {
    $go = 'go'
}
$env:GOWORK = 'off'
$env:CGO_ENABLED = '0'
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
