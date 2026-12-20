#Requires -Version 5.1
<#
.SYNOPSIS
    构建 OpenMedia v1.3 发布包（Windows）。

.DESCRIPTION
    生成两个 ZIP：
      1. OpenMedia-v1.3.0-portable-windows-amd64.zip  便携包（exe + web + runtime + 许可证 + start.cmd）
      2. OpenMedia-MVP-v1.3.0-source.zip              源码包（cmd/internal/web/scripts/docs + go.mod/go.sum）
    并输出 SHA256SUMS.txt。

    便携包的 runtime/ 目录用于隔离携带 yt-dlp 与 FFmpeg：
      - 通过 -RuntimeSource 指定包含 yt-dlp.exe 与 ffmpeg/ffprobe 的本地目录；
      - 未指定时生成不含 runtime/ 的包，用户需自行安装依赖。

.NOTES
    便携包内含 yt-dlp 官方 PyInstaller 构建（GPLv3+）与 GPL 构建的 FFmpeg，
    因此整个便携包按 GPLv3+ 附带义务分发：licenses/ 目录包含 GPLv3 全文、
    yt-dlp 第三方许可证、FFmpeg 许可证与源代码获取说明。
    源码包不包含任何第三方二进制。
#>

param(
    [string]$Version = '1.3.0',
    [string]$RuntimeSource = $env:OPENMEDIA_RUNTIME_SRC
)

$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem

    # 使用 .NET ZipArchive 手动写入，确保条目分隔符为 "/"（ZIP 规范要求，
    # Compress-Archive 在 Windows PowerShell 5 会写入反斜杠）。
    function Write-Zip {
        param([string]$SourceDir, [string]$ZipPath)
        $sourceFull = (Resolve-Path -LiteralPath $SourceDir).Path.TrimEnd('\')
        $stream = [System.IO.File]::Create($ZipPath)
        $archive = New-Object System.IO.Compression.ZipArchive($stream, [System.IO.Compression.ZipArchiveMode]::Create)
        try {
            Get-ChildItem -LiteralPath $sourceFull -Recurse -File | ForEach-Object {
                $relative = $_.FullName.Substring($sourceFull.Length).TrimStart('\').Replace('\', '/')
                $entry = $archive.CreateEntry($relative, [System.IO.Compression.CompressionLevel]::Optimal)
                $entryStream = $entry.Open()
                $fileStream = [System.IO.File]::OpenRead($_.FullName)
                try { $fileStream.CopyTo($entryStream) } finally { $fileStream.Dispose(); $entryStream.Dispose() }
            }
        }
        finally {
            $archive.Dispose()
            $stream.Dispose()
        }
    }

    Write-Host '== go vet / go test / go build ==' -ForegroundColor Cyan
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet 失败' }
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw 'go test 失败' }

    go build -trimpath -ldflags '-s -w -H windowsgui' -o 'dist\openmedia.exe' ./cmd/app
    if ($LASTEXITCODE -ne 0) { throw 'go build 失败' }

    $release = Join-Path $root 'dist\release'
    if (Test-Path $release) { Remove-Item -Recurse -Force $release }
    New-Item -ItemType Directory -Path $release | Out-Null

    # 便携运行包
    $runtimeName = "OpenMedia-v$Version-portable-windows-amd64"
    $runtimeStage = Join-Path $release $runtimeName
    New-Item -ItemType Directory -Path $runtimeStage | Out-Null
    Copy-Item 'dist\openmedia.exe' $runtimeStage
    Copy-Item 'web' $runtimeStage -Recurse
    Copy-Item 'docs' $runtimeStage -Recurse
    Copy-Item 'scripts' $runtimeStage -Recurse
    Copy-Item 'licenses' $runtimeStage -Recurse
    Copy-Item 'start.cmd' $runtimeStage
    foreach ($file in @('LICENSE', 'NOTICE', 'THIRD_PARTY_LICENSES.md', 'README.md')) {
        Copy-Item $file $runtimeStage
    }

    if ($RuntimeSource) {
        $runtimeDir = Join-Path $runtimeStage 'runtime'
        New-Item -ItemType Directory -Path $runtimeDir | Out-Null

        $ytdlp = Join-Path $RuntimeSource 'yt-dlp.exe'
        if (-not (Test-Path -LiteralPath $ytdlp)) {
            throw "RuntimeSource 中未找到 yt-dlp.exe：$RuntimeSource"
        }
        Copy-Item $ytdlp $runtimeDir

        $ffmpeg = Get-ChildItem -LiteralPath $RuntimeSource -Filter ffmpeg.exe -Recurse -File | Select-Object -First 1
        if (-not $ffmpeg) {
            throw "RuntimeSource 中未找到 ffmpeg.exe：$RuntimeSource"
        }
        # 只内置 ffmpeg（应用运行必需）；ffprobe 体积与 ffmpeg 相当，默认不打包。
        Copy-Item $ffmpeg.FullName $runtimeDir

        # 记录构建配置，便于核对 GPL 义务与编解码能力。
        & $ffmpeg.FullName -version 2>&1 | Set-Content -Path (Join-Path $runtimeDir 'FFmpeg-BUILD-INFO.txt') -Encoding UTF8
        Write-Host '已内置 runtime/：yt-dlp、FFmpeg' -ForegroundColor Green
    }
    else {
        Write-Warning '未提供 -RuntimeSource，便携包将不含 runtime/，用户需自行安装 yt-dlp 与 FFmpeg。'
    }

    $runtimeZip = Join-Path $release "$runtimeName.zip"
    Write-Zip -SourceDir $runtimeStage -ZipPath $runtimeZip

    # 源码包（不含第三方二进制）
    $sourceName = "OpenMedia-MVP-v$Version-source"
    $sourceStage = Join-Path $release $sourceName
    New-Item -ItemType Directory -Path $sourceStage | Out-Null
    foreach ($dir in @('cmd', 'internal', 'web', 'scripts', 'docs', 'licenses')) {
        Copy-Item $dir $sourceStage -Recurse
    }
    Copy-Item 'start.cmd' $sourceStage
    foreach ($file in @('LICENSE', 'NOTICE', 'THIRD_PARTY_LICENSES.md', 'README.md', 'go.mod', 'go.sum')) {
        Copy-Item $file $sourceStage
    }
    $sourceZip = Join-Path $release "$sourceName.zip"
    Write-Zip -SourceDir $sourceStage -ZipPath $sourceZip

    Remove-Item -Recurse -Force $runtimeStage, $sourceStage

    # 校验值
    $sums = @()
    foreach ($zip in @($runtimeZip, $sourceZip)) {
        $hash = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLower()
        $name = Split-Path $zip -Leaf
        $sums += "$hash  $name"
    }
    $sumsFile = Join-Path $release 'SHA256SUMS.txt'
    [System.IO.File]::WriteAllLines($sumsFile, $sums, (New-Object System.Text.UTF8Encoding($false)))

    Write-Host ''
    Write-Host "便携包：$runtimeZip" -ForegroundColor Green
    Write-Host "源码包：$sourceZip" -ForegroundColor Green
    $sums | ForEach-Object { Write-Host $_ }
}
finally {
    Pop-Location
}
