# Win7 单文件安装启动器

`YX-DAQ-win7-Setup.exe` 用于绕过 NSIS 在部分机器上无法写 `%TEMP%` 的问题：

1. 将内嵌的 NSIS 安装包释放到可写目录（优先 `%LocalAppData%\YX-DAQ-Setup`，
   失败则尝试启动器所在目录）；
2. 把 `TEMP`/`TMP` 指向该目录；
3. 启动安装包。

## 构建

先在 `src/win7/electron` 生成 NSIS 安装包，再运行：

```powershell
powershell -ExecutionPolicy Bypass -File src/win7/setupboot/scripts/build-setup-boot.ps1
```

产物：`src/win7/electron/dist/YX-DAQ-win7-Setup.exe`。

`yx-daq-installer.exe` 是构建时复制的内嵌安装包，已在 `.gitignore` 中忽略，不提交。
本目录是独立 Go module，根模块的 `go build ./...` 不会包含它。
