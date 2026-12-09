# YX-DAQ Windows 7 LTS

本分支 `lts/win7` 面向 **Windows 7 SP1 x64** 构建 YX-DAQ（安装包已生成，真机验证待执行）。业务层（采集/设备/运动/三孔/五孔/皮托管/存储）**完全复用**，仅替换桌面运行时。

## 1. 技术栈

| 组件 | 主线 | Win7 分支 | 原因 |
|---|---|---|---|
| Go | 1.25+ | **1.20.14** | Go 1.21 起官方不再支持 Win7 |
| 桌面框架 | Wails v3 | **Electron 22.3.27** | Wails v3/WebView2 依赖 Win10+ |
| 前端 ↔ 后端 | Wails Bindings | **HTTP JSON-RPC + WebSocket** | 保留原 Vue 页面与 Store |
| 日志 | `log/slog` | `golang.org/x/exp/slog` | Go 1.20 无标准库 slog |
| 打包 | Wails NSIS | **electron-builder NSIS x64** | 与 Electron 22 配套 |

Electron 22.3.27 是最后支持 Win7 的主版本（Chromium 108）。该分支是长期 LTS，升级桌面框架前必须重新验证 Win7。Wails API 兼容层只保留源码调用形状，`go.mod` 不依赖 Wails。

## 2. 架构

```
Electron 22 主进程 (src/win7/electron/main.cjs)
  ├─ 启动 Go 后端 yx-daq-backend.exe (127.0.0.1:18181)
  ├─ 加载后端内嵌的前端 dist
  └─ IPC：文件对话框、打开独立窗口、退出确认
                │
      HTTP JSON-RPC (/api/rpc) + WebSocket (/api/events)
                │
Go 后端 (src/main.go + src/win7/server)
  ├─ 反射调用原 Wails Service 方法（零业务重写）
  ├─ WebSocket 广播原 Wails 事件（daq:data-snapshot 等）
  └─ Wails 兼容层 (src/internal/wailscompat)
       ├─ App.Event.Emit → WebSocket
       ├─ Dialog → Electron IPC 对话框
       └─ Window.NewWithOptions → Electron 新窗口
```

前端绑定文件保持 Wails 生成物不变；`@wailsio/runtime` 在 Win7 分支被 Vite 别名到
`src/frontend/src/win7/runtime.ts`：

- `Call.ByID(id, ...args)` → `POST /api/rpc`
- `Events.On/Off` → `WebSocket /api/events`（带 lastEventId 断线补发）
- `Create.*` → 保持生成代码的返回类型构造

绑定数字 ID 与方法名映射由 `src/win7/scripts/gen-rpc-map.mjs` 生成，提交在
`src/frontend/src/win7/rpcMap.ts`。**重新生成绑定后必须重新运行该脚本。**


### 2.1 安装包报 “Error writing temporary file”

这是 NSIS 安装器无法写入当前用户 `%TEMP%` 导致的，不是安装包损坏。任选一种：

- **推荐**：运行 `YX-DAQ-win7-Setup.exe`。单文件启动器会自动选择可写目录、设置 `TEMP`/`TMP`，再启动内嵌安装包。
- 使用 `install-win7-with-temp.cmd`（与安装包同目录）启动；脚本把 TEMP 指向安装包目录下的 `yx-daq-temp`。
- 使用免安装 ZIP：解压后直接运行 `YX-DAQ-win7.exe`，不使用 `%TEMP%`。

详见 [安装说明.txt](安装说明.txt)。

> 升级安装会在开始前强制结束正在运行的 `YX-DAQ-win7.exe`，避免 Electron 的退出确认阻塞 NSIS。安装前请先保存测试数据。

## 3. 构建

### 3.1 一次性准备

```powershell
powershell -ExecutionPolicy Bypass -File src/win7/scripts/install-go1.20.14.ps1
cd src/win7/electron
npm install
```

> 国内网络可设置 `ELECTRON_MIRROR=https://npmmirror.com/mirrors/electron/` 和
> `ELECTRON_BUILDER_BINARIES_MIRROR=https://npmmirror.com/mirrors/electron-builder-binaries/`。

### 3.2 生成安装包

```powershell
cd src/win7/electron
npm run dist:win7
```

产物：

- `src/win7/electron/dist/YX-DAQ-win7-Setup.exe`（**推荐**，自动处理 TEMP）
- `src/win7/electron/dist/yx-daq-<version>-amd64-installer.exe`
- `src/win7/electron/dist/win-unpacked/`（免安装目录）

`dist:win7` 会依次执行：

1. `src/frontend` 的 `npm run build`
2. 用 Go 1.20.14 构建 `src/win7/electron/backend/yx-daq-backend.exe`（内嵌前端 dist）
3. `electron-builder --win nsis --x64`
4. `src/win7/setupboot` 构建单文件启动器（内嵌 NSIS 安装包）

### 3.3 仅构建/调试后端

```powershell
$env:GOROOT='C:\go-versions\go1.20.14'
$env:PATH="$env:GOROOT\bin;$env:PATH"
$env:GOWORK='off'
cd src
go build -o win7/electron/backend/yx-daq-backend.exe .
./win7/electron/backend/yx-daq-backend.exe
# 浏览器打开 http://127.0.0.1:18181 可直接调试前端（无 Electron 时对话框不可用）
```

## 4. Windows 7 运行前提

- Windows 7 **SP1 x64**
- 安装 SHA-2 代码签名支持补丁（KB4474419/KB4490628）及 KB2533623
- 安装 VC++ 2015-2019 运行库（Electron 22 依赖）
- 安装包未做代码签名（`signAndEditExecutable: false`），SmartScreen 可能提示

## 5. 验证状态

- Go 1.20.14：`go build ./...`、`go test ./internal/... ./win7/...`、`go test -race ./win7/server` 全部通过
- 前端：`vue-tsc --noEmit`、495 项 Vitest、Vite production build 通过
- 后端：`/api/health`、`/api/rpc`（客户端头 + 同源校验）、WebSocket 事件、静态资源 smoke test 通过
- Electron 28（本机 Win11 用于验证 shell/前端）：页面加载、路由、设置弹窗、设备表格、IPC 注入均通过
- Electron 22 在 Win11 24H2 本机会启动崩溃（`0xc0000005`），**Win7 SP1 x64 真机验证待执行**
- 单文件安装启动器（管理员权限，自动处理 TEMP 并结束旧进程）
  - 文件：`YX-DAQ-win7-Setup-Admin.exe`（103,266,304 bytes）
  - SHA256：`48BE8EC49DA24CF73E25B75AD3718549C0FD4B5A1A829224962315D627A36DDB`
  - 本机 `/S /D=<临时目录>` 安装通过，安装后后端 `/api/health` 通过
- NSIS 安装包已构建成功（未签名）
  - 文件：`yx-daq-0.1.0-win7.1-amd64-installer.exe`（101,593,336 bytes）
  - SHA256：`07A7C1B2E7178EF1AC1FDAF49D7E74DAC8A08794E01D2952115D5892BD24A532`
  - 本机 `/S /D=<临时目录>` 静默安装通过，安装目录包含 `YX-DAQ-win7.exe` 与
    `resources/backend/yx-daq-backend.exe`
- 免安装 ZIP（用于 `%TEMP%` 不可写的环境）
  - 文件：`YX-DAQ-win7-0.1.0-win7.1-win.zip`（98,023,553 bytes）
  - SHA256：`1DC4C65F6B70030C73C48FDF9CF21DAC19DE871CD193FD21E02FE96D4C8E4735`

## 6. 维护约定

- 平台层文件不要与主线合并：`src/main.go`、`src/win7/**`、`src/frontend/src/win7/**`、
  `src/frontend/vite.config.ts`/`tsconfig.json` 的别名、`go.mod` 的 Go 1.20 与 `x/exp/slog`。
- 业务修复先在 `main` 完成，再按 `docs/win7/SYNC-STATE.md` 规则移植。
- 不整体 merge `main`；Wails/WebView2/新 Go 工具链升级默认排除。
- 新增 Service 方法时，需重新生成 bindings、运行 RPC 映射脚本，并在 Win7 分支验证。
