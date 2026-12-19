# 许可证指南（LICENSE GUIDE）

本文件说明 OpenMedia 自身许可证、第三方依赖的许可证差异，以及不同分发场景下的义务。
完整的第三方清单见 [THIRD_PARTY_LICENSES.md](../THIRD_PARTY_LICENSES.md)。

> 本文件是工程层面的合规记录，不构成法律意见；对外分发前建议由法务复核。

---

## 1. OpenMedia 自身：Apache-2.0

- 许可证全文：[LICENSE](../LICENSE)
- 版权声明与归属信息：[NOTICE](../NOTICE)

Apache-2.0 允许：

- 商用、修改、再分发、私用、专利授权；
- 以源码或二进制形式分发。

必须满足的条件：

1. 随分发提供 Apache-2.0 许可证副本；
2. 修改过的文件需标注「已修改」；
3. 保留源码中的版权、专利、商标与归属声明；
4. 若发行包包含 `NOTICE`，需一并提供其内容；
5. 不得使用本项目名称或商标暗示官方背书（第 6 条）。

---

## 2. 分发模型：为什么默认不带 yt-dlp / FFmpeg

OpenMedia 通过 `os/exec` 以**独立进程**调用 yt-dlp 与 FFmpeg，只交换命令行参数与标准输出，
不做链接、不打包其代码。这种边界让：

- 三个组件各自适用自己的许可证；
- OpenMedia 可以保持 Apache-2.0；
- 用户可以用自己信任的构建替换外部工具。

一旦改变这个边界（例如把 yt-dlp 打进发行包），整个发行包的性质就会改变，见第 4、5 节。

---

## 3. yt-dlp 的许可证差异（必须逐发行形态判断）

| 发行形态 | 许可证 | 依据 |
| --- | --- | --- |
| Git 仓库、PyPI sdist、PyPI wheel | Unlicense | 官方 README「Licensing」小节 |
| `yt-dlp.exe`（Windows 官方版，PyInstaller 打包） | **GPLv3+** | 官方 README：PyInstaller 构建包含 GPLv3+ 代码，整体按 GPLv3+ 分发 |
| `yt-dlp`（Unix zipimport）与 `yt-dlp.tar.gz` | Unlicense + ISC（meriyah）+ MIT（astring） | 官方 README |
| winget / scoop / 包管理器安装 | 取决于其拉取的发行形态 | 需查看该包源的说明 |

**容易出错的点：**

- 只看源码里的 `LICENSE`（Unlicense）就认为「怎么分发都没问题」是错的；
- PyInstaller 版本之所以涉及 GPLv3+，是因为打包产物内含 GPL 组件（如 `mutagen` 为 GPLv2+），
  形成组合作品；
- 官方 `THIRD_PARTY_LICENSES.txt` 才是打包产物的完整清单，分发时必须一并提供。

---

## 4. 场景矩阵

| 场景 | 是否允许 | 需要做什么 |
| --- | --- | --- |
| A. 只分发源码 | 允许 | 附 `LICENSE`、`NOTICE`、`THIRD_PARTY_LICENSES.md`；保留版权声明 |
| B. 自己编译、仅本机使用 | 允许 | Apache-2.0 无分发义务；仍需遵守平台条款与版权法 |
| C. 分发自己编译的 OpenMedia 二进制 | 允许 | 附 `LICENSE`、`NOTICE`、`THIRD_PARTY_LICENSES.md`；说明修改过的文件；不捆绑 GPL 二进制 |
| D. 发行包内附带 yt-dlp 官方 exe（**本项目便携包采用此形态**） | 允许，但需按 GPLv3+ 处理 | 为 yt-dlp 提供 GPLv3 全文、第三方许可证清单与对应源码获取方式，不得附加额外限制；本项目已在 `licenses/` 中提供，并在 `NOTICE` 中说明分发形态 |
| E. 发行包内附带 FFmpeg（**本项目便携包采用此形态**） | 允许，但需按该构建的许可证处理 | LGPL 构建：附 LGPL 全文、保留可替换性；GPL 构建：提供源码获取方式与许可证；`--enable-nonfree` 构建不可分发。本项目附带 gyan.dev GPL 构建，已提供 `licenses/FFmpeg-LICENSE.txt` 与 `runtime/FFmpeg-BUILD-INFO.txt` |
| F. 企业内部部署（不对外分发） | 允许 | 内部合规由企业自行管理；仍受内容版权与平台条款约束 |
| G. 把 OpenMedia 代码并入闭源商业产品 | 允许（Apache-2.0 不要求开源衍生作品） | 保留许可证与归属声明；配套的 GPL 外部工具仍需单独合规 |

---

## 5. 关键许可证要点

### 5.1 Apache-2.0

- 含专利授权与专利报复条款；
- 与 GPLv3 兼容（可组合进 GPLv3 作品），但与 GPLv2 不兼容；
- 要求保留 NOTICE、标注修改、提供许可证副本。

### 5.2 GPLv3+（yt-dlp PyInstaller 发行包）

- 分发二进制时必须提供对应源码（可通过书面报价或网络下载方式）；
- 必须提供 GPLv3 许可证全文；
- 不得对接收者施加额外限制；
- 修改后的版本仍需以 GPLv3+ 发布。

> 本项目的做法：便携包携带未经修改的官方 yt-dlp 构建，`licenses/GPL-3.0.txt` 提供许可证全文，
> `licenses/SOURCE_OFFER.txt` 提供对应版本源码地址与获取方式，`licenses/yt-dlp-THIRD_PARTY_LICENSES.txt`
> 保留第三方组件声明；源码包不含该二进制。

### 5.3 LGPL-2.1+（FFmpeg 默认构建）

- 动态链接或独立进程使用时义务较轻；
- 分发时需附 LGPL 全文、保留版权声明；
- 用户应能替换 LGPL 组件（独立进程调用天然满足）。

### 5.4 Unlicense / Public Domain（yt-dlp 源码、SQLite）

- 无署名义务，但保留原始声明是良好实践；
- 不提供任何担保。

### 5.5 BSD-3-Clause（Go、modernc.org/sqlite）

- 保留版权声明、条件与免责声明；
- 不得用作者名称为衍生产品背书。

---

## 6. 发布前检查清单

- [ ] `LICENSE`、`NOTICE` 与本文档随发行包提供
- [ ] `THIRD_PARTY_LICENSES.md` 中记录的依赖版本与 `go.mod`、实际安装版本一致
- [ ] 若附带任何第三方二进制，已单独核对其发行形态的许可证（尤其 yt-dlp 的 PyInstaller 版本）
- [ ] 若附带 GPL 组件，已准备对应源码与完整许可证文本
- [ ] 未删除或改写任何第三方版权声明
- [ ] 未在宣传中暗示「官方」「授权下载」等可能导致误解的表述
- [ ] 文档与界面均保留「平台覆盖 ≠ 100% 成功」的说明

---

## 7. 常见问题

**Q：OpenMedia 是 Apache-2.0，是不是就可以随便下载和分发视频？**
A：不是。软件许可证只覆盖代码，视频的版权由权利人决定，与 Apache-2.0 无关。

**Q：我能不能把 yt-dlp.exe 放进我的发行包，让用户开箱即用？**
A：可以，但整个发行包要按 GPLv3+ 履行义务（源码、许可证全文、无额外限制）。
如果不想承担这些义务，就保持「用户自行安装外部工具」的模式。

**Q：我只是调用 yt-dlp 进程，会不会被 GPL 传染？**
A：仅通过命令行与标准输入输出交互、不链接其代码，通常不构成组合作品。这是本项目
架构上的刻意选择，改动调用方式（例如嵌入其库）前必须重新评估。

**Q：商用需要额外授权吗？**
A：Apache-2.0 不限制商用，也不需要向本项目付费或申请授权；但商用场景下的内容版权、
平台条款与第三方工具许可证仍需自行合规。

**Q：文档示例里的链接算不算侵权？**
A：文档只使用占位链接与平台页面示例，不包含媒体文件；如权利人认为示例不当，可按
`docs/COPYRIGHT_POLICY.md` 的流程反馈。
