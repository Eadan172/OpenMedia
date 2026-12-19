#Requires -Version 5.1
<#
.SYNOPSIS
    启动 OpenMedia 本地服务。

.PARAMETER Addr
    监听地址，必须是回环地址，默认 127.0.0.1:8765。

.PARAMETER DataDir
    数据目录（SQLite、设置），默认使用 %APPDATA%\OpenMedia。

.PARAMETER OpenBrowser
    启动后自动打开默认浏览器。

.EXAMPLE
    .\scripts\run-windows.ps1 -OpenBrowser
#>

param(
    [string]$Addr = '127.0.0.1:8765',
    [string]$DataDir = (Join-Path $env:APPDATA 'OpenMedia'),
    [switch]$OpenBrowser
)

$ErrorActionPreference = 'Stop'

$projectRoot = Split-Path -Parent $PSScriptRoot
Push-Location $projectRoot
try {
    $exe = Join-Path $projectRoot 'dist\openmedia.exe'
    $webDir = Join-Path $projectRoot 'web'

    if (-not (Test-Path (Join-Path $webDir 'index.html'))) {
        throw "未找到界面文件：$webDir\index.html"
    }

    if (-not (Get-Command 'yt-dlp' -ErrorAction SilentlyContinue)) {
        Write-Warning '未在 PATH 中找到 yt-dlp，解析与下载功能将不可用。可先运行 .\scripts\install-windows.ps1'
    }
    if (-not (Get-Command 'ffmpeg' -ErrorAction SilentlyContinue)) {
        Write-Warning '未在 PATH 中找到 FFmpeg，分离音视频将无法合并。'
    }

    if ($OpenBrowser) {
        Start-Job -ScriptBlock {
            param($url)
            Start-Sleep -Seconds 2
            Start-Process $url
        } -ArgumentList "http://$Addr/" | Out-Null
    }

    if (Test-Path $exe) {
        Write-Host "启动：$exe" -ForegroundColor Cyan
        & $exe -addr $Addr -data $DataDir -web $webDir
    }
    else {
        Write-Host '未找到 dist\openmedia.exe，改用 go run 启动。' -ForegroundColor Yellow
        go run ./cmd/app -addr $Addr -data $DataDir -web $webDir
    }
}
finally {
    Pop-Location
}
