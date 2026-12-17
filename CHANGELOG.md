# CLoudFree 变更记录

## v1.0 · 2026-12-17 · 首个 GitHub 公开版本

CLoudFree 贡献者基于 [MoyerZhang-Claude / LinkDownloader v2.8.0](https://github.com/MoyerZhang-Claude/link-downloader/tree/v2.8.0) 修改并维护本项目，沿用 GPL 第 3 版。感谢上游作者和所有参与开发、测试与反馈的贡献者。

### Windows 10 / 11 x64

- 粘贴链接即可解析视频和网盘分享，支持选择文件、暂停续传以及查看分段进度。
- 可按网盘选择内置多连接下载或 aria2 双引擎模式，具体速度取决于网络和服务端权限。
- 增加临时文件检查、取消清理和下载状态监控。
- 使用独立的程序图标、安装标识和用户数据目录，关闭上游软件本体的升级推送。
- 提供 Windows 安装包、免安装包、SHA-256 校验文件和自动构建流程。

主要修改涉及 `app`、`pan/internal`、`pan/cmd/pan-engine`、`tools`、`build.spec` 和 `installer.iss`。第三方组件和许可见[第三方说明](THIRD_PARTY_NOTICES.md)。
