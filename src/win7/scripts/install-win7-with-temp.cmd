@echo off
setlocal
set "HERE=%~dp0"
set "TEMP=%HERE%yx-daq-temp"
set "TMP=%TEMP%"
if not exist "%TEMP%" mkdir "%TEMP%" >nul 2>&1
if not exist "%TEMP%" (
  echo Failed to create a writable temp folder:
  echo   %TEMP%
  echo Please run this script from a writable folder, or use the portable ZIP.
  pause
  exit /b 1
)
set "SETUP="
for %%F in ("%HERE%*win7*installer.exe") do if not defined SETUP set "SETUP=%%~fF"
if not defined SETUP for %%F in ("%HERE%*installer.exe") do if not defined SETUP set "SETUP=%%~fF"
if not defined SETUP (
  echo Installer not found next to this script.
  echo Put this .cmd file in the same folder as the installer.
  pause
  exit /b 1
)
echo Temp folder: %TEMP%
echo Starting installer: %SETUP%
"%SETUP%" %*
