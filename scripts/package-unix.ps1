#Requires -Version 5.1
<#
.SYNOPSIS
    生成 macOS（.app）与 Linux（.tar.gz）发布包。

.DESCRIPTION
    在 Windows 上交叉编译 darwin/linux 二进制，并把 yt-dlp 与 FFmpeg 打进包内，
    解压后双击图标即可使用，无需安装依赖。

    运行时来源：
      - 通过 -RuntimeSource 指定一个目录，内含
        yt-dlp-macos、yt-dlp-linux、ffmpeg-darwin-x64.gz、ffmpeg-linux-x64.gz；
      - 未指定时自动从官方发布页下载到临时缓存目录。

    产物：
      dist\release\OpenMedia-v<版本>-macos-amd64.tar.gz
      dist\release\OpenMedia-v<版本>-linux-amd64.tar.gz

.NOTES
    打包使用自写的 ustar 写入器，确保二进制在 macOS/Linux 解压后保留 0755 权限位；
    macOS 应用未签名，首次打开需右键→打开，或执行
      xattr -dr com.apple.quarantine /Applications/OpenMedia.app
#>

param(
    [ValidateSet('macos', 'linux', 'all')]
    [string]$Platform = 'all',
    [string]$Version = '1.3.0',
    [string]$RuntimeSource = $env:OPENMEDIA_UNIX_RUNTIME_SRC
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    Add-Type -AssemblyName System.Drawing
    $release = Join-Path $root 'dist\release'
    New-Item -ItemType Directory -Force -Path $release | Out-Null
    $cache = Join-Path $env:TEMP 'openmedia-unix-runtime'
    New-Item -ItemType Directory -Force -Path $cache | Out-Null

    function Get-RuntimeFile {
        param([string]$Name, [string]$Url)
        $local = Join-Path $cache $Name
        if (Test-Path -LiteralPath $local) { return $local }
        if ($RuntimeSource) {
            $candidate = Join-Path $RuntimeSource $Name
            if (-not (Test-Path -LiteralPath $candidate)) {
                throw "RuntimeSource 中缺少 $Name：$RuntimeSource"
            }
            return $candidate
        }
        Write-Host "下载 $Name ..." -ForegroundColor Yellow
        Invoke-WebRequest -Uri $Url -OutFile $local -UseBasicParsing
        return $local
    }

    function Expand-Gzip {
        param([string]$Source, [string]$Target)
        $inFile = [System.IO.File]::OpenRead($Source)
        try {
            $gz = New-Object System.IO.Compression.GZipStream($inFile, [System.IO.Compression.CompressionMode]::Decompress)
            try {
                $output = [System.IO.File]::Create($Target)
                try { $gz.CopyTo($output) } finally { $output.Dispose() }
            } finally { $gz.Dispose() }
        } finally { $inFile.Dispose() }
    }

    function Write-Png {
        param([string]$Source, [string]$Target, [int]$Size)
        $image = [System.Drawing.Image]::FromFile($Source)
        try {
            $side = [Math]::Min($image.Width, $image.Height)
            $crop = New-Object System.Drawing.Rectangle(
                [int](($image.Width - $side) / 2), [int](($image.Height - $side) / 2), $side, $side)
            $bitmap = New-Object System.Drawing.Bitmap($Size, $Size, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
            try {
                $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
                try {
                    $graphics.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
                    $graphics.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
                    $graphics.DrawImage($image, (New-Object System.Drawing.Rectangle(0, 0, $Size, $Size)), $crop,
                        [System.Drawing.GraphicsUnit]::Pixel)
                } finally { $graphics.Dispose() }
                $bitmap.Save($Target, [System.Drawing.Imaging.ImageFormat]::Png)
            } finally { $bitmap.Dispose() }
        } finally { $image.Dispose() }
    }

    function Write-Icns {
        param([string]$Source, [string]$Target, [string]$WorkDir)
        $entries = @(
            @{ Code = 'icp4'; Size = 16 }, @{ Code = 'icp5'; Size = 32 }, @{ Code = 'icp6'; Size = 64 },
            @{ Code = 'ic07'; Size = 128 }, @{ Code = 'ic08'; Size = 256 }, @{ Code = 'ic09'; Size = 512 },
            @{ Code = 'ic11'; Size = 32 }, @{ Code = 'ic12'; Size = 64 }, @{ Code = 'ic13'; Size = 256 },
            @{ Code = 'ic14'; Size = 512 }
        )
        $payloads = @()
        foreach ($entry in $entries) {
            $png = Join-Path $WorkDir ("icon-{0}.png" -f $entry.Size)
            Write-Png -Source $Source -Target $png -Size $entry.Size
            $payloads += , @($entry.Code, [System.IO.File]::ReadAllBytes($png))
        }
        $stream = [System.IO.File]::Create($Target)
        $writer = New-Object System.IO.BinaryWriter($stream)
        try {
            $total = 8
            foreach ($payload in $payloads) { $total += 8 + $payload[1].Length }
            $writer.Write([System.Text.Encoding]::ASCII.GetBytes('icns'))
            $writer.Write([UInt32]$total)
            foreach ($payload in $payloads) {
                $writer.Write([System.Text.Encoding]::ASCII.GetBytes($payload[0]))
                $writer.Write([UInt32](8 + $payload[1].Length))
                $writer.Write($payload[1])
            }
        } finally { $writer.Dispose(); $stream.Dispose() }
    }

    function Copy-CommonFiles {
        param([string]$Target)
        foreach ($item in @('LICENSE', 'NOTICE', 'THIRD_PARTY_LICENSES.md', 'README.md')) {
            Copy-Item -LiteralPath (Join-Path $root $item) -Destination $Target
        }
        Copy-Item -LiteralPath (Join-Path $root 'licenses') -Destination $Target -Recurse
        Copy-Item -LiteralPath (Join-Path $root 'docs') -Destination $Target -Recurse
    }

    $sourceIcon = Join-Path $root 'assets\app.ico'
    $pngCache = Join-Path $cache 'app.png'
    if (-not (Test-Path -LiteralPath $pngCache)) {
        # 从 ico 中取 256x256 的 PNG 作为图标母版
        $bytes = [System.IO.File]::ReadAllBytes($sourceIcon)
        $count = [BitConverter]::ToUInt16($bytes, 4)
        $best = $null
        for ($i = 0; $i -lt $count; $i++) {
            $offset = 6 + 16 * $i
            $length = [BitConverter]::ToUInt32($bytes, $offset + 8)
            $start = [BitConverter]::ToUInt32($bytes, $offset + 12)
            if ($null -eq $best -or $length -gt $best.Length) {
                $best = @{ Length = $length; Start = $start }
            }
        }
        $payload = New-Object byte[] $best.Length
        [Array]::Copy($bytes, $best.Start, $payload, 0, $best.Length)
        [System.IO.File]::WriteAllBytes($pngCache, $payload)
    }

    $env:GOTOOLCHAIN = 'local'
    $env:CGO_ENABLED = '0'
    # 先按宿主平台构建 tar 打包工具，随后的交叉编译会改写 GOOS/GOARCH。
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    $targzTool = Join-Path $cache 'targz.exe'
    go build -trimpath -o $targzTool ./scripts/targz
    if ($LASTEXITCODE -ne 0) { throw '打包工具 targz 构建失败' }

    if ($Platform -eq 'macos' -or $Platform -eq 'all') {
        Write-Host '== 构建 macOS 包 ==' -ForegroundColor Cyan
        $stage = Join-Path $release "OpenMedia-v$Version-macos-amd64"
        if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
        $app = Join-Path $stage 'OpenMedia.app'
        $macos = Join-Path $app 'Contents\MacOS'
        $resources = Join-Path $app 'Contents\Resources'
        New-Item -ItemType Directory -Force -Path $macos, $resources | Out-Null

        $env:GOOS = 'darwin'; $env:GOARCH = 'amd64'
        go build -trimpath -ldflags '-s -w' -o (Join-Path $macos 'openmedia') ./cmd/app
        if ($LASTEXITCODE -ne 0) { throw 'macOS 交叉编译失败' }

        Copy-Item -LiteralPath (Join-Path $root 'web') -Destination $macos -Recurse
        $runtime = Join-Path $macos 'runtime'
        New-Item -ItemType Directory -Force -Path $runtime | Out-Null
        Copy-Item -LiteralPath (Get-RuntimeFile -Name 'yt-dlp-macos' -Url 'https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_macos') -Destination (Join-Path $runtime 'yt-dlp')
        $ffmpegGz = Get-RuntimeFile -Name 'ffmpeg-darwin-x64.gz' -Url 'https://github.com/eugeneware/ffmpeg-static/releases/latest/download/ffmpeg-darwin-x64.gz'
        Expand-Gzip -Source $ffmpegGz -Target (Join-Path $runtime 'ffmpeg')

        $iconWork = Join-Path $cache 'icns'
        New-Item -ItemType Directory -Force -Path $iconWork | Out-Null
        Write-Icns -Source $pngCache -Target (Join-Path $resources 'AppIcon.icns') -WorkDir $iconWork

        Copy-CommonFiles -Target $resources

        $plist = @"
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>OpenMedia</string>
  <key>CFBundleDisplayName</key><string>OpenMedia</string>
  <key>CFBundleIdentifier</key><string>com.openmedia.app</string>
  <key>CFBundleVersion</key><string>$Version</string>
  <key>CFBundleShortVersionString</key><string>$Version</string>
  <key>CFBundleExecutable</key><string>openmedia</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
"@
        [System.IO.File]::WriteAllText((Join-Path $app 'Contents\Info.plist'), $plist,
            (New-Object System.Text.UTF8Encoding($false)))

        $readme = @"
OpenMedia $Version（macOS）

1. 把 OpenMedia.app 拖到「应用程序」文件夹；
2. 首次打开：右键点击 OpenMedia.app → 打开 → 仍要打开（应用未签名）；
   或在终端执行：xattr -dr com.apple.quarantine /Applications/OpenMedia.app
3. 打开后浏览器会自动进入 http://127.0.0.1:8765/；
4. 首次使用需确认授权声明，并在「设置」中指定一个已存在的保存目录；
5. 退出：在网页「设置」页点「退出应用」。

内置 yt-dlp 与 FFmpeg（x86_64），Apple Silicon 通过 Rosetta 运行。
"@
        [System.IO.File]::WriteAllText((Join-Path $stage 'README-macOS.txt'), $readme,
            (New-Object System.Text.UTF8Encoding($false)))

        $tarPath = Join-Path $release "OpenMedia-v$Version-macos-amd64.tar.gz"
        & $targzTool -src $stage -dst $tarPath -exec 'openmedia,/yt-dlp,/ffmpeg'
        if ($LASTEXITCODE -ne 0) { throw 'macOS 打包失败' }
        if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
        Write-Host "macOS：$tarPath" -ForegroundColor Green
    }

    if ($Platform -eq 'linux' -or $Platform -eq 'all') {
        Write-Host '== 构建 Linux 包 ==' -ForegroundColor Cyan
        $stage = Join-Path $release "OpenMedia-v$Version-linux-amd64"
        if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
        New-Item -ItemType Directory -Force -Path $stage | Out-Null

        $env:GOOS = 'linux'; $env:GOARCH = 'amd64'
        go build -trimpath -ldflags '-s -w' -o (Join-Path $stage 'openmedia') ./cmd/app
        if ($LASTEXITCODE -ne 0) { throw 'Linux 交叉编译失败' }

        Copy-Item -LiteralPath (Join-Path $root 'web') -Destination $stage -Recurse
        $runtime = Join-Path $stage 'runtime'
        New-Item -ItemType Directory -Force -Path $runtime | Out-Null
        Copy-Item -LiteralPath (Get-RuntimeFile -Name 'yt-dlp-linux' -Url 'https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux') -Destination (Join-Path $runtime 'yt-dlp')
        $ffmpegGz = Get-RuntimeFile -Name 'ffmpeg-linux-x64.gz' -Url 'https://github.com/eugeneware/ffmpeg-static/releases/latest/download/ffmpeg-linux-x64.gz'
        Expand-Gzip -Source $ffmpegGz -Target (Join-Path $runtime 'ffmpeg')

        Write-Png -Source $pngCache -Target (Join-Path $stage 'openmedia.png') -Size 256

        $desktop = @'
[Desktop Entry]
Type=Application
Name=OpenMedia
Comment=本地媒体工具箱
Exec=sh -c 'cd "$(dirname "$1")" && exec ./openmedia' sh %k
Icon=openmedia
Terminal=false
Categories=AudioVideo;Utility;
'@
        [System.IO.File]::WriteAllText((Join-Path $stage 'openmedia.desktop'), $desktop,
            (New-Object System.Text.UTF8Encoding($false)))

        $installer = @"
#!/bin/sh
# 把 OpenMedia 注册到应用菜单，并在桌面创建可双击的图标。
set -e
APP_DIR=`$(cd "`$(dirname "`$0")" && pwd)
DATA_DIR="`${XDG_DATA_HOME:-`$HOME/.local/share}/applications"
mkdir -p "`$DATA_DIR"
cat > "`$DATA_DIR/openmedia.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=OpenMedia
Comment=本地媒体工具箱
Exec="`$APP_DIR/openmedia"
Path=`$APP_DIR
Icon=`$APP_DIR/openmedia.png
Terminal=false
Categories=AudioVideo;Utility;
EOF
chmod +x "`$DATA_DIR/openmedia.desktop"
update-desktop-database "`$DATA_DIR" 2>/dev/null || true
if [ -d "`$HOME/Desktop" ]; then
  cp "`$DATA_DIR/openmedia.desktop" "`$HOME/Desktop/openmedia.desktop"
  chmod +x "`$HOME/Desktop/openmedia.desktop"
  gio set "`$HOME/Desktop/openmedia.desktop" metadata::trusted true 2>/dev/null || true
fi
echo "已安装：应用菜单中的 OpenMedia（桌面也已放置图标）"
"@
        [System.IO.File]::WriteAllText((Join-Path $stage 'install-desktop-entry.sh'), $installer.Replace("`r`n", "`n"),
            (New-Object System.Text.UTF8Encoding($false)))

        Copy-CommonFiles -Target $stage

        $readme = @"
OpenMedia $Version（Linux x86_64）

1. 解压后在本目录执行一次： ./install-desktop-entry.sh
   之后即可从应用菜单或桌面图标双击启动；
2. 也可直接双击 openmedia.desktop（部分桌面环境需先右键「允许启动」）；
3. 启动后浏览器自动打开 http://127.0.0.1:8765/；
4. 首次使用需确认授权声明，并在「设置」中指定一个已存在的保存目录；
5. 退出：网页「设置」页点「退出应用」。

内置 yt-dlp 与 FFmpeg，无需额外安装。
"@
        [System.IO.File]::WriteAllText((Join-Path $stage 'README-Linux.txt'), $readme,
            (New-Object System.Text.UTF8Encoding($false)))

        $tarPath = Join-Path $release "OpenMedia-v$Version-linux-amd64.tar.gz"
        & $targzTool -src $stage -dst $tarPath -exec 'openmedia,/yt-dlp,/ffmpeg,.sh,.desktop'
        if ($LASTEXITCODE -ne 0) { throw 'Linux 打包失败' }
        if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
        Write-Host "Linux：$tarPath" -ForegroundColor Green
    }

    $zips = Get-ChildItem -LiteralPath $release -Filter 'OpenMedia-v*-*.tar.gz'
    if ($zips) {
        $sums = @()
        foreach ($zip in $zips) {
            $hash = (Get-FileHash -Algorithm SHA256 -Path $zip.FullName).Hash.ToLower()
            $sums += "$hash  $($zip.Name)"
        }
        $sumsFile = Join-Path $release 'SHA256SUMS-unix.txt'
        [System.IO.File]::WriteAllLines($sumsFile, $sums, (New-Object System.Text.UTF8Encoding($false)))
        $sums | ForEach-Object { Write-Host $_ }
    }
}
finally {
    Pop-Location
}
