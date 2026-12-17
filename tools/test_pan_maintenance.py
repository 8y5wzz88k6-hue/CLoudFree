"""Offscreen settings test using the real scan/cleanup RPC in a disposable folder."""
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path
from types import SimpleNamespace

from PySide6.QtCore import QTimer, Qt
from PySide6.QtWidgets import QApplication, QWidget, QPushButton, QListWidget
from app import ui, theme
from app.settings_dialog import SettingsPanel, _Desc


class LocalEngine:
    def __init__(self, proc):
        self.proc = proc
        self.rid = 0

    def call(self, method, params, callback):
        self.rid += 1
        self.proc.stdin.write(json.dumps(dict(id=self.rid, method=method, params=params)) + '\n')
        self.proc.stdin.flush()
        while True:
            line = self.proc.stdout.readline()
            assert line
            response = json.loads(line)
            if response.get('id') == self.rid:
                assert not response.get('error'), response.get('error')
                callback(response.get('result'), None)
                return


def run():
    app = QApplication([])
    assert app.platformName() == 'offscreen'
    theme.apply(app, 'dark')
    host = QWidget()
    host.resize(930, 640)
    host.show()
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp) / 'Downloads'
        folder.mkdir()
        ready = folder / 'archive.zip'
        pending = folder / 'keep.zip.pandl'
        orphan = folder / 'old.zip.pandl'
        for file in (ready, pending, orphan):
            file.write_bytes(b'untouched')
        # An unavailable provider must not appear or restart on Resume All.
        old = Path(tmp) / 'Data'
        old.mkdir()
        tasks = [dict(id='old1', provider='retired', status='running', source={}),
                 dict(id='old2', provider='retired', status='failed', needLogin=True, source={})]
        (old / 'tasks.json').write_text(json.dumps({'tasks': tasks}), encoding='utf8')
        with subprocess.Popen([sys.argv[1], '-data', str(Path(tmp) / 'Data'), '-download', str(folder)],
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE, encoding='utf-8',
                              creationflags=getattr(subprocess, 'CREATE_NO_WINDOW', 0)) as proc:
            try:
                from app import APP_VERSION
                handshake = json.loads(proc.stdout.readline())
                assert handshake['event'] == 'ready'
                assert handshake['data']['version'] == APP_VERSION, 'Engine and app versions differ'
                client = LocalEngine(proc)
                def check_empty(rows, err):
                    assert not err and not rows
                client.call('listTasks', {}, check_empty)
                client.call('resumeAll', {}, lambda *_: None)
                client.call('listTasks', {}, check_empty)
                panel = SimpleNamespace(win=SimpleNamespace(pan=client), host=host,
                                        s=SimpleNamespace(download_dir=str(folder)), partial_btn=QPushButton(),
                                        partial_desc=_Desc(), isVisible=host.isVisible, window=host.window)
                def select():
                    dlg = next(d for d in host.findChildren(ui.Dialog) if d.isVisible())
                    listing = dlg.findChild(QListWidget)
                    assert listing.count() == 2
                    rows = [listing.item(i) for i in range(listing.count())]
                    assert all(row.checkState() == Qt.Unchecked for row in rows)
                    button = next(b for b in dlg.findChildren(QPushButton) if b.text().startswith('删除选中项'))
                    assert not button.isEnabled()
                    next(row for row in rows if orphan.name in row.text()).setCheckState(Qt.Checked)
                    assert button.isEnabled()
                    QTimer.singleShot(50, confirm)
                    button.click()
                def confirm():
                    dlg = next(d for d in host.findChildren(ui.Dialog) if d.isVisible())
                    next(b for b in dlg.findChildren(QPushButton) if b.text() == '确认删除').click()
                QTimer.singleShot(50, select)
                SettingsPanel._scan_partials(panel)
                assert '已删除 1' in panel.partial_desc.text(), panel.partial_desc.text()
                assert not orphan.exists() and ready.read_bytes() == pending.read_bytes() == b'untouched'
                print('OK: scan, unchecked default, confirm, cleanup and protected files')
            finally:
                proc.stdin.close()
                proc.wait(timeout=10)


if __name__ == '__main__':
    def fail(*args):
        sys.__excepthook__(*args)
        os._exit(1)
    sys.excepthook = fail
    run()
