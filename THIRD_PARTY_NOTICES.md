# 第三方软件与来源

上游软件及代码版权归原作者所有。项目链接与用途见 [README](README.md)。请将本说明、[GPLv3](LICENSE) 和组件随附许可一起保留。

- LinkDownloader / PanDL 继承上游 GPL-3.0 声明，Copyright (C) 2026 MoyerZhang-Claude。LinkSwift 是协议流程参考，未随包安装脚本。
- FFmpeg 使用 Gyan 的 8.0.1 Essentials 构建，许可见 ffmpeg/LICENSE。[FFmpeg 源码](https://github.com/FFmpeg/FFmpeg/tree/n8.0.1) 和 [Windows 发布来源](https://github.com/GyanD/codexffmpeg/releases/tag/8.0.1)。
- [aria2 1.37.0](https://github.com/aria2/aria2/releases/tag/release-1.37.0) 是独立程序。许可、作者与 OpenSSL 说明位于 _internal/aria2，见 [aria2 源码](https://github.com/aria2/aria2/tree/release-1.37.0)。
- Qt / PySide6 使用动态库，保留其 LGPL 等许可与用户替换兼容库的权利。[Qt 源码](https://download.qt.io/archive/qt/) 和 [Qt for Python 源码](https://code.qt.io/cgit/pyside/pyside-setup.git/)。
- Hanken Grotesk 与 Source Serif 的子集以 VDSans、VDSerif 命名，许可见 app/fonts/OFL.txt。平台标识仅用于辨识相应服务，商标归各自权利人。
- 其他直接和间接依赖版本见 requirements.txt、pan/go.mod、pan/go.sum。安装包中的依赖清单位于 docs/source，字体许可位于 _internal/app/fonts。程序目录 licenses 保存构建时收集到的 Python、Go 许可文件及 Go 模块版本。可选 Deno、外部 NDM 和浏览器扩展没有打入安装包。
- 公开分发二进制时请核对每个随附版本的源代码提供方式、构建脚本和许可证要求。上面的链接用于定位相关项目，不能代替对实际分发内容的核查。
