"""Preflight check for a Git checkout. Only report paths, never matched values."""
import re
import subprocess
from pathlib import Path

blocked = re.compile(r'(?i)(^|/)(\.env.*|\.venv|data|downloads?|browser_profile|cookies?|avatar|build|dist|logs?|pan/bin|accounts\.dat|api\.txt|client\.json|config\.json|tasks\.json|token\.bin|settings\.json|retry_urls\.json|.*\.(db|sqlite\w*|session|pandl|log|exe|dll|apk|zip|key|pem|jks|pfx|p12|bak|dmp))(/|$)')
credentials = re.compile(rb'-----BEGIN (?:\w+ )?PRIVATE KEY-----|(?:gh[pousr]_|github_pat_|AKIA|AIza|sk-proj-)[\w-]{20,}|(?:BDUSS|__puus|SESSDATA)=[\w%+/=-]{26,}|(?i:[a-z]:[\\/]Users[\\/](?!Public|Default|user[\\/]|test[\\/]|%)[a-zA-Z\d_-]{3,}[\\/])')
def main():
    names = subprocess.check_output(['git','ls-files','--cached','--others','--exclude-standard','-z']).decode().split('\0')
    bad = []
    for name in filter(None, names):
        p = Path(name)
        if p.is_symlink() or blocked.search(name) or p.stat().st_size > 10*1024**2 or credentials.search(p.read_bytes()):
            bad.append(name)
    if bad:
        raise SystemExit('Review these files before publication:\n'+'\n'.join(bad))
    print('Public tree preflight OK:',len(names)-1,'files')
if __name__=='__main__':
    main()
