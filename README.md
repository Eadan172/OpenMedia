# OpenMedia v1.3.0

纯本地的个人媒体工具箱：粘贴链接 → 解析预览 → 加入队列 → 下载 / 合并 / 转码 → 历史管理与导出。

技术栈：**Go**（主程序与本地 HTTP API）+ **yt-dlp**（站点解析与下载）+ **FFmpeg**（合并 / 转码 / 封面）+ **SQLite**（历史与去重）+ **纯本地 Web UI**，无云端组件、无遥测。

> 浏览器无法直接调用 yt-dlp / FFmpeg，也不能删除磁盘文件，因此**不存在「双击 index.html 就能真实下载」的静态版本**。
> 请使用便携一键启动包：解压后双击带图标的 `openmedia.exe`，后台启动本地服务并自动打开界面，不弹出命令行窗口。

支持格式：视频 MP4 / MKV / WEBM / FLV / TS / MOV，音频 MP3 / M4A / OPUS / AAC，字幕 VTT / SRT / ASS，封面 JPG / PNG / WEBP。

---

## 1. 快速开始

### 1.1 便携包（推荐，免安装）

1. 解压 `OpenMedia-v1.3.0-portable-windows-amd64.zip` 到任意可写目录，**不要在压缩软件预览窗口里直接运行**；
2. 双击 `openmedia.exe`（带应用图标），约 1 秒后浏览器自动打开 `http://127.0.0.1:8765/`，不会弹出命令行窗口；
   重复双击不会启动第二个实例，只会重新打开页面；
3. 首次使用需在「下载」页勾选并点击「确认并继续」完成授权声明；
4. **必须在「设置」中手动指定一个已存在的本地文件夹作为视频保存路径**；未指定、目录不存在或不可写时，视频存储功能将无法正常工作；
5. 结束时在「设置」页点击「退出应用」；也可在任务管理器中结束 `openmedia.exe`。

> `start.cmd` 仍然保留，效果与双击 `openmedia.exe` 相同，便于排错或写脚本调用。

`runtime/` 内已包含 yt-dlp 与 FFmpeg，程序优先使用该隔离环境，缺失时才回退到系统 PATH。
数据保存在包内 `data/`，删除整个解压目录即可清除全部本地数据。

### 1.2 macOS（.app，免安装）

1. 解压 `OpenMedia-v1.3.0-macos-amd64.tar.gz`；
2. 把 `OpenMedia.app` 拖到「应用程序」文件夹；
3. **首次打开**：右键点击图标 → 打开 → 仍要打开（应用未签名，会被 Gatekeeper 拦截）；
   若仍被拦截，在终端执行 `xattr -dr com.apple.quarantine /Applications/OpenMedia.app`；
4. 之后双击图标即可，浏览器自动打开 `http://127.0.0.1:8765/`；
5. 退出：网页「设置」页点「退出应用」。

包内已内置 yt-dlp 与 FFmpeg（x86_64）；Apple Silicon 通过 Rosetta 2 运行，首次会提示安装。

### 1.3 Linux（tar.gz）

1. 解压 `OpenMedia-v1.3.0-linux-amd64.tar.gz`；
2. 在解压目录执行一次 `./install-desktop-entry.sh`，图标会写入应用菜单与桌面；
3. 之后双击图标启动，浏览器自动打开 `http://127.0.0.1:8765/`；
4. 也可直接双击目录内的 `openmedia.desktop`（部分桌面环境需先右键「允许启动」）；
5. 退出：网页「设置」页点「退出应用」。

包内已内置 yt-dlp 与 FFmpeg，无需 `apt install`。

### 1.4 源码运行

```powershell
go mod tidy
go build -trimpath -o dist\openmedia.exe .\cmd\app
.\scripts\run-windows.ps1 -OpenBrowser
```

缺少外部工具时可执行 `.\scripts\install-windows.ps1`（需要 winget）。
程序会自动在 **exe 同级、上一级、上两级、当前工作目录** 查找 `runtime\yt-dlp.exe` 与 `runtime\ffmpeg.exe`，
把 `runtime\` 放在 `start.cmd` 旁边即可零配置运行；也可把工具安装到 PATH。

打包命令：Windows 用 `.\scripts\package-windows.ps1`，macOS / Linux 用 `.\scripts\package-unix.ps1`（在 Windows 上交叉编译）。

### 1.5 命令行参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8765` | 监听地址，只允许回环地址，否则拒绝启动 |
| `-open` | 无参数启动时为 true | 启动后自动打开默认浏览器；带参数启动（脚本/调试）时默认不打开 |
| `-data` | `%APPDATA%\OpenMedia` | 数据目录（SQLite、设置、日志） |
| `-output` | 空 | 视频保存目录；为空时使用设置中的值 |
| `-import-root` | 空 | 批量导入工作根目录；默认与程序目录同级 |
| `-ytdlp` | 空 | 优先使用 `runtime\yt-dlp.exe`，其次 PATH |
| `-ffmpeg` | 空 | 优先使用 `runtime\ffmpeg.exe`，其次 PATH |
| `-web` | `web` | 界面静态文件目录 |

---

## 2. 使用说明

### 2.1 下载链接

1. 在「下载」页确认授权声明；
2. 在输入框中每行粘贴一个链接，单次最多 20 条；
3. 选择画质（最佳可用 / 1080p / 720p / 仅音频 MP3），按需勾选「下载字幕」「下载封面」「忽略去重」；
4. 点击「解析预览」核对标题、作者、时长与分辨率，再点「加入队列」开始下载；
5. 在「任务」页查看进度、速度与剩余时间，可随时取消；失败或中断的任务可点「继续」。

### 2.2 批量导入清单

「批量导入」页支持**上传 `.txt` / `.md` 文件**或**直接粘贴文本**（单次上限 64 MB），导入后立即解析、建目录并开始下载。

清单规则：清单文件名（去掉 `.txt` 等扩展名）即根目录；第一个标题是一级目录；链接上方的连续标题
依次嵌套为末级目录；一行多个链接共享同一层级；整行只由 `+` 组成的分隔行表示**新合集**，
其后的第一个标题重新从一级目录开始，各合集互不嵌套：

```text
周业繁（2015-2025）单词+语法
2015.7
https://example.com/a
2015.12
https://example.com/b
++++++++++++++
NI语法蓝宝书
https://example.com/c
++++++++++++++
绿宝书N1听解核心词汇|自用|1.2倍速
Unit1
https://example.com/d
Unit2
https://example.com/e
```

上述清单会生成 `<清单文件名>/周业繁（2015-2025）单词+语法/2015.7/`、`<清单文件名>/NI语法蓝宝书/`、
`<清单文件名>/绿宝书N1听解核心词汇_自用_1.2倍速/Unit1/` 等目录（Windows 非法字符会替换成 `_`）。

### 2.3 历史记录

列表展示首帧封面（16:9）、标题、平台、状态与大小，支持按关键词搜索、在资源管理器中定位、导出 ZIP。
删除需二次确认，勾选「同时删除本地媒体文件」后会一并清理封面、字幕、`.rights.json` 与临时分段。

### 2.4 设置

| 设置项 | 说明 |
| --- | --- |
| 视频保存目录 | **必须是已存在的本地文件夹**；目录不存在或不可写时无法保存视频 |
| 并发下载 | 1–4，默认 2 |
| 默认画质 | 最佳可用 / 1080p / 720p / 仅音频 |
| 字幕语言 | 默认 `zh-Hans,zh-Hant,zh,en` |
| 文件名模板 | 默认按 平台 / 作者 / 标题+ID 归档 |
| 兼容转码 | 可选输出 H.264/AAC MP4，保留原文件 |
| Cookie 来源 | 可选：从本机 Chrome / Edge / Firefox / Brave 读取登录态，适用于需要登录的站点 |
| cookies.txt 路径 | 可选：Netscape 格式 Cookie 文件；与浏览器来源同时填写时**优先使用文件** |
| yt-dlp / FFmpeg 路径 | 留空则自动查找 `runtime\`，其次 PATH |

### 2.5 数据与日志

| 内容 | 位置 |
| --- | --- |
| 历史与任务 | `<数据目录>\downloads.db` |
| 设置与授权声明 | `<数据目录>\settings.json` |
| 运行日志 | `<数据目录>\logs\openmedia.log`（5 MB 轮转） |
| 访问令牌 | 仅内存，每次启动重新生成 |

### 2.6 启动异常速查

| 现象 | 处理 |
| --- | --- |
| 窗口刷出 `'xxx' 不是内部或外部命令` | 使用了旧版中文批处理，换成随包的纯 ASCII `start.cmd` |
| 提示「找不到下载引擎 yt-dlp」/ 依赖缺失 | `runtime\` 缺失：重新完整解压，或把 `runtime\` 放到 `openmedia.exe` 同级目录 |
| `HTTP 服务异常退出：... bind: ...` | 端口被占用：`netstat -ano \| findstr :8765` 查 PID 后结束，或改用 `-addr 127.0.0.1:8766` |
| 页面打不开 | 必须访问 `http://127.0.0.1:8765/`，不能双击 `web\index.html` |

---

## 3. 已知限制

1. **不代管账号**：Cookie 仅从你本机浏览器读取或由你指定的 cookies.txt 提供，程序只保存路径/浏览器名，不上传、不写入日志；需要登录的内容能否下载取决于你的账号权限与平台风控；
2. 默认 `--no-playlist` 不解析合集，直播未验证；
3. 不提供 DRM 解密、付费墙绕过或地区限制规避；
4. MP4 只是容器，编码由平台决定（如 B 站可能为 AV1），老旧播放器需要开启兼容转码；
5. 兼容转码额外消耗 CPU 与磁盘，并保留原文件；
6. 「打开文件位置」仅在 Windows 可用；
7. 未做单实例互斥，重复启动会端口冲突，需用 `-addr` 换端口；
8. 未做磁盘空间预检，空间不足由下载引擎报错后归类；
9. 首帧封面依赖 FFmpeg，缺失时历史页显示占位块（不影响记录）；
10. 批量导入层级最多 6 级、单级名称最多 80 字符；粘贴导入上限 64 MB；
11. 批量导入按「文件是否已存在」跳过，若文件被手动改名且不含媒体 ID，仍可能重新下载；
12. 平台节点偶发不稳定（`*.mcdn.bilivideo.cn` 超时 / 503），失败任务重试即可。

---

## 4. 合规与许可

- OpenMedia 自身代码：[Apache-2.0](LICENSE)；
- 便携包内含未修改的官方 yt-dlp（**GPLv3+ 组合**）与 gyan.dev FFmpeg（**GPL 构建**），随包提供
  `licenses/GPL-3.0.txt`、`licenses/yt-dlp-THIRD_PARTY_LICENSES.txt`、`licenses/FFmpeg-LICENSE.txt`、
  `licenses/SOURCE_OFFER.txt` 与 `runtime/FFmpeg-BUILD-INFO.txt`；
- 源码包不包含任何第三方二进制；第三方清单见 [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md)；
- 分发指南：[docs/LICENSE_GUIDE.md](docs/LICENSE_GUIDE.md)；版权政策：[docs/COPYRIGHT_POLICY.md](docs/COPYRIGHT_POLICY.md)；
  隐私说明：[docs/PRIVACY.md](docs/PRIVACY.md)；平台范围：[docs/SUPPORTED_PLATFORMS.md](docs/SUPPORTED_PLATFORMS.md)。

---

## 5. 免责声明

平台覆盖列表不代表所有链接都能 100% 下载成功。登录要求、地区限制、视频权限、DRM 保护、
平台接口变更与解析器版本都会影响实际可用性。请只下载你拥有版权、已获授权，或平台条款与
当地法律允许保存的内容。本项目不提供任何绕过访问控制的能力。

---

## 6. 版本记录

| 版本 | 变更 |
| --- | --- |
| v1.3.0 | 新增 Cookie 支持（浏览器登录态或 cookies.txt），可下载 YouTube、抖音等需要登录的内容；自动探测本机 Node/Deno 作为 yt-dlp 的 JS 运行时（YouTube 解析格式必需）；浏览器正在运行时其 Cookie 数据库被占用，需关闭浏览器或改用导出的 cookies.txt |
| v1.2.0 | 批量导入支持 `++++++++++++++` 合集分隔符，多个合集分别建目录下载；导入根目录去掉清单扩展名，与同名文件冲突时自动加序号；粘贴导入上限与文档一致为 64 MB，超限返回可读错误而不是「Failed to fetch」 |
| v1.1.0 | 首个公开版本：应用化启动、任务队列、批量导入、历史管理与导出 |
