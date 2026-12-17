"""网盘任务的速度趋势和校验结果。只在内存保留当前下载最近一分钟的数据。"""
from collections import deque
import time

from PySide6.QtCore import QPointF, QRectF, Qt
from PySide6.QtGui import QLinearGradient, QPainter, QPainterPath, QPen
from PySide6.QtWidgets import QSizePolicy, QWidget

from . import theme
from .pan import fmt_bytes, human_eta
from .theme import c


_TINTS = {
    'baidu': ('#1467CF', '#72B0FF'), 'quark': ('#6353CE', '#B1A1FF'),
    'pan123': ('#047F7D', '#51D6C9'), 'mega': ('#C13B41', '#FF9097'),
    'pikpak': ('#A05B0E', '#F5B85C'),
}


def drive_color(provider, alpha=1.0):
    pair = _TINTS.get(provider)
    return c(pair[int(theme.is_dark())] if pair else 'text3', alpha)


def verification(tasks):
    checked = [t.get('verified') for t in tasks if t.get('verified')]
    lengths = checked.count('文件大小')
    if not checked:
        return '无可用校验信息'
    if len(checked) == len(tasks) and len(set(checked)) == 1:
        return '大小一致' if lengths else f'{checked[0]} 校验通过'
    parts = []
    if len(checked) > lengths:
        parts.append(f'{len(checked) - lengths} 个校验通过')
    if lengths:
        parts.append(f'{lengths} 个仅核对大小')
    if len(checked) < len(tasks):
        parts.append(f'{len(tasks) - len(checked)} 个无校验信息')
    return ' · '.join(parts)


class TransferMonitor(QWidget):
    def __init__(self, provider):
        super().__init__()
        self.provider = provider
        self.points = deque(maxlen=125)
        self.values = []
        self.rows = []
        self.setSizePolicy(QSizePolicy.Expanding, QSizePolicy.Fixed)
        self.setFixedHeight(66)
        self.hide()

    def refresh(self, st, sample=False):
        if not st['running']:
            self.points.clear()
            self.hide()
            return
        self.show()
        self.rows = st.get('part_rows', [])
        height = 66 + 44 * len(self.rows)
        if self.height() != height:
            self.setFixedHeight(height)
        now = time.monotonic()
        if sample:
            if self.points and now - self.points[-1][0] > 3:
                self.points.clear()
            self.points.append((now, st['instant'], st['speed']))
            while self.points and now - self.points[0][0] > 60:
                self.points.popleft()
        self.values = [
            ('实时速度', f"{fmt_bytes(st['instant'])}/s"),
            ('平均速度', f"{fmt_bytes(st['speed'])}/s"),
            ('连接数', str(st['conns'])),
            ('预计剩余', human_eta(st['eta']) or '—'),
        ]
        tip = '最近 60 秒，细线为实时速度，粗线为平均速度。稳定模式使用最近 30 秒均速。'
        details = '   '.join(k + '  ' + v for k, v in self.values)
        if self.rows:
            tip += '\n每格代表文件中的一段。实色为已写入进度，描边表示正在传输。'
            details += ''.join(f'\n{name}   {len(parts)} 段   {conns} 个连接' for name, parts, conns in self.rows)
        self.setAccessibleName(details)
        self.setToolTip(tip + '\n' + details)
        self.update()

    def _draw_segments(self, p, width):
        for row, (name, parts, conns) in enumerate(self.rows):
            top = 62 + row * 44
            complete = sum(1 for part in parts if part['done'] == 1000)
            font = self.font()
            font.setPixelSize(12)
            p.setFont(font)
            right = f'已完成 {complete}/{len(parts)} 段    ·    {conns} 个连接    ·    可续传'
            space = p.fontMetrics().horizontalAdvance(right) + 12
            title = name if len(self.rows) > 1 else '分段进度'
            text = p.fontMetrics().elidedText(title, Qt.ElideRight, max(0, width - space - 28))
            p.setPen(c('text2'))
            line = QRectF(13, top, width - 26, 18)
            p.drawText(line, Qt.AlignLeft | Qt.AlignVCenter, text)
            p.drawText(line, Qt.AlignRight | Qt.AlignVCenter, right)
            cell = (width - 24) / len(parts)
            for i, part in enumerate(parts):
                rect = QRectF(13 + i * cell, top + 22, cell - 2, 11)
                p.setPen(Qt.NoPen)
                p.setBrush(drive_color(self.provider, .14))
                p.drawRoundedRect(rect, 2, 2)
                fraction = part['done'] / 1000
                if fraction > 0:
                    p.setBrush(drive_color(self.provider, 1 if fraction == 1 else .68))
                    p.drawRoundedRect(QRectF(rect.x(), rect.y(), max(1, rect.width() * fraction), 11), 2, 2)
                if part.get('busy'):
                    p.setPen(QPen(drive_color(self.provider), 1))
                    p.setBrush(Qt.NoBrush)
                    p.drawRoundedRect(rect, 2, 2)

    def paintEvent(self, event):
        p = QPainter(self)
        p.setRenderHint(QPainter.Antialiasing)
        width = self.width()
        p.setPen(Qt.NoPen)
        p.setBrush(drive_color(self.provider, 0.09 if theme.is_dark() else 0.045))
        p.drawRoundedRect(QRectF(self.rect()), 10, 10)
        self._draw_segments(p, width)
        p.setBrush(Qt.NoBrush)
        graph = max(70, min(width * .35, width - 385))
        x = graph + 14
        for i, ((key, value), part) in enumerate(zip(self.values, (.30, .30, .15, .25))):
            w = (width - graph - 20) * part
            for top, text, size, bold in ((9, key, 11, False), (29, value, 14, True)):
                font = self.font()
                font.setPixelSize(size)
                font.setBold(bold)
                p.setFont(font)
                p.setPen(drive_color(self.provider) if bold and i == 1 else c('text' if bold else 'text2'))
                shown = p.fontMetrics().elidedText(text, Qt.ElideRight, max(0, int(w - 2)))
                p.drawText(QRectF(x, top, w, 23), Qt.AlignLeft | Qt.AlignVCenter, shown)
            x += w
        left, right = 13, graph - 4
        for y in (13, 33, 53):
            p.setPen(QPen(c('border'), 1))
            p.drawLine(QPointF(left, y), QPointF(right, y))
        if not self.points:
            return
        peak = max(1, max(max(r[1:]) for r in self.points))
        now = self.points[-1][0]
        for series in (1, 2):
            path = QPainterPath()
            for i, row in enumerate(self.points):
                x = right - (now-row[0]) / 60 * (right-left)
                y = 53 - row[series] / peak * 40
                (path.lineTo if i else path.moveTo)(x, y)
            if series == 2:
                fill = QPainterPath(path)
                fill.lineTo(right, 53)
                fill.lineTo(path.pointAtPercent(0).x(), 53)
                grad = QLinearGradient(0, 13, 0, 54)
                grad.setColorAt(0, drive_color(self.provider, .21))
                grad.setColorAt(1, drive_color(self.provider, .01))
                p.fillPath(fill, grad)
            p.setBrush(Qt.NoBrush)
            p.setPen(QPen(drive_color(self.provider, .42 if series == 1 else 1), 1.2 if series == 1 else 2))
            p.drawPath(path)
        p.setPen(Qt.NoPen)
        p.setBrush(drive_color(self.provider))
        p.drawEllipse(QPointF(right, y), 3, 3)
