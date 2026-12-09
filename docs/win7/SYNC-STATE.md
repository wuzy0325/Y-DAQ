# Win7 同步台账

> 本文件是 `lts/win7` 与 `main` 的同步事实来源。同步前先读，完成后更新。

## 基线

- 分支：`lts/win7`
- 来源：`main` @ `e879484`（皮托管模块 + 审查修复）
- 平台层：Go 1.20.14 + Electron 22.3.27 + HTTP/WebSocket
- 业务层：与 `main` 同一套 `internal/` 业务包

## 不可合并的主线内容

以下路径/主题属于 Win7 平台层，禁止从 `main` 整体 merge：

- `src/main.go`（HTTP 后端入口）
- `src/win7/**`（HTTP 服务、Electron shell、构建脚本）
- `src/internal/wailscompat/**`（Wails API 兼容层）
- `src/frontend/src/win7/**`（Wails Runtime 兼容层、RPC 映射）
- `src/frontend/vite.config.ts`、`src/frontend/tsconfig.json` 的 `@wailsio/runtime` 别名
- `src/go.mod` 的 `go 1.20` 与 `x/exp/slog`（不依赖 Wails 模块）
- `src/internal/**` 中仅因 Go 1.20 修改的 `log/slog` 导入、`min/max`、`b.Loop` 测试兼容

## 同步规则

1. 业务修复先在 `main` 完成。
2. 与平台层无关且 Go 1.20 兼容的提交，可 `git cherry-pick -x <sha>`。
3. 混有 Wails/WebView2/Go 1.21+ API/依赖升级的提交，人工移植业务部分并记录来源 SHA。
4. 不整体 merge `main`，不用目录复制同步。
5. 每次同步后必须执行：
   - `go build ./...`、`go test ./internal/... ./win7/...`、`go test -race ./win7/server`（Go 1.20.14）
   - `npm run build`、`npx vitest run --pool=threads`
   - `npm run dist:win7`
   - 有 Win7 真机时安装并启动验证
6. 重新生成 Wails bindings 后必须运行 `node src/win7/scripts/gen-rpc-map.mjs`。

## 同步记录

| 日期 | main SHA | 方式 | 内容 | 验证 |
|---|---|---|---|---|
| 2026-12-09 | `e879484` | 新建分支 + 平台层改造 | 首次 Win7 基线：HTTP/WebSocket、Electron 22、Go 1.20.14、NSIS | Go 1.20 全部测试 + race；前端 495 测试；后端 smoke；Electron 28 shell smoke；Win7 真机待验证 |
| 2026-12-09 | `e879484` | 评审修复 | WebSocket 替代 SSE、同源/客户端头校验、对话框聚焦去重、窗口关闭回收、优雅退出、移除 Wails 依赖、构建脚本校验 | Go 1.20 全量 + race；前端 typecheck/495 测试/build；Electron 28 UI；静默安装；Electron 22 Win7 真机待验证 |
