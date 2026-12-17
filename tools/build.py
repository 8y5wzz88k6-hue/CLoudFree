"""Windows x64 build. Verified archives only. Never package the working directory."""
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import sys
import zipfile
from importlib import metadata
from make_portable_zip import version, find_personal, make_zip

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
CACHE = Path(os.environ.get('CLOUDFREE_CACHE', ROOT / '.cache')).resolve()
APP = ROOT / 'dist/CLoudFree'
OUT = ROOT / 'dist/release'
VERSION = version()
ASSETS = {
    'inno': ('https://api.nuget.org/v3-flatcontainer/tools.innosetup/6.7.3/tools.innosetup.6.7.3.nupkg',
             'f780898e402ff80612cc8d9fcb8c6e02932bd1cb4c900ffdaa31f9341cfb49f4'),
    'ffmpeg': ('https://github.com/GyanD/codexffmpeg/releases/download/8.0.1/ffmpeg-8.0.1-essentials_build.zip',
               'e2aaeaa0fdbc397d4794828086424d4aaa2102cef1fb6874f6ffd29c0b88b673'),
    'aria': ('https://github.com/aria2/aria2/releases/download/release-1.37.0/aria2-1.37.0-win-64bit-build1.zip',
             '67d015301eef0b612191212d564c5bb0a14b5b9c4796b76454276a4d28d9b288'),
}

def digest(path):
    with path.open('rb') as f:
        return hashlib.file_digest(f, 'sha256').hexdigest()

def run(*args, cwd=ROOT):
    subprocess.run(args, cwd=cwd, check=True)

def archive(name):
    url, expected = ASSETS[name]
    CACHE.mkdir(parents=True, exist_ok=True)
    path = CACHE / (name + '.zip')
    if not path.is_file() or digest(path) != expected:
        tmp = path.with_suffix('.download')
        run('curl.exe', '-fSL', '--retry', '3', '--proto', '=https', '--proto-redir', '=https',
            '--max-time', '1200', '-o', tmp, url)
        if digest(tmp) != expected:
            raise RuntimeError('Checksum mismatch for ' + name)
        tmp.replace(path)
    return zipfile.ZipFile(path)

def copy_member(z, name, dest):
    src, = [s for s in z.namelist() if s.endswith('/' + name)]
    dest.parent.mkdir(parents=True, exist_ok=True)
    with z.open(src) as stream, dest.open('wb') as f:
        shutil.copyfileobj(stream, f)

def prepare():
    if (ROOT/'.git').exists():
        run(sys.executable, 'tools/check_public.py')
    if any(p.name != 'README.md' for p in Path('pan/internal/provider/telegram/builtin').iterdir()):
        raise SystemExit('Private Telegram credentials cannot be embedded in a public build.')
    os.environ.update(CGO_ENABLED='0', PYTHONPATH=str(ROOT), PYTHONUTF8='1')
    aria = Path('pan/bin/aria2')
    with archive('aria') as z:
        for name in ('aria2c.exe', 'COPYING', 'LICENSE.OpenSSL', 'AUTHORS'):
            copy_member(z, name, aria / name)
    engine = Path('pan/bin/pan-engine.exe')
    run('go', 'build', '-mod=readonly', '-buildvcs=false', '-tags', 'nowebtorrent,purego_utp',
        '-trimpath', f'-ldflags=-s -w -X main.version={VERSION}', '-o', 'bin/pan-engine.exe', './cmd/pan-engine', cwd=ROOT/'pan')
    run(sys.executable, 'tools/icon.py')
    return engine

def notices():
    for name in ('LICENSE', 'README.md', 'THIRD_PARTY_NOTICES.md', 'CHANGELOG.md'):
        shutil.copy2(name, APP / name)
    (APP/'docs').mkdir(exist_ok=True)
    for name in ('docs/USAGE.md', 'docs/BUILD.md', 'CONTRIBUTING.md', 'SECURITY.md'):
        shutil.copy2(name, APP/name)
    for name in ('requirements.txt','pan/go.mod','pan/go.sum','pan/internal/provider/telegram/builtin/README.md'):
        dst = APP/'docs'/'source'/name.replace('pan/', 'modules/', 1)
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(name, dst)
    for name in ('README.md', 'docs/BUILD.md', 'docs/USAGE.md'):
        dest = APP/name
        s = dest.read_text(encoding='utf8')
        prefix = 'docs/source/' if name == 'README.md' else 'source/'
        for path in ('requirements.txt', 'pan/go.mod', 'pan/internal/provider/telegram/builtin/README.md'):
            s = s.replace('(' + ('' if name == 'README.md' else '../') + path + ')', '(' + prefix + path.replace('pan/', 'modules/', 1) + ')')
        dest.write_text(s, encoding='utf8')
    target = APP / 'licenses'
    target.mkdir(exist_ok=True)
    python_license = Path(sys.base_prefix)/'LICENSE.txt'
    if python_license.is_file():
        shutil.copy2(python_license, target/'CPython-LICENSE.txt')
    modules = subprocess.check_output(['go', 'list', '-mod=readonly', '-deps', '-tags',
        'nowebtorrent,purego_utp', '-f', '{{if .Module}}{{.Module.Path}}|{{.Module.Dir}}{{end}}',
        './cmd/pan-engine'], cwd=ROOT/'pan', encoding='utf8')
    for module in sorted(set(modules.splitlines())):
        if not module:
            continue
        name, folder = module.split('|', 1)
        if not folder or Path(folder).resolve() == ROOT/'pan':
            continue
        for src in Path(folder).iterdir():
            if src.is_file() and src.name.lower().startswith(('license', 'copying', 'notice', 'copyright')):
                dst = target/'go'/name/src.name
                dst.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(src, dst)
    for dist in metadata.distributions():
        for f in dist.files or ():
            if not f.parts[0].endswith('.dist-info') or not f.name.lower().startswith(('license','copying','notice','copyright')):
                continue
            src = dist.locate_file(f)
            if src.is_file():
                dst = target.joinpath(*f.parts)
                dst.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(src,dst)
    with (target/'go-modules.txt').open('wb') as out:
        subprocess.run(['go','version','-m','pan/bin/pan-engine.exe'],stdout=out,check=True)

def package():
    if os.environ.get('GITHUB_REF_TYPE') == 'tag' and os.environ['GITHUB_REF_NAME'] != 'v'+VERSION:
        raise SystemExit('Tag must match app/__init__.py')
    # A stale dist tree may contain user files. Do not overwrite it.
    if APP.exists() or OUT.exists():
        raise SystemExit('Move dist/CLoudFree and dist/release out of dist before rebuilding.')
    run(sys.executable, '-m', 'PyInstaller', '--clean', 'build.spec')
    with archive('ffmpeg') as z:
        for name in ('ffmpeg.exe','ffprobe.exe','LICENSE'):
            copy_member(z, name, APP/'ffmpeg'/name)
    with archive('inno') as z:
        z.extractall(ROOT/'build/inno')
    finish_packages()

def finish_packages():
    notices()
    hits = find_personal(str(APP))
    if hits:
        raise SystemExit('Blocked unexpected files: '+repr(hits))
    OUT.mkdir(parents=True)
    run(ROOT/'build/inno/tools/ISCC.exe', '/Qp', '/DAppVersion='+VERSION, 'installer.iss')
    setup = OUT/f'CLoudFree-v{VERSION}-Setup.exe'
    portable = OUT/f'CLoudFree-v{VERSION}-Portable.zip'
    make_zip(str(APP),str(portable))
    (OUT/'SHA256SUMS.txt').write_text(''.join(f'{digest(p)}  {p.name}\n' for p in (setup,portable)),encoding='ascii')

if __name__=='__main__':
    prepare()
    if '--prepare-only' not in sys.argv:
        package()
