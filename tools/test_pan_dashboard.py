"""Run with QT_QPA_PLATFORM=offscreen and a temporary APPDATA."""
import math
import os
import sys
import time
from pathlib import Path
from types import SimpleNamespace

from PySide6.QtWidgets import QApplication, QVBoxLayout, QWidget
from PySide6.QtGui import QFontDatabase
from PySide6.QtCore import Qt
from app import pan, theme
from app.pan_ui import PanBatchView, PanMixin
from app.pan_monitor import verification
from app.settings_dialog import SettingsPanel, _Desc


def check_accounts():
    alerts = []
    account = dict(provider='quark', loggedIn=True, checked=True, expired=True)
    host = SimpleNamespace(_pan_expired=set(), settings=SimpleNamespace(notify_done=False),
                           notify=lambda message, kind: alerts.append(message))
    for expired in (True, True, False, True):
        PanMixin.pan_account_checked(host, dict(account, expired=expired))
    assert len(alerts) == 2
    panel = SimpleNamespace(pan_accounts={'quark': account}, pan_overview=_Desc(), pan_offline=set())
    SettingsPanel._pan_summary(panel)
    assert '已失效 1' in panel.pan_overview.text()
    panel.pan_offline.add('quark')
    SettingsPanel._pan_summary(panel)
    assert '待确认 1' in panel.pan_overview.text()


def run():
    app = QApplication([])
    if app.platformName() == 'offscreen':
        for f in ('msyh.ttc', 'msyhbd.ttc'):
            QFontDatabase.addApplicationFont(str(Path(os.environ.get('WINDIR', 'C:/Windows')) / 'Fonts' / f))
    out = Path(os.environ['APPDATA'])
    out.mkdir(parents=True, exist_ok=True)
    engine = pan.Engine()
    engine.alive = True
    win = SimpleNamespace(pan=engine, cloud_status=lambda _: ('', ''))
    for mode in ('light', 'dark'):
        theme.apply(app, mode)
        window = QWidget()
        window.setAttribute(Qt.WA_DontShowOnScreen)
        layout = QVBoxLayout(window)
        layout.setSpacing(12)
        for idx, provider in enumerate(('baidu', 'quark', 'pan123')):
            title = ['城市漫步 · 4K 样片.mp4', '摄影素材合集', '项目资料.zip'][idx]
            row = dict(id=idx, provider=provider, share_id='', title=title, url='', save_dir='D:/Downloads',
                       task_ids=[provider], ts=0, state='active', record_id=0)
            task = dict(id=provider, name=title, provider=provider, status=pan.RUNNING, size=1024**3,
                        downloaded=(idx+1)*276*1024**2, phase='正在下载 · 多线程分段 · 30秒均速')
            engine.tasks[provider] = task
            batch = pan.Batch(row)
            card = PanBatchView(win, batch, False)
            layout.addWidget(card)
            speed = (184, 675, 1450)[idx]*1024
            conns = 4 if idx == 0 else 8
            count = (7, 13, 22)[idx]
            parts = [dict(done=1000 if i < count else (160 + i*73 % 660 if i < count + conns else 0),
                          busy=count <= i < count + conns) for i in range(32)]
            engine._dispatch(dict(event='progress', data=dict(items=[dict(id=provider, instant=int(speed*1.2),
                              speed=speed, conns=conns, parts=parts)])))
            assert batch.stats(engine)['conns'] == conns and batch.stats(engine)['instant'] > speed
            assert len(batch.stats(engine)['part_rows'][0][1]) == 32
            for i in range(120):
                avg = speed*(.94+.1*math.cos(i/9+idx))*min(1, i/20)
                card.monitor.points.append((time.monotonic()-60+i/2, avg*(1+.3*math.sin(i*.6)+.24*math.cos(i*2)),avg))
            card.refresh(sample=True)
            if idx == 2:
                task.update(status=pan.FAILED, retryAt=int(time.time()*1000)+5000)
                card.refresh()
                assert batch.stats(engine)['active'] and not batch.stats(engine)['failed']
                assert card.monitor.isHidden() and '自动重试' in card.status.text()
                task.update(status=pan.COMPLETED, retryAt=0, verified='MD5', filePath='D:/Downloads/'+title)
                card.refresh()
                assert 'MD5' in verification([task])
            compact = PanBatchView(win, batch, True)
            compact.refresh(sample=True)
        window.resize(820, window.sizeHint().height())
        window.show()
        app.processEvents()
        window.adjustSize()
        window.resize(820, window.height())
        app.processEvents()
        assert window.grab().save(str(out / (mode+'.png')))
        window.resize(550, window.height())
        app.processEvents()
        assert window.grab().save(str(out / (mode+'-small.png')))
        window.close()
        check_accounts()
    print('Dashboard checks passed')


if __name__ == '__main__':
    def fail(*args):
        sys.__excepthook__(*args)
        os._exit(1)
    sys.excepthook = fail
    run()
