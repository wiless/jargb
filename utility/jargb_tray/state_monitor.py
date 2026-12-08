"""KDE desktop state monitoring via QtDBus (ScreenSaver, MPRIS2) and Linux DRM sysfs."""

from __future__ import annotations

from pathlib import Path
from typing import Any, Optional

from PySide6.QtCore import SLOT, QObject, QTimer, Signal, Slot
from PySide6.QtDBus import QDBus, QDBusConnection, QDBusMessage

from .settings import DesktopState


def detect_display_off(drm_root: Path = Path("/sys/class/drm")) -> bool:
    """
    Return True when at least one connected display exists and all connected
    displays are powered off (DPMS != On or disabled) according to Linux DRM sysfs.
    """
    if not drm_root.is_dir():
        return False

    connected = 0
    any_on = False
    for connector in sorted(drm_root.glob("card*-*")):
        if "writeback" in connector.name.lower():
            continue
        status_file = connector / "status"
        if not status_file.is_file():
            continue
        try:
            status = status_file.read_text(encoding="utf-8", errors="ignore").strip().lower()
        except OSError:
            continue
        if status != "connected":
            continue

        connected += 1
        dpms_val = ""
        enabled_val = ""
        dpms_file = connector / "dpms"
        enabled_file = connector / "enabled"
        if dpms_file.is_file():
            try:
                dpms_val = dpms_file.read_text(encoding="utf-8", errors="ignore").strip().lower()
            except OSError:
                dpms_val = ""
        if enabled_file.is_file():
            try:
                enabled_val = enabled_file.read_text(encoding="utf-8", errors="ignore").strip().lower()
            except OSError:
                enabled_val = ""

        dpms_on = (dpms_val == "on") if dpms_val else True
        conn_enabled = (enabled_val != "disabled") if enabled_val else True
        if dpms_on and conn_enabled:
            any_on = True

    return connected > 0 and not any_on


def _unwrap_dbus_value(value: Any) -> Any:
    """Unwrap a PySide6 QDBusVariant if needed."""
    if hasattr(value, "variant") and callable(value.variant):
        return value.variant()
    return value


class DesktopStateMonitor(QObject):
    """
    Monitors KDE desktop states via D-Bus and Linux DRM sysfs:
      - Screen locked / unlocked: `org.freedesktop.ScreenSaver` (`ActiveChanged` / `GetActive`)
      - Music playing: MPRIS2 `org.mpris.MediaPlayer2.*` (`PlaybackStatus == "Playing"`)
      - Monitor display OFF: `/sys/class/drm/card*-*/{status,dpms,enabled}`
    """

    state_changed = Signal(object)

    def __init__(
        self,
        parent: Optional[QObject] = None,
        *,
        drm_root: Path = Path("/sys/class/drm"),
        poll_interval_ms: int = 2000,
        enable_dbus: bool = True,
    ):
        super().__init__(parent)
        self.drm_root = drm_root
        self.poll_interval_ms = poll_interval_ms
        self._enable_dbus = enable_dbus
        self._dbus_subscribed_lock = False
        self._state = DesktopState()

        self._poll_timer = QTimer(self)
        self._poll_timer.setInterval(poll_interval_ms)
        self._poll_timer.timeout.connect(self.poll_state)

        if self._enable_dbus:
            self._connect_dbus_signals()

    @property
    def state(self) -> DesktopState:
        return DesktopState(
            locked=self._state.locked,
            display_off=self._state.display_off,
            music_playing=self._state.music_playing,
        )

    def start(self) -> DesktopState:
        """Read initial state and start periodic DRM/MPRIS monitoring."""
        self.refresh_all(emit_signal=False)
        self._poll_timer.start()
        return self.state

    def stop(self) -> None:
        self._poll_timer.stop()

    def _connect_dbus_signals(self) -> None:
        bus = QDBusConnection.sessionBus()
        if not bus.isConnected():
            return

        # KDE ScreenLocker / freedesktop ScreenSaver lock & unlock signal
        self._dbus_subscribed_lock = bus.connect(
            "org.freedesktop.ScreenSaver",
            "/ScreenSaver",
            "org.freedesktop.ScreenSaver",
            "ActiveChanged",
            self,
            SLOT("_on_screensaver_active_changed(bool)"),
        )

        # MPRIS2 playback status change signal across all media players
        bus.connect(
            "",
            "/org/mpris/MediaPlayer2",
            "org.freedesktop.DBus.Properties",
            "PropertiesChanged",
            self,
            SLOT("_on_mpris_properties_changed(QDBusMessage)"),
        )

        # Detect MPRIS2 players starting or exiting
        bus.connect(
            "org.freedesktop.DBus",
            "/org/freedesktop/DBus",
            "org.freedesktop.DBus",
            "NameOwnerChanged",
            self,
            SLOT("_on_dbus_name_owner_changed(QDBusMessage)"),
        )

    def query_locked(self) -> Optional[bool]:
        """Query current screen lock status from org.freedesktop.ScreenSaver."""
        if not self._enable_dbus:
            return None
        bus = QDBusConnection.sessionBus()
        if not bus.isConnected():
            return None
        msg = QDBusMessage.createMethodCall(
            "org.freedesktop.ScreenSaver",
            "/ScreenSaver",
            "org.freedesktop.ScreenSaver",
            "GetActive",
        )
        reply = bus.call(msg, QDBus.CallMode.Block, 500)
        if reply.type() == QDBusMessage.MessageType.ReplyMessage and reply.arguments():
            return bool(_unwrap_dbus_value(reply.arguments()[0]))
        return None

    def query_music_playing(self) -> Optional[bool]:
        """Return True if any active MPRIS2 player reports PlaybackStatus == 'Playing'."""
        if not self._enable_dbus:
            return None
        bus = QDBusConnection.sessionBus()
        if not bus.isConnected():
            return None

        list_msg = QDBusMessage.createMethodCall(
            "org.freedesktop.DBus",
            "/org/freedesktop/DBus",
            "org.freedesktop.DBus",
            "ListNames",
        )
        reply = bus.call(list_msg, QDBus.CallMode.Block, 500)
        if reply.type() != QDBusMessage.MessageType.ReplyMessage or not reply.arguments():
            return None

        names = _unwrap_dbus_value(reply.arguments()[0])
        if not isinstance(names, (list, tuple)):
            return False

        for service in names:
            if not isinstance(service, str) or not service.startswith("org.mpris.MediaPlayer2."):
                continue
            prop_msg = QDBusMessage.createMethodCall(
                service,
                "/org/mpris/MediaPlayer2",
                "org.freedesktop.DBus.Properties",
                "Get",
            )
            prop_msg.setArguments(["org.mpris.MediaPlayer2.Player", "PlaybackStatus"])
            prop_reply = bus.call(prop_msg, QDBus.CallMode.Block, 400)
            if (
                prop_reply.type() == QDBusMessage.MessageType.ReplyMessage
                and prop_reply.arguments()
            ):
                status = str(_unwrap_dbus_value(prop_reply.arguments()[0])).strip().lower()
                if status == "playing":
                    return True
        return False

    def set_state(
        self,
        *,
        locked: Optional[bool] = None,
        display_off: Optional[bool] = None,
        music_playing: Optional[bool] = None,
        emit_signal: bool = True,
    ) -> bool:
        """Update tracked state fields; emits `state_changed` if anything changed."""
        new_state = DesktopState(
            locked=self._state.locked if locked is None else bool(locked),
            display_off=self._state.display_off if display_off is None else bool(display_off),
            music_playing=(
                self._state.music_playing if music_playing is None else bool(music_playing)
            ),
        )
        if new_state == self._state:
            return False
        self._state = new_state
        if emit_signal:
            self.state_changed.emit(self.state)
        return True

    def refresh_all(self, *, emit_signal: bool = True) -> DesktopState:
        """Poll lock, display DPMS, and MPRIS2 playback status."""
        locked = self.query_locked()
        display_off = detect_display_off(self.drm_root)
        music_playing = self.query_music_playing()
        self.set_state(
            locked=locked,
            display_off=display_off,
            music_playing=music_playing,
            emit_signal=emit_signal,
        )
        return self.state

    @Slot()
    def poll_state(self) -> None:
        """Periodic check for DRM DPMS off and MPRIS2 fallback."""
        display_off = detect_display_off(self.drm_root)
        music_playing = self.query_music_playing()
        locked = None if self._dbus_subscribed_lock else self.query_locked()
        self.set_state(
            locked=locked,
            display_off=display_off,
            music_playing=music_playing,
            emit_signal=True,
        )

    @Slot(bool)
    def _on_screensaver_active_changed(self, active: bool) -> None:
        self.set_state(locked=bool(active), emit_signal=True)

    @Slot(QDBusMessage)
    def _on_mpris_properties_changed(self, message: QDBusMessage) -> None:
        args = message.arguments()
        if args and str(_unwrap_dbus_value(args[0])) != "org.mpris.MediaPlayer2.Player":
            return
        if len(args) >= 2:
            changed = _unwrap_dbus_value(args[1])
            if isinstance(changed, dict) and "PlaybackStatus" not in changed:
                return
        music_playing = self.query_music_playing()
        if music_playing is not None:
            self.set_state(music_playing=music_playing, emit_signal=True)

    @Slot(QDBusMessage)
    def _on_dbus_name_owner_changed(self, message: QDBusMessage) -> None:
        args = message.arguments()
        if not args:
            return
        service = str(_unwrap_dbus_value(args[0]))
        if service.startswith("org.mpris.MediaPlayer2."):
            music_playing = self.query_music_playing()
            if music_playing is not None:
                self.set_state(music_playing=music_playing, emit_signal=True)
