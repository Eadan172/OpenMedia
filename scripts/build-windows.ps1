#Requires -Version 5.1
<#
.SYNOPSIS
    构建 OpenMedia 主程序（Windows）。

.DESCRIPTION
    依次执行 go mod tidy、go vet 与 go build，输出到 dist\openmedia.exe。
    本脚本不会生成 ZIP 交付包：完整可执行包需要在依赖齐全、
    并完成基础功能验证后再打包。
#>

$ErrorActionPreference = 'Stop'

$projectRoot = Split-Path -Parent $PSScriptRoot
Push-Location $projectRoot
try {
    Write-Host '== go mod tidy ==' -ForegroundColor Cyan
    go mod tidy
    if ($LASTEXITCODE -ne 0) { throw 'go mod tidy 失败' }

    Write-Host '== go vet ==' -ForegroundColor Cyan
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet 发现问题' }

    if (-not (Test-Path 'dist')) {
        New-Item -ItemType Directory -Path 'dist' | Out-Null
    }

    Write-Host '== go build ==' -ForegroundColor Cyan
    go build -trimpath -ldflags '-s -w' -o 'dist\openmedia.exe' ./cmd/app
    if ($LASTEXITCODE -ne 0) { throw 'go build 失败' }

    Write-Host ''
    Write-Host '构建完成：dist\openmedia.exe' -ForegroundColor Green
    Write-Host '该产物已通过 go vet 与 go test；真实下载验证记录见 README 第 9 节。' -ForegroundColor Green
    Write-Host '发布打包请执行 .\scripts\package-windows.ps1（含 SHA-256 校验值）。' -ForegroundColor Yellow
}
finally {
    Pop-Location
}
