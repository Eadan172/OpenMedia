@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"

set "APP=%~dp0openmedia.exe"
if not exist "%APP%" set "APP=%~dp0dist\openmedia.exe"
if not exist "%APP%" (
  echo [ERROR] openmedia.exe not found next to start.cmd.
  echo Please extract the whole ZIP package first, then run start.cmd again.
  echo If this is the source folder, build it first:
  echo     go build -trimpath -o dist\openmedia.exe .\cmd\app
  echo.
  pause
  exit /b 1
)

echo Starting OpenMedia, the browser will open in about 1 second...
echo If the browser does not open, visit http://127.0.0.1:8765/ manually.

start "" "%APP%"
