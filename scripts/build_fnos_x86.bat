@echo off
setlocal
powershell.exe -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%~dp0build_fnos_x86.ps1" %*
set "CROON_BUILD_EXIT=%ERRORLEVEL%"
if "%~1"=="" pause
exit /b %CROON_BUILD_EXIT%
