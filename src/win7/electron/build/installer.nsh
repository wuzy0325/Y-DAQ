; 安装前先请求应用后端优雅退出；旧版本没有该接口时再强制结束进程。
; 这样不会触发 Electron 的“退出确认”而卡住 NSIS。
!macro customInit
  Delete "$TEMP\yx-quit.txt"
  inetc::get "http://127.0.0.1:18181/api/quit" "$TEMP\yx-quit.txt" /TIMEOUT 3000 /end
  Pop $0
  Sleep 1500
  nsExec::Exec 'taskkill /F /IM "YX-DAQ-win7.exe" /T'
  Pop $0
!macroend

; 覆盖 electron-builder 默认的“应用无法关闭”重试循环：
; 不再弹窗阻塞安装，直接强制结束旧进程后继续。
!macro customCheckAppRunning
  nsExec::Exec 'taskkill /F /IM "YX-DAQ-win7.exe" /T'
  Pop $0
  Sleep 1000
!macroend

