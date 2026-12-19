#Requires -Version 5.1
<#
.SYNOPSIS
    安装 OpenMedia 在 Windows 上的运行依赖（Go、yt-dlp、FFmpeg）。

.DESCRIPTION
    仅在你本机安装外部工具，不随 OpenMedia 分发任何第三方二进制。
    许可证提示：
      - yt-dlp 源码为 Unlicense，但官方 PyInstaller 构建的可执行文件属于 GPLv3+ 组合作品；
      - FFmpeg 的许可取决于构建选项（LGPL-2.1+ 或 GPL）。
    详见项目根目录 THIRD_PARTY_LICENSES.md 与 docs/LICENSE_GUIDE.md。

.NOTES
    如果 winget 包 ID 在你的系统不可用，请按官方安装说明安装，
    不要从不明来源下载可执行文件。
#>

$ErrorActionPreference = 'Stop'

function Test-CommandAvailable {
    param([string]$Name)
    return [bool](Get-Command $Name -ErrorAction SilentlyContinue)
}

Write-Host '== OpenMedia 依赖安装（Windows） ==' -ForegroundColor Cyan

if (-not (Test-CommandAvailable 'winget')) {
    Write-Error '未找到 winget。请先安装“应用安装程序”，或按官方说明手动安装 Go、yt-dlp、FFmpeg。'
}

$packages = @(
    @{ Id = 'GoLang.Go'; Name = 'Go'; Command = 'go' },
    @{ Id = 'yt-dlp.yt-dlp'; Name = 'yt-dlp'; Command = 'yt-dlp' },
    @{ Id = 'Gyan.FFmpeg'; Name = 'FFmpeg'; Command = 'ffmpeg' }
)

foreach ($package in $packages) {
    if (Test-CommandAvailable $package.Command) {
        Write-Host "[跳过] $($package.Name) 已可用" -ForegroundColor Green
        continue
    }
    Write-Host "[安装] $($package.Name)（$($package.Id)）" -ForegroundColor Yellow
    winget install --id $package.Id -e --accept-source-agreements --accept-package-agreements
    if ($LASTEXITCODE -ne 0) {
        Write-Warning "$($package.Name) 安装未成功，请按官方文档手动安装。"
    }
}

Write-Host ''
Write-Host '== 版本检查（需要重新打开终端后 PATH 才生效） ==' -ForegroundColor Cyan
$versionArgs = @{
    'go'     = 'version'
    'yt-dlp' = '--version'
    'ffmpeg' = '-version'
}
foreach ($command in @('go', 'yt-dlp', 'ffmpeg')) {
    if (Test-CommandAvailable $command) {
        & $command $versionArgs[$command] 2>&1 | Select-Object -First 1
    }
    else {
        Write-Warning "$command 仍不可用，请重新打开终端或手动检查 PATH。"
    }
}

Write-Host ''
Write-Host '下一步：' -ForegroundColor Cyan
Write-Host '  1. 打开新的 PowerShell 窗口'
Write-Host '  2. 在项目根目录执行 .\scripts\build-windows.ps1'
Write-Host '  3. 执行 .\scripts\run-windows.ps1 -OpenBrowser'
