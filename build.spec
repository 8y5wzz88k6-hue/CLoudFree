# PyInstaller 打包配置：  .venv\Scripts\python.exe -m PyInstaller build.spec --noconfirm
from PyInstaller.utils.hooks import collect_data_files, collect_submodules

hiddenimports = collect_submodules('yt_dlp_ejs') + ['curl_cffi']
# app/fonts：界面英文字体 VDSans / VDSerif（Hanken Grotesk、Source Serif 4 子集，OFL 授权）；界面图标用 QtSvg 渲染
datas = [('app/icon.ico', 'app'), ('app/fonts', 'app/fonts')] + collect_data_files('yt_dlp_ejs')
# 记下自带的 yt-dlp 版本：在线更新过的内核只有比它新时才用（app/core_update.py）
import os  # noqa: E402
import yt_dlp.version as _ytv  # noqa: E402
os.makedirs('build', exist_ok=True)
with open('build/ytdlp_version.txt', 'w', encoding='utf-8') as _f:
    _f.write(_ytv.__version__)
datas.append(('build/ytdlp_version.txt', '.'))
# 记下自带的依赖库版本：在线更新内核前核对新内核的要求，对不上就不装（app/core_update.py 的 dep_conflicts）
import json  # noqa: E402
from importlib import metadata as _md  # noqa: E402
_deps = {}
for _name in ('curl-cffi', 'websockets', 'requests', 'urllib3', 'certifi', 'brotli', 'mutagen', 'pycryptodomex'):
    try:
        _deps[_name] = _md.version(_name)
    except _md.PackageNotFoundError:
        pass
with open('build/bundled_deps.json', 'w', encoding='utf-8') as _f:
    json.dump(_deps, _f)
datas.append(('build/bundled_deps.json', '.'))

excludes = ['tkinter', 'unittest', 'pydoc', 'PySide6.QtNetwork', 'PySide6.QtQml', 'PySide6.QtQuick',
            'PySide6.QtSql', 'PySide6.QtTest', 'PySide6.QtXml', 'PySide6.QtOpenGL', 'PySide6.QtPdf',
            'PySide6.QtDBus', 'PySide6.QtConcurrent', 'PySide6.QtPrintSupport']

# 网盘解析下载引擎（Go 编写，源码在 pan/；build.cmd 会先编译它）放进 _internal，由 app/pan.py 启动
binaries = [('pan/bin/pan-engine.exe', '.')]
# Optional, pinned portable scheduler. Retain the license files alongside it.
if not os.path.isfile('pan/bin/aria2/aria2c.exe'):
    raise SystemExit('Run build.cmd to prepare aria2 first.')
else:
    datas.extend(('pan/bin/aria2/' + n, 'aria2') for n in ('aria2c.exe','COPYING','LICENSE.OpenSSL','AUTHORS'))
# 识别二维码的 zxing-cpp（app/qr_import.py 里用到才导入）：它的 VC 运行库放在包外的 zxing_cpp.libs，要单独带上
from PyInstaller.utils.hooks import collect_delvewheel_libs_directory  # noqa: E402
hiddenimports.append('zxingcpp')
datas, binaries = collect_delvewheel_libs_directory('zxingcpp', libdir_name='zxing_cpp.libs', datas=datas, binaries=binaries)

a = Analysis(['main.py'], pathex=['.'], hiddenimports=hiddenimports, datas=datas, binaries=binaries, excludes=excludes)
# api-ms-win-*.dll、ucrtbase.dll 是 Windows 10 起系统自带的运行库，自己带的那份系统根本不用。它们和系统文件同名，安装时
# 偏偏写不进去（两例反馈都是「MoveFile 失败，错误代码 5」，多半是杀毒软件拦的），所以不带了
a.binaries = [b for b in a.binaries if not os.path.basename(b[0]).lower().startswith(('api-ms-win-', 'ucrtbase'))]
pyz = PYZ(a.pure)
# exe 用英文名：exe 文件名是中文时，部分电脑一启动约 5 秒就闪退（DirectWrite 抛异常，见 GitHub #5、#21），
# 改成英文名就好；文件夹名是中文没关系，所以文件夹、快捷方式、窗口标题照旧叫「CLoudFree」
from PyInstaller.utils.win32.versioninfo import (
    VSVersionInfo, FixedFileInfo, StringFileInfo, StringStruct, StringTable, VarFileInfo, VarStruct,
)
from tools.make_portable_zip import version
release = version()
numbers = tuple(int(n) for n in release.split('.'))
fixed_version = numbers + (0,) * (4 - len(numbers))
windows_version = VSVersionInfo(
    ffi=FixedFileInfo(filevers=fixed_version, prodvers=fixed_version, flags=0, fileType=1),
    kids=[
        StringFileInfo([StringTable('040904B0', [
            StringStruct('ProductName', 'CLoudFree'),
            StringStruct('FileDescription', 'CLoudFree'),
            StringStruct('FileVersion', release),
            StringStruct('ProductVersion', 'v' + release),
            StringStruct('OriginalFilename', 'CLoudFree.exe'),
        ])]),
        VarFileInfo([VarStruct('Translation', [1033, 1200])]),
    ],
)
exe = EXE(pyz, a.scripts, [], exclude_binaries=True, name='CLoudFree', icon='app/icon.ico', version=windows_version,
          console=False, upx=False)
coll = COLLECT(exe, a.binaries, a.datas, name='CLoudFree', upx=False)
