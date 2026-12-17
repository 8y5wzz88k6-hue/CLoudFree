"""Generate a multi-resolution Windows icon from the desktop brand mark."""
import struct
from pathlib import Path
from PySide6.QtCore import QBuffer, QIODevice, QRectF, Qt
from PySide6.QtGui import QColor, QImage, QPainter, QLinearGradient
from app.ui import spark_paths

def render(size):
    im = QImage(size, size, QImage.Format_ARGB32_Premultiplied)
    im.fill(Qt.transparent)
    p = QPainter(im)
    p.setRenderHint(QPainter.Antialiasing)
    p.scale(size / 100, size / 100)
    p.setPen(Qt.NoPen)
    grad = QLinearGradient(8, 6, 90, 95)
    grad.setColorAt(0, QColor('#18a8ae'))
    grad.setColorAt(1, QColor('#2641aa'))
    p.setBrush(grad)
    p.drawRoundedRect(QRectF(2, 2, 96, 96), 24, 24)
    p.setBrush(Qt.white)
    p.translate(0, 2)
    for path in spark_paths(100):
        p.drawPath(path)
    p.end()
    buf = QBuffer()
    buf.open(QIODevice.WriteOnly)
    assert im.save(buf, 'PNG')
    return bytes(buf.data())

if __name__ == '__main__':
    icons = [(size, render(size)) for size in (16, 24, 32, 48, 64, 128, 256)]
    head = struct.pack('<HHH', 0, 1, len(icons))
    data = b''
    for size, pic in icons:
        head += struct.pack('<BBBBHHII', size % 256, size % 256, 0, 0, 1, 32, len(pic), 6 + 16*len(icons) + len(data))
        data += pic
    Path('app/icon.ico').write_bytes(head + data)
