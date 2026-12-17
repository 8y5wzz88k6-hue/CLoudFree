# CLoudFree

Windows 10 / 11 x64 的开源下载工具。把分享链接粘贴到同一个窗口，选择文件，查看进度、连接数和校验结果。

**CLoudFree v1.0 是独立维护的社区衍生版**，基于 [LinkDownloader v2.8.0](https://github.com/MoyerZhang-Claude/link-downloader/tree/v2.8.0)。本仓库面向 Windows，目前不发布 Android 版本。与上游开发团队及各网盘服务方没有官方隶属关系。

## 快速开始

1. 前往 [v1.0 发布页](https://github.com/8y5wzz88k6-hue/CLoudFree/releases/tag/v1.0)，选择安装版 `CLoudFree-v1.0-Setup.exe` 或免安装版 `CLoudFree-v1.0-Portable.zip`。也可以按[构建说明](docs/BUILD.md)从源码构建。
2. 用 PowerShell 运行 `Get-FileHash .\CLoudFree-v1.0-Portable.zip -Algorithm SHA256`，与同一版本的 `SHA256SUMS.txt` 核对。安装版请替换文件名。本版未做代码签名。
3. 运行安装程序，或完整解压免安装包后打开 `CLoudFree.exe`。常规下载无需另装 Python、Go、油猴、NDM 或 Aria2。
4. 粘贴有权访问的链接，根据平台提示输入提取码或登录。选中文件并点击「下载」。默认保存到 `%USERPROFILE%\Downloads\CLoudFree`。

[使用教程和常见问题](docs/USAGE.md) · [构建与发布](docs/BUILD.md) · [版本变化](CHANGELOG.md) · [贡献指南](CONTRIBUTING.md) · [隐私与反馈](SECURITY.md)

## 下载方式

- 支持百度网盘、夸克网盘、123 云盘、PikPak 和 MEGA。视频下载、字幕、弹幕、二维码、Telegram 及磁力任务沿用上游的相关功能，各平台可用性会变化。
- 默认使用内置下载器。支持 Range 的直链可按段并行下载，最多 32 路，并受平台、文件大小和用户设置限制。大文件持续慢速时会比较不同分段大小。MEGA 按偏移解密并校验。
- 可按网盘选择原生模式、内置高速或与 aria2 协作的双引擎。另有可选的 NDM 外部模式，需自行安装兼容版本。本项目不分发 NDM 或浏览器扩展。
- 暂停保留断点，取消后清理临时文件，文件占用时重试。可在「设置 → 下载 → 网盘临时文件」逐项检查遗留的 `.pandl` 文件。
- 软件本体没有原版升级推送。视频解析内核和可选运行时有独立的更新机制。免安装版也使用 `%APPDATA%\CLoudFree`，与本项目安装版共享设置，与原版分开。

仅下载获授权的内容。服务端可能要求登录、临时转存、验证码、付费权限或限制带宽。多连接不保证提高速度。请遵守平台规则和适用法律。

## 感谢开源社区

CLoudFree 建立在许多开发者长期的公开工作之上。感谢大家分享源码、维护协议适配、撰写文档、测试和报告问题。希望这里的改动也能对其他使用者和贡献者有帮助。

| 项目 | 在 CLoudFree 中的用途 |
| --- | --- |
| [MoyerZhang-Claude / LinkDownloader](https://github.com/MoyerZhang-Claude/link-downloader) | 桌面应用、下载队列和多平台解析的上游代码 |
| [MoyerZhang-Claude / PanDL](https://github.com/MoyerZhang-Claude/cloud-drive-link-parsing) | 随上游整合的 Go 网盘引擎和平台适配 |
| [hmjz100 / LinkSwift](https://github.com/hmjz100/LinkSwift) | 百度分享页请求流程的参考。使用应用自己的会话，不运行油猴脚本 |
| [yt-dlp](https://github.com/yt-dlp/yt-dlp)、[yt-dlp-ejs](https://github.com/yt-dlp/ejs)、[Deno](https://github.com/denoland/deno) | 视频提取、脚本支持和可选 JavaScript 运行时 |
| [FFmpeg](https://github.com/FFmpeg/FFmpeg)、[GyanD / codexffmpeg](https://github.com/GyanD/codexffmpeg) | 合并音视频、转码、媒体信息及 Windows 构建 |
| [aria2](https://github.com/aria2/aria2) | 双引擎模式下的可选分段调度 |
| [gotd / td](https://github.com/gotd/td)、[anacrolix / torrent](https://github.com/anacrolix/torrent) | Telegram 客户端和 BT 下载 |
| [curl_cffi](https://github.com/lexiforest/curl_cffi)、[Requests](https://github.com/psf/requests)、[Go](https://github.com/golang/go) | 网络请求与网盘引擎运行基础 |
| [Qt for Python / PySide6](https://code.qt.io/cgit/pyside/pyside-setup.git/)、[Segno](https://github.com/heuer/segno)、[ZXing-C++](https://github.com/zxing-cpp/zxing-cpp)、[go-qrcode](https://github.com/skip2/go-qrcode) | 桌面界面和二维码的生成与识别 |
| [Hanken Grotesk](https://github.com/HankenDesignCo/Hanken-Grotesk)、[Source Serif](https://github.com/adobe-fonts/source-serif) | 上游随附的拉丁字体子集 |
| [CPython](https://github.com/python/cpython)、[PyInstaller](https://github.com/pyinstaller/pyinstaller)、[Inno Setup](https://github.com/jrsoftware/issrc)、[WinGet 清单](https://github.com/microsoft/winget-pkgs) | 应用运行、打包和构建依赖校验 |

欢迎提交文档改进、最小复现、兼容性修复和测试。请把本分支遇到的问题提交给本仓库，避免给上游维护者带来额外工作。

## 许可

Copyright (C) 2026 MoyerZhang-Claude。CLoudFree 贡献者于 2026-12-17 修改了上游代码，具体见 [CHANGELOG](CHANGELOG.md)。本项目沿用 [GNU GPL 第 3 版](LICENSE)，按现状提供，不附带担保。第三方组件保留各自的版权和许可，详见[第三方说明](THIRD_PARTY_NOTICES.md)、[Python 依赖](requirements.txt)及 [Go 模块清单](pan/go.mod)。
