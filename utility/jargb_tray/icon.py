"""System tray icon loader with programmatic RGB ring fallback."""

from __future__ import annotations

from pathlib import Path
from typing import Optional

from PySide6.QtCore import QPointF, Qt
from PySide6.QtGui import QBrush, QColor, QConicalGradient, QIcon, QPainter, QPen, QPixmap

from .cli_runner import REPO_ROOT

DEFAULT_ICON_PATH = REPO_ROOT / "icon.png"


def create_tray_icon(icon_path: Optional[Path] = None) -> QIcon:
    """
    Create a visible system tray icon.

    Uses `icon_path` if it exists; otherwise draws a crisp 64x64 RGB ring icon
    so the tray entry is always clearly visible on KDE Plasma panels.
    """
    candidate = icon_path if icon_path is not None else DEFAULT_ICON_PATH
    if candidate and candidate.is_file():
        loaded = QIcon(str(candidate))
        if not loaded.isNull():
            return loaded

    size = 64
    pixmap = QPixmap(size, size)
    pixmap.fill(Qt.GlobalColor.transparent)

    painter = QPainter(pixmap)
    painter.setRenderHint(QPainter.RenderHint.Antialiasing, True)

    center = QPointF(size / 2.0, size / 2.0)

    # Dark subtle backing circle for contrast on light and dark panels
    painter.setPen(Qt.PenStyle.NoPen)
    painter.setBrush(QBrush(QColor("#1e2028")))
    painter.drawEllipse(center, 29.0, 29.0)

    # Conical RGB gradient ring
    gradient = QConicalGradient(center, 90.0)
    gradient.setColorAt(0.00, QColor("#ff2a2a"))
    gradient.setColorAt(0.17, QColor("#ffaa00"))
    gradient.setColorAt(0.33, QColor("#00e676"))
    gradient.setColorAt(0.50, QColor("#00d8ff"))
    gradient.setColorAt(0.67, QColor("#2962ff"))
    gradient.setColorAt(0.83, QColor("#d500f9"))
    gradient.setColorAt(1.00, QColor("#ff2a2a"))

    ring_pen = QPen(QBrush(gradient), 10.0)
    ring_pen.setCapStyle(Qt.PenCapStyle.RoundCap)
    painter.setPen(ring_pen)
    painter.setBrush(Qt.BrushStyle.NoBrush)
    painter.drawEllipse(center, 21.0, 21.0)

    # Bright center LED dot
    painter.setPen(Qt.PenStyle.NoPen)
    painter.setBrush(QBrush(QColor("#ffffff")))
    painter.drawEllipse(center, 6.0, 6.0)

    painter.end()
    return QIcon(pixmap)
