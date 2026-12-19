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

if not exist "%~dp0runtime\yt-dlp.exe" echo [WARN] runtime\yt-dlp.exe missing, falling back to yt-dlp in PATH.
if not exist "%~dp0runtime\ffmpeg.exe" echo [WARN] runtime\ffmpeg.exe missing, falling back to FFmpeg in PATH.

echo Starting OpenMedia, the browser will open in about 3 seconds...
echo If the browser does not open, visit http://127.0.0.1:8765/ manually.

start "" /b powershell -NoProfile -WindowStyle Hidden -Command "Start-Sleep -Seconds 3; Start-Process 'http://127.0.0.1:8765/'"

"%APP%" -addr 127.0.0.1:8765 -web "%~dp0web" -data "%~dp0data" -output "%~dp0downloads"

echo.
echo OpenMedia has stopped. Press any key to close this window.
pause >nul
