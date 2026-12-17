# 在 Windows 上构建 CLoudFree

使用 Windows 10 / 11 x64，保持源码目录可写。首次构建需要联网访问 WinGet、PyPI、Go 模块源、NuGet 和 GitHub。不要在源码目录内存放账号、下载内容或个人备份。

## 一键构建

在项目根目录双击 `build.cmd`，或在 PowerShell 中运行 `.\build.cmd`。脚本查找 64 位 Python 3.14 和 Go，缺失时调用 WinGet，安装时可能出现确认提示。没有 WinGet 时可以先手动安装 Python 3.14 x64 和满足 [go.mod](../pan/go.mod) 要求的 Go 工具链，再运行脚本。

脚本使用 `.venv` 和 `build\profile`，安装 [requirements.txt](../requirements.txt) 中的依赖。Go 按 `go.sum` 校验模块。`tools/build.py` 从发布源获取 aria2 1.37.0、FFmpeg 8.0.1 essentials 和 Inno Setup 工具包 6.7.3，检查 SHA-256 后使用。默认缓存为 `.cache`，可设置 `CLOUDFREE_CACHE` 指向独立缓存。校验失败时请核查来源，勿跳过校验。

- `dist\CLoudFree` 包含可直接运行的目录。
- `dist\release` 包含安装程序、免安装 ZIP 和 `SHA256SUMS.txt`。
- 重新构建前请将上述两个输出目录移出 `dist`。脚本会拒绝覆盖已有目录。
- 开发时可在配置好依赖后运行 `python tools/build.py --prepare-only` 生成图标和网盘引擎，再运行 `python main.py`。这种模式应自行提供 FFmpeg。

## 本地检查

在新的 PowerShell 窗口中，从已构建的 Git 仓库根目录运行以下命令。测试配置单独存放，测试完成后关闭该窗口。

```powershell
$env:PYTHONPATH = $PWD.Path
$env:APPDATA = (New-Item -ItemType Directory -Force -Path build\test-profile).FullName
$env:PYTHONUTF8 = '1'
$env:QT_QPA_PLATFORM = 'offscreen'
$env:CGO_ENABLED = '0'
$py = '.\.venv\Scripts\python.exe'
& $py tools/check_public.py
go -C pan test -mod=readonly -trimpath -timeout 420s -tags nowebtorrent,purego_utp ./...
& $py tools/test_core_offline.py
& $py tools/test_identity.py
& $py tools/test_pan_dashboard.py
& $py tools/test_pan_maintenance.py dist\CLoudFree\_internal\pan-engine.exe
```

离线测试可能跳过 Android 及缺少可选工具的场景。发布前另用干净的 Windows 账户验证安装、启动、暂停续传、取消清理和卸载。

## 发布流程

主分支提交、拉取请求和手动触发均执行 Windows 测试与打包。版本号在 `app/__init__.py` 中以数字格式填写，如 `1.0`。推送对应的标签（如 `v1.0`）还会创建 GitHub Release 草稿。普通构建只有读取仓库的权限。发布任务使用仓库自带的令牌，需要写入 Release 的权限。

公开前复核差异、源码和附件，核对校验值、第三方许可及对应源码的提供方式，补齐变更记录和已知限制。默认构建未做代码签名。审核后再手动发布草稿。

