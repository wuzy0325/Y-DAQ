; 安装前强制结束正在运行的旧版本，避免 Electron 的退出确认阻止 NSIS 关闭应用。
!macro customInit
  nsExec::Exec 'taskkill /F /IM "YX-DAQ-win7.exe" /T'
  Pop $0
!macroend
