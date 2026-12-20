﻿# THIRD_PARTY_LICENSES

本文件整理 OpenMedia 使用的全部第三方组件的许可证信息，并保留各组件原始许可证声明（或权威获取位置）。
若本文件与上游组件的许可证原文不一致，以上游原文为准。

- 核查日期：2026-12-19
- 项目自身许可证：Apache-2.0（见 [LICENSE](LICENSE)）
- 核查范围：Go 模块依赖、运行时外部可执行程序、可选运行时组件

> 重要说明：本文件是合规信息记录，不构成法律意见。对外分发前请按
> [docs/LICENSE_GUIDE.md](docs/LICENSE_GUIDE.md) 的场景清单重新核对版本与许可证。

---

## 0. 分发模型与结论

OpenMedia 采用「源码 + 用户自装外部工具」的分发模型：

| 类别 | 是否随本项目分发 | 说明 |
| --- | --- | --- |
| OpenMedia 源码 | 是 | Apache-2.0 |
| Go 模块依赖（编译进二进制） | 是（编译产物内） | 见第 1 节，需随二进制附带许可证声明 |
| yt-dlp 可执行文件 | 源码包：否；**便携包：是** | 未经修改的官方 PyInstaller 构建，GPLv3+；许可证与源码获取方式随包提供 |
| FFmpeg 可执行文件 | 源码包：否；**便携包：是** | 未经修改的 gyan.dev GPL 构建；构建信息与许可证随包提供 |
| 媒体内容（视频/字幕/封面） | **否** | 仅存在于用户本机，版权归原权利人 |

结论：

1. 源码分发不包含 GPL 二进制，OpenMedia 代码保持 Apache-2.0；
2. 便携包内含 GPLv3+ 的 yt-dlp 与 GPL 构建的 FFmpeg，属于**聚合同一分发包**：
   需为这些组件提供许可证全文（`licenses/`）与对应源码获取方式（`licenses/SOURCE_OFFER.txt`），
   不得附加额外限制；OpenMedia 自身代码仍为 Apache-2.0；
3. 若未来改为分发其他形态的 yt-dlp（例如 zipimport 版）或不同许可的 FFmpeg 构建，
   需按第 3、4 节重新核对义务。

---

## 1. 编译期依赖（Go 模块）

| 组件 | 版本 | 许可证 | 用途 | 分发形态 |
| --- | --- | --- | --- | --- |
| Go 标准库（`net/http`、`os/exec`、`database/sql`、`archive/zip` 等） | Go 1.22.12 | BSD-3-Clause | HTTP 服务、子进程、并发、导出 | 编译进二进制 |
| `modernc.org/sqlite` | v1.34.1 | BSD-3-Clause | 纯 Go SQLite 驱动，无需 CGO | 编译进二进制 |
| `modernc.org/libc` | v1.55.3 | BSD-3-Clause | 纯 Go C 运行时支撑 | 编译进二进制 |
| `modernc.org/mathutil` | v1.6.0 | BSD-3-Clause | 数学工具 | 编译进二进制 |
| `modernc.org/memory` | v1.8.0 | BSD-3-Clause | 内存分配 | 编译进二进制 |
| `modernc.org/strutil` | v1.2.0 | BSD-3-Clause | 字符串工具 | 编译进二进制 |
| `modernc.org/token` | v1.1.0 | BSD-3-Clause | 词法辅助 | 编译进二进制 |
| `modernc.org/fileutil` | v1.3.0 | BSD-3-Clause | 文件工具 | 构建期依赖 |
| `modernc.org/opt` | v0.1.3 | BSD-3-Clause | 代码生成辅助 | 构建期依赖 |
| `modernc.org/sortutil` | v1.2.0 | BSD-3-Clause | 排序工具 | 构建期依赖 |
| `modernc.org/cc/v4` / `ccgo/v4` / `gc/v2` / `gc/v3` | v4.21.4 / v4.19.2 / v2.4.1 / v3.0.0-20240107210532 | BSD-3-Clause | SQLite 生成代码的构建期工具链 | 构建期依赖 |
| `golang.org/x/sys` | v0.22.0 | BSD-3-Clause | 系统调用 | 编译进二进制 |
| `golang.org/x/exp` | v0.0.0-20231108232855 | BSD-3-Clause | 泛型工具 | 编译进二进制 |
| `golang.org/x/mod` / `golang.org/x/tools` | v0.16.0 / v0.19.0 | BSD-3-Clause | 构建期工具 | 构建期依赖 |
| `github.com/google/uuid` | v1.6.0 | BSD-3-Clause | 驱动辅助 | 编译进二进制 |
| `github.com/remyoudompheng/bigfft` | v0.0.0-20230129092748 | BSD-3-Clause | 大数运算 | 编译进二进制 |
| `github.com/pmezard/go-difflib` | v1.0.0 | BSD-3-Clause | 构建期工具 | 构建期依赖 |
| `github.com/mattn/go-isatty` | v0.0.20 | MIT | 终端检测 | 编译进二进制 |
| `github.com/ncruces/go-strftime` | v0.1.9 | MIT | 时间格式化 | 编译进二进制 |
| `github.com/dustin/go-humanize` | v1.0.1 | MIT | 数值格式化 | 编译进二进制 |
| `github.com/hashicorp/golang-lru/v2` | v2.0.7 | MPL-2.0 | 缓存实现 | 编译进二进制 |
| `github.com/google/pprof` | v0.0.0-20240409012703 | Apache-2.0 | 性能分析（构建期） | 构建期依赖 |
| SQLite 本身（由驱动内嵌/生成） | 驱动内置版本 | Public Domain | 本地历史数据库 | 编译进二进制 |

> 上表依据 `go list -m all` 的完整模块图整理（2026-12-19，`go.sum` 已生成并锁定）。
> 其中标注「构建期依赖」的模块用于生成或测试 SQLite 驱动代码，不会链接进最终二进制，
> 但为完整起见仍列入清单。
>
> `github.com/hashicorp/golang-lru/v2` 为 MPL-2.0（文件级 copyleft）：分发二进制时无需开源
> 本项目代码，但需保留其许可证声明，并在被要求时提供该模块源码。项目本身不修改该模块。

### 1.1 Go 标准库许可证（BSD-3-Clause，摘录）

```text
Copyright 2009 The Go Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google Inc. nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### 1.2 modernc.org/sqlite

- 上游仓库：<https://gitlab.com/cznic/sqlite>
- 许可证：BSD-3-Clause
- 许可证原文位置：模块缓存中的 `LICENSE` 文件（执行 `go mod download modernc.org/sqlite` 后位于
  `%GOPATH%\pkg\mod\modernc.org\sqlite@v1.34.1\LICENSE`）

### 1.3 SQLite

- 上游：<https://www.sqlite.org/>
- 许可证：Public Domain（<https://www.sqlite.org/copyright.html>）
- 声明摘录：“SQLite is in the public domain. … anyone is free to copy, modify, publish,
  use, compile, sell, or distribute the original SQLite code, either in source code form
  or as a compiled binary, for any purpose, commercial or non-commercial, and by any means.”

### 1.4 标准 MIT 许可证文本（供 astring 等 MIT 组件在分发时使用）

```text
MIT License

Copyright (c) <year> <copyright holders>

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### 1.5 标准 ISC 许可证文本（供 meriyah 等 ISC 组件在分发时使用）

```text
ISC License

Copyright (c) <year> <copyright holders>

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
```

> 上述为通用模板文本；实际分发时必须替换为对应组件 `LICENSE` 文件中的原文与真实版权人，
> 以保留原始许可证声明。

---

## 2. 运行时外部程序（由用户安装，本项目不分发）

| 组件 | 推荐获取方式 | 许可证 | 与本项目的关系 |
| --- | --- | --- | --- |
| yt-dlp | `winget install yt-dlp.yt-dlp` / 官方 GitHub Release / PyPI | 源码 Unlicense；PyInstaller 可执行文件 GPLv3+；zipimport 版与 tarball 含 ISC/MIT 组件 | 通过 `os/exec` 以独立进程调用，不做链接 |
| FFmpeg | `winget install Gyan.FFmpeg` / 官方站点 / 发行版包管理器 | LGPL-2.1-or-later（默认）；`--enable-gpl` 构建为 GPL-2.0-or-later | 同上，独立进程调用 |
| yt-dlp-ejs（可选，YouTube 完整支持） | 随 yt-dlp 或单独安装 | Unlicense，内含 MIT 与 ISC 组件 | 由 yt-dlp 自行调用 |
| JavaScript 运行时（Deno / Node.js / Bun / QuickJS，可选） | 用户自行安装 | 各自许可证（MIT 等） | 由 yt-dlp 自行调用 |

> 进程边界说明：OpenMedia 与上述程序之间只通过命令行参数、标准输入输出交互，
> 不进行静态或动态链接，也不打包其代码。这是本项目能够保持 Apache-2.0 而不被
> GPL 传染的关键前提，改动该前提前必须重新做许可证评估。
>
> 本项目 v1.2.0 验证时使用的本机工具版本：**yt-dlp 2026.12.12**（官方 Windows 可执行文件）、
> **FFmpeg 9.1-essentials_build（gyan.dev，GPL 构建）**。便携发行包会原样携带这两个官方构建，
> 并在 `licenses/` 与 `runtime/FFmpeg-BUILD-INFO.txt` 中提供许可证、第三方清单与构建配置；
> 源码包不包含任何第三方二进制。

---

## 3. yt-dlp 许可证差异核查（重点）

### 3.1 官方声明（原文）

yt-dlp 官方 README「Licensing」小节原文（2026-12-19 核查，来源
<https://github.com/yt-dlp/yt-dlp#licensing>）：

```text
While yt-dlp is licensed under the Unlicense, many of the release files contain
code from other projects with different licenses.

Most notably, the PyInstaller-bundled executables include GPLv3+ licensed code,
and as such the combined work is licensed under GPLv3+.

The zipimport Unix executable (yt-dlp) and release tarball (yt-dlp.tar.gz)
contain ISC licensed code from meriyah and MIT licensed code from astring.

The git repository, the PyPI source distribution and the PyPI built distribution
(wheel) only contain code licensed under the Unlicense.
```

### 3.2 发行形态对照

| 发行形态 | 组合许可证 | 本项目是否分发 | 若分发的义务 |
| --- | --- | --- | --- |
| Git 仓库 / PyPI sdist / PyPI wheel | Unlicense | 否 | 保留 Unlicense 声明 |
| `yt-dlp.exe`（Windows，PyInstaller 构建） | **GPLv3+** | **否** | 需提供对应源码、GPLv3 全文、不得附加额外限制 |
| `yt-dlp`（Unix zipimport）与 `yt-dlp.tar.gz` | Unlicense + ISC（meriyah）+ MIT（astring） | 否 | 保留 ISC 与 MIT 声明 |
| 用户通过 winget/pip 安装的本地副本 | 取决于其安装的发行形态 | 否 | 由用户自行遵守 |

**PyInstaller 版本为什么涉及 GPLv3+：** 官方可执行文件是把 Python 解释器、yt-dlp 代码与若干
第三方包一起打包的「组合作品」，其中含 GPLv2+ / GPLv3+ 组件（例如 `mutagen` 为 GPLv2+），
因此整体按 GPLv3+ 分发。仅阅读 yt-dlp 源码的 Unlicense 声明会得出错误结论，必须按发行包
形态分别判断。

### 3.3 官方可执行文件中可能包含的组件与许可证（摘自官方 README）

```text
certifi        MPL-2.0
brotli         MIT
websockets     BSD-3-Clause
requests       Apache-2.0
curl_cffi      MIT
mutagen        GPL-2.0-or-later
pycryptodomex  BSD-2-Clause
secretstorage  BSD-3-Clause
```

yt-dlp 官方另提供 `THIRD_PARTY_LICENSES.txt`（<https://github.com/yt-dlp/yt-dlp/blob/master/THIRD_PARTY_LICENSES.txt>），
其中包含各组件完整许可证原文；如未来随包分发，必须把该文件一并纳入发行包。

### 3.4 Unlicense 原文（yt-dlp 源码许可证）

```text
This is free and unencumbered software released into the public domain.

Anyone is free to copy, modify, publish, use, compile, sell, or
distribute this software, either in source code form or as a compiled
binary, for any purpose, commercial or non-commercial, and by any
means.

In jurisdictions that recognize copyright laws, the author or authors
of this software dedicate any and all copyright interest in the
software to the public domain. We make this dedication for the benefit
of the public at large and to the detriment of our heirs and
successors. We intend this dedication to be an overt act of
relinquishment in perpetuity of all present and future rights to this
software under copyright law.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS BE LIABLE FOR ANY
CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT,
TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE
SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

For more information, please refer to <https://unlicense.org>
```

---

## 4. FFmpeg 许可证

- 官方网站：<https://ffmpeg.org/>
- 许可证说明：<https://ffmpeg.org/legal.html>
- FFmpeg 项目本身采用 LGPL-2.1-or-later；使用 `--enable-gpl` 编译时整体为 GPL-2.0-or-later；
  使用 `--enable-nonfree` 的构建不可再分发。
- 常见 Windows 构建（如 Gyan.dev、BtbN）通常启用 GPL 组件（如 x264、x265），因此**多数预编译包是 GPL**。
- 由于许可证随构建选项变化，OpenMedia 不分发 FFmpeg，由用户按其构建对应的许可证使用。

若未来随包附带 FFmpeg，需要：

1. 明确记录构建来源与 `ffmpeg -version` 输出中的配置项；
2. 附上对应许可证全文（LGPL-2.1 或 GPL-2.0）；
3. 若为 GPL 构建，提供对应源码获取方式，并确保不附加额外限制；
4. 若为 LGPL 构建，允许用户替换 FFmpeg 库/可执行文件（本项目以独立进程调用，天然满足）。

---

## 5. 维护方式

新增或升级依赖时，按以下步骤更新本文件：

1. `go mod tidy` 后查看 `go.mod` / `go.sum`，确认新增模块及其许可证；
2. 对每个新模块执行 `go mod download <module>`，读取模块缓存中的 `LICENSE`；
3. 对运行时外部工具，重新核对官方 README / LICENSE 页面（yt-dlp 的发行形态差异必须逐个确认）；
4. 在本文件表格中登记组件、版本、许可证、用途、分发形态与义务；
5. 同步更新 [docs/LICENSE_GUIDE.md](docs/LICENSE_GUIDE.md) 中受影响的场景说明。

---

## 6. 核查状态声明

- 本文件中的 yt-dlp 与 FFmpeg 许可证信息来自官方 README / 官方站点，核查日期为 2026-12-19。
- Go 与 modernc.org/sqlite 许可证为 BSD-3-Clause，摘录内容与通用 BSD-3-Clause 文本一致。
- `go.sum` 已生成，第 1 节模块清单与版本来自 `go list -m all` 的实际输出（2026-12-19）。
- 便携包内含未修改的 yt-dlp 官方构建与 gyan.dev FFmpeg 构建，相关许可证与源码获取方式
  已随包提供（`licenses/`）；源码包不含任何第三方二进制。
- 若未来改变分发形态（例如更换 yt-dlp 发行版本或 FFmpeg 构建），本文件的义务清单必须重新评估。
- 本文件不代表已完成法律审查，仅记录技术层面的许可证事实与分发约束。
