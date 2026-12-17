"""Exercise the Windows desktop identity with a private, disposable profile."""
import os
import sys
import tempfile
from pathlib import Path

def check():
    os.environ['QT_QPA_PLATFORM'] = 'offscreen'
    with tempfile.TemporaryDirectory() as d:
        os.environ['APPDATA'] = d
        from app import config, gui, APP_NAME, APP_VERSION, bilibili, pan
        from app.settings_dialog import SettingsPanel
        from PySide6.QtGui import QIcon
        root = Path(d) / APP_NAME
        assert APP_NAME == 'CLoudFree' and gui.APP_ID == APP_NAME + '.App'
        assert Path(config.DATA) == root == Path(bilibili.DATA_DIR)
        assert Path(pan.DATA_DIR) == root/'pan'
        assert not hasattr(pan, 'migrate_pandl_accounts')
        assert not hasattr(config, '_auto_migrate')
        assert all(Path(p).parent == root for p in bilibili._OLD_PATHS)
        assert not hasattr(config.Settings(), 'check_app_update')
        assert not hasattr(gui.MainWindow, '_check_app_update')
        app = gui.setup_app(sys.argv)
        assert not QIcon(gui.app_icon_path()).isNull()
        win = gui.MainWindow()
        assert win.windowTitle() == APP_NAME
        view = SettingsPanel(win.central,win)
        assert not hasattr(view, 'app_check_btn')
        assert hasattr(view, 'partial_btn')
        assert view.about_ver.text().startswith(f'版本 v{APP_VERSION} ·')
        # A previous release may have registered a provider no longer installed.
        from app.history import History, PAN
        old = History(str(root / 'upgrade-check.db'))
        try:
            old.conn.execute("INSERT INTO sections(name,platform,builtin,kind) VALUES ('old','retired',1,'pan')")
            old.create_section('custom', kind=PAN)
            rows = old.sections(PAN)
            assert not any(r['platform'] == 'retired' for r in rows)
            assert any(r['name'] == 'custom' for r in rows)
            assert any(r['platform'] == 'quark' for r in rows)
        finally:
            old.conn.close()
        print('Desktop identity, isolated settings and maintenance UI OK:', APP_VERSION)
        win.hide()
        view.hide()
        win.pan.stop()
        win.hotkey.unregister()
        if win.history:
            win.history.conn.close()
        assert app.platformName() == 'offscreen'

if __name__ == '__main__':
    check()
