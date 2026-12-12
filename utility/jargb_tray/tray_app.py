"""KDE System Tray controller, context menu, automation wiring, and CLI entrypoint."""

from __future__ import annotations

import argparse
import signal
import sys
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

from PySide6.QtCore import QObject, QTimer, Signal, Slot
from PySide6.QtGui import QAction
from PySide6.QtWidgets import QApplication, QMenu, QSystemTrayIcon

from .cli_runner import (
    BUNDLED_PRESET_DIR,
    MODES,
    RAINBOW_DEFAULT_MODES,
    CommandResult,
    build_apply_args,
    build_profile_args,
    build_save_profile_args,
    get_config_dir,
    list_profiles,
    run_jargb_command,
)
from .control_panel import ControlPanelWindow
from .icon import create_tray_icon
from .mqtt_manager import MqttBridgeManager, MqttConfig, load_mqtt_config, save_mqtt_config
from .settings import (
    STATE_ACTION_OFF,
    DesktopState,
    TraySettings,
    load_tray_settings,
    load_zone_aliases,
    resolve_state_action,
    save_tray_settings,
    save_zone_aliases,
    validate_zone_alias,
)
from .state_monitor import DesktopStateMonitor


class SystemTrayApp(QObject):
    """KDE System Tray Application wrapper for the jargb CLI."""

    action_triggered = Signal(str, dict)

    def __init__(
        self,
        parent: Optional[QObject] = None,
        *,
        binary_path: Optional[str] = None,
        config_dir: Optional[Path] = None,
        bundled_preset_dir: Optional[Path] = BUNDLED_PRESET_DIR,
        dry_run: bool = False,
        command_timeout: float = 5.0,
        enable_monitor: bool = True,
        drm_root: Path = Path("/sys/class/drm"),
    ):
        super().__init__(parent)
        self.explicit_binary = binary_path
        self._custom_config_dir = config_dir is not None
        self.config_dir = config_dir if config_dir is not None else get_config_dir()
        self.bundled_preset_dir = bundled_preset_dir
        self.dry_run = dry_run
        self.command_timeout = command_timeout
        self.last_apply_args: Optional[List[str]] = None
        self._lights_off = False
        self._control_window: Optional[ControlPanelWindow] = None
        self._last_applied_rule: Optional[Tuple[str, str]] = None

        self.settings = load_tray_settings(self.config_dir)
        self.mqtt_config = load_mqtt_config(self.config_dir)
        self.zone_aliases: Dict[str, str] = load_zone_aliases(self.config_dir)

        self.icon = create_tray_icon()
        self.tray_icon: Optional[QSystemTrayIcon] = None
        self.tray_menu: Optional[QMenu] = None
        self.profiles_menu: Optional[QMenu] = None
        self.auto_state_action: Optional[QAction] = None
        self.mqtt_bridge_action: Optional[QAction] = None

        self.mqtt_manager = MqttBridgeManager(
            self,
            config_dir=self.config_dir,
            explicit_jargb_binary=self.explicit_binary,
        )
        self.mqtt_manager.status_changed.connect(self._on_mqtt_status_changed)
        self.mqtt_manager.log_received.connect(self._on_mqtt_log_received)

        self.state_monitor = DesktopStateMonitor(
            self,
            drm_root=drm_root,
            poll_interval_ms=self.settings.poll_interval_ms,
            enable_dbus=enable_monitor,
        )
        self.state_monitor.state_changed.connect(self.on_desktop_state_changed)

        self.init_system_tray()

        if enable_monitor:
            initial_state = self.state_monitor.start()
            if self.settings.automation_enabled and self.settings.has_any_rule():
                self._apply_state_automation(initial_state, force=False)
            if self.mqtt_config.autostart:
                self.start_mqtt_bridge()

    def init_system_tray(self) -> None:
        """Initialize the system tray icon, context menu, and show it."""
        app = QApplication.instance()
        self.tray_icon = QSystemTrayIcon(self.icon, app)
        self.tray_icon.setToolTip("jargb Lighting Controller")
        self.tray_icon.activated.connect(self.on_tray_activated)

        self.tray_menu = QMenu()

        open_action = QAction("Open Control Panel", self.tray_menu)
        open_font = open_action.font()
        open_font.setBold(True)
        open_action.setFont(open_font)
        open_action.triggered.connect(self.open_config_window)
        self.tray_menu.addAction(open_action)

        state_rules_action = QAction("Configure State Profiles...", self.tray_menu)
        state_rules_action.triggered.connect(self.open_automation_tab)
        self.tray_menu.addAction(state_rules_action)

        mqtt_config_action = QAction("Home Assistant MQTT...", self.tray_menu)
        mqtt_config_action.triggered.connect(self.open_mqtt_tab)
        self.tray_menu.addAction(mqtt_config_action)

        self.tray_menu.addSeparator()

        self.auto_state_action = QAction("Auto State Profiles", self.tray_menu)
        self.auto_state_action.setCheckable(True)
        self.auto_state_action.setChecked(self.settings.automation_enabled)
        self.auto_state_action.toggled.connect(self._on_tray_auto_toggled)
        self.tray_menu.addAction(self.auto_state_action)

        self.mqtt_bridge_action = QAction("MQTT Bridge Running", self.tray_menu)
        self.mqtt_bridge_action.setCheckable(True)
        self.mqtt_bridge_action.setChecked(self.mqtt_manager.is_running())
        self.mqtt_bridge_action.triggered.connect(self._on_tray_mqtt_toggled)
        self.tray_menu.addAction(self.mqtt_bridge_action)

        self.tray_menu.addSeparator()

        modes_menu = QMenu("Quick Modes", self.tray_menu)
        for mode_key, mode_label in MODES:
            act = QAction(mode_label, modes_menu)
            act.triggered.connect(
                lambda _checked=False, m=mode_key: self.apply_quick_mode(m)
            )
            modes_menu.addAction(act)
        self.tray_menu.addMenu(modes_menu)

        self.profiles_menu = QMenu("Profiles", self.tray_menu)
        self.profiles_menu.aboutToShow.connect(self.rebuild_profiles_menu)
        self.rebuild_profiles_menu()
        self.tray_menu.addMenu(self.profiles_menu)

        off_action = QAction("Turn Lights Off", self.tray_menu)
        off_action.triggered.connect(lambda _checked=False: self.apply_quick_mode("off"))
        self.tray_menu.addAction(off_action)

        self.tray_menu.addSeparator()

        refresh_action = QAction("Read Hardware State", self.tray_menu)
        refresh_action.triggered.connect(self._on_menu_read_state)
        self.tray_menu.addAction(refresh_action)

        quit_action = QAction("Quit", self.tray_menu)
        quit_action.triggered.connect(self.quit_app)
        self.tray_menu.addAction(quit_action)

        self.tray_icon.setContextMenu(self.tray_menu)
        self.tray_icon.show()

    def rebuild_profiles_menu(self) -> None:
        """Populate the tray Profiles submenu from user and bundled presets."""
        if self.profiles_menu is None:
            return
        self.profiles_menu.clear()
        user_profiles, bundled_profiles = list_profiles(
            self.config_dir, self.bundled_preset_dir
        )

        if not user_profiles and not bundled_profiles:
            empty_act = QAction("(no profiles found)", self.profiles_menu)
            empty_act.setEnabled(False)
            self.profiles_menu.addAction(empty_act)
            return

        for name in user_profiles:
            act = QAction(name, self.profiles_menu)
            act.triggered.connect(lambda _checked=False, n=name: self.load_profile(n))
            self.profiles_menu.addAction(act)

        if user_profiles and bundled_profiles:
            self.profiles_menu.addSeparator()

        for name in bundled_profiles:
            act = QAction(f"{name} (bundled)", self.profiles_menu)
            act.triggered.connect(lambda _checked=False, n=name: self.load_profile(n))
            self.profiles_menu.addAction(act)

    def _on_tray_auto_toggled(self, enabled: bool) -> None:
        self.settings.automation_enabled = bool(enabled)
        save_tray_settings(self.settings, self.config_dir)
        if not enabled:
            self._last_applied_rule = None
        if self._control_window is not None:
            self._control_window.sync_automation_from_settings()
            self._control_window.update_live_state_display(self.state_monitor.state)
        if enabled:
            self._apply_state_automation(self.state_monitor.state, force=True)

    def update_automation_settings(
        self,
        settings: TraySettings,
        *,
        apply_now: bool = False,
    ) -> Optional[CommandResult]:
        """Save updated automation rules and optionally apply immediately."""
        self.settings = settings
        save_tray_settings(self.settings, self.config_dir)
        if self.auto_state_action is not None:
            self.auto_state_action.blockSignals(True)
            self.auto_state_action.setChecked(self.settings.automation_enabled)
            self.auto_state_action.blockSignals(False)
        self._last_applied_rule = None
        if apply_now:
            return self._apply_state_automation(self.state_monitor.state, force=True)
        return None

    @Slot(object)
    def on_desktop_state_changed(self, state: DesktopState) -> None:
        """Respond to lock/unlock, display off/on, or music playback state transitions."""
        if self._control_window is not None:
            self._control_window.update_live_state_display(state)
        self._apply_state_automation(state, force=False)

    def apply_state_target(self, state_key: str, target: str) -> CommandResult:
        """Apply a configured state action (`__off__` or profile name)."""
        if target == STATE_ACTION_OFF:
            result = self.apply_quick_mode("off")
        else:
            result = self.load_profile(target, persist=False)
        if result.ok:
            self.action_triggered.emit(
                "state_profile_applied",
                {"state": state_key, "target": target},
            )
        return result

    def _apply_state_automation(
        self,
        state: DesktopState,
        *,
        force: bool = False,
    ) -> Optional[CommandResult]:
        resolved = resolve_state_action(state, self.settings)
        if resolved is None:
            return None
        if not force and resolved == self._last_applied_rule:
            return None
        state_key, target = resolved
        result = self.apply_state_target(state_key, target)
        if result.ok:
            self._last_applied_rule = resolved
        return result

    @Slot(QSystemTrayIcon.ActivationReason)
    def on_tray_activated(self, reason: QSystemTrayIcon.ActivationReason) -> None:
        """Handle clicks on the KDE system tray icon."""
        if reason in (
            QSystemTrayIcon.ActivationReason.Trigger,
            QSystemTrayIcon.ActivationReason.DoubleClick,
        ):
            self.toggle_config_window()
        elif reason == QSystemTrayIcon.ActivationReason.MiddleClick:
            self.toggle_lights_power()

    def get_control_window(self) -> ControlPanelWindow:
        if self._control_window is None:
            self._control_window = ControlPanelWindow(self)
        return self._control_window

    @Slot()
    def open_config_window(self) -> None:
        """Show and focus the control panel window."""
        self.zone_aliases = load_zone_aliases(self.config_dir)
        window = self.get_control_window()
        window.refresh_zone_labels()
        window.refresh_profiles()
        window.sync_automation_from_settings()
        window.update_live_state_display(self.state_monitor.state)
        window.show()
        window.raise_()
        window.activateWindow()

    def set_zone_alias(self, zone_key: str, alias: str) -> Path:
        """Validate and persist a friendly alias for a physical header zone."""
        clean = validate_zone_alias(self.zone_aliases, zone_key, alias)
        if clean:
            self.zone_aliases[zone_key] = clean
        else:
            self.zone_aliases.pop(zone_key, None)
        path = save_zone_aliases(self.zone_aliases, self.config_dir)
        if self._control_window is not None:
            self._control_window.refresh_zone_labels()
        return path

    @Slot()
    def open_automation_tab(self) -> None:
        """Open the control panel directly on the State Automation tab."""
        self.open_config_window()
        self.get_control_window().tabs.setCurrentIndex(1)

    @Slot()
    def open_mqtt_tab(self) -> None:
        """Open the control panel directly on the Home Assistant MQTT tab."""
        self.open_config_window()
        self.get_control_window().tabs.setCurrentIndex(2)

    def update_mqtt_config(self, cfg: MqttConfig) -> Path:
        """Persist MQTT configuration to `<config_dir>/mqtt.env`."""
        self.mqtt_config = cfg
        return save_mqtt_config(cfg, self.config_dir)

    def start_mqtt_bridge(self, cfg: Optional[MqttConfig] = None) -> bool:
        """Save (if provided) and launch the `mqtt-jargb` bridge process."""
        if cfg is not None:
            self.mqtt_config = cfg
        ok = self.mqtt_manager.start(self.mqtt_config)
        if not ok:
            self.notify_error("jargb MQTT Bridge", self.mqtt_manager.status_text)
        return ok

    def stop_mqtt_bridge(self) -> None:
        """Stop the running `mqtt-jargb` bridge process."""
        self.mqtt_manager.stop()

    def _on_tray_mqtt_toggled(self, checked: bool) -> None:
        if checked:
            self.start_mqtt_bridge()
        else:
            self.stop_mqtt_bridge()

    @Slot(str, bool)
    def _on_mqtt_status_changed(self, status_text: str, is_running: bool) -> None:
        if self.mqtt_bridge_action is not None:
            self.mqtt_bridge_action.blockSignals(True)
            self.mqtt_bridge_action.setChecked(is_running)
            self.mqtt_bridge_action.blockSignals(False)
        if self._control_window is not None:
            self._control_window.update_mqtt_status(status_text, is_running)
        self.action_triggered.emit(
            "mqtt_status", {"status": status_text, "running": is_running}
        )

    @Slot(str)
    def _on_mqtt_log_received(self, line: str) -> None:
        if self._control_window is not None:
            self._control_window.append_mqtt_log(line)

    @Slot()
    def toggle_config_window(self) -> None:
        """Toggle visibility of the control panel window (standard KDE left-click)."""
        if self._control_window is not None and self._control_window.isVisible():
            self._control_window.hide()
        else:
            self.open_config_window()

    def toggle_lights_power(self) -> CommandResult:
        """Middle-click convenience: turn lights off or restore last applied state."""
        if not self._lights_off:
            return self.apply_quick_mode("off")
        if self.last_apply_args:
            result = self.execute_command(self.last_apply_args, "Restore lighting")
            if result.ok:
                self._lights_off = False
            return result
        return self.apply_quick_mode("wave")

    def apply_quick_mode(self, mode: str) -> CommandResult:
        """Apply a quick mode across all zones from the tray menu."""
        use_rainbow = mode in RAINBOW_DEFAULT_MODES
        colors = None if (use_rainbow or mode == "off") else "00aaff"
        args = build_apply_args(
            zone="all",
            mode=mode,
            colors=colors,
            use_rainbow=use_rainbow,
            brightness=100,
            speed="medium",
            direction="right",
            persist=False,
            dry_run=self.dry_run,
        )
        result = self.execute_command(args, f"Quick mode: {mode}")
        if result.ok:
            self._lights_off = mode == "off"
            if mode != "off":
                self.last_apply_args = list(args)
            self.update_status(f"Mode set to {mode}", {"mode": mode})
        else:
            self.notify_error("jargb Mode Failed", result.summary)
        if self._control_window is not None:
            self._control_window.show_command_result(result, f"Mode set to {mode}")
        return result

    def load_profile(self, profile_name: str, *, persist: bool = False) -> CommandResult:
        """Load a saved or bundled JSON profile."""
        args = build_profile_args(profile_name, persist=persist, dry_run=self.dry_run)
        if self._custom_config_dir:
            args = ["--config", str(self.config_dir)] + args
        result = self.execute_command(args, f"Load profile: {profile_name}")
        if result.ok:
            self._lights_off = False
            self.last_apply_args = list(args)
            self.update_status(f"Loaded profile '{profile_name}'", {"profile": profile_name})
        else:
            self.notify_error("jargb Profile Failed", result.summary)
        if self._control_window is not None:
            self._control_window.show_command_result(result, f"Loaded profile '{profile_name}'")
        return result

    def save_profile(self, profile_name: str) -> CommandResult:
        """Save current hardware lighting state to ~/.config/jargb/<name>.json."""
        args = build_save_profile_args(profile_name)
        if self._custom_config_dir:
            args = ["--config", str(self.config_dir)] + args
        result = self.execute_command(args, f"Save profile: {profile_name}")
        if result.ok:
            self.rebuild_profiles_menu()
            self.update_status(f"Saved profile '{profile_name}'", {"profile": profile_name})
        else:
            self.notify_error("jargb Save Profile Failed", result.summary)
        return result

    def read_device_state(self) -> CommandResult:
        """Query detected devices and current hardware state (read-only)."""
        result = self.execute_command(["-ld"], "Read device state")
        if result.ok:
            self.update_status("Hardware state refreshed")
        else:
            self.notify_error("jargb Read Failed", result.summary)
        return result

    def _on_menu_read_state(self) -> None:
        self.open_config_window()
        self.get_control_window().refresh_hardware_state()

    def update_status(self, message: str, action_data: Optional[Dict[str, Any]] = None) -> None:
        """Update tray tooltip and emit action_triggered signal."""
        if self.tray_icon is not None:
            self.tray_icon.setToolTip(f"jargb Lighting Controller — {message}")
        self.action_triggered.emit("status_update", {"message": message, "data": action_data})

    def notify_error(self, title: str, message: str) -> None:
        """Show a non-blocking system tray notification on errors."""
        if self.tray_icon is not None and self.tray_icon.supportsMessages():
            self.tray_icon.showMessage(title, message, QSystemTrayIcon.MessageIcon.Warning, 5000)
        self.action_triggered.emit("error", {"title": title, "message": message})

    def execute_command(self, args: Sequence[str], description: str = "") -> CommandResult:
        """Execute jargb CLI with the given arguments and update tracked power/apply state."""
        result = run_jargb_command(
            args,
            explicit_binary=self.explicit_binary,
            timeout=self.command_timeout,
            description=description,
        )
        if result.ok and any(
            flag in args for flag in ("-m", "-c", "-p", "--mode", "--color", "--profile")
        ):
            if "-m" in args:
                m_idx = list(args).index("-m")
                is_off = m_idx + 1 < len(args) and args[m_idx + 1] == "off"
            else:
                is_off = False
            self._lights_off = is_off
            if not is_off:
                self.last_apply_args = list(args)
        return result

    @Slot()
    def quit_app(self) -> None:
        self.state_monitor.stop()
        self.mqtt_manager.stop()
        if self._control_window is not None:
            self._control_window.hide()
        if self.tray_icon is not None:
            self.tray_icon.hide()
        app = QApplication.instance()
        if app is not None:
            app.quit()


def parse_args(argv: Optional[Sequence[str]] = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="KDE System Tray application for jargb (MSI Mystic Light 0db0:0076)."
    )
    parser.add_argument(
        "--binary",
        help="Path to the jargb CLI executable (auto-detected by default).",
    )
    parser.add_argument(
        "--show",
        action="store_true",
        help="Open the control panel window immediately on startup.",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Pass --dry-run to jargb commands without writing to hardware.",
    )
    return parser.parse_args(argv)


def main(argv: Optional[Sequence[str]] = None) -> int:
    cli_args = parse_args(argv)

    app = QApplication(sys.argv)
    app.setApplicationName("jargb")
    app.setApplicationDisplayName("jargb Lighting Controller")
    app.setDesktopFileName("jargb")
    app.setQuitOnLastWindowClosed(False)

    if not QSystemTrayIcon.isSystemTrayAvailable():
        print(
            "Warning: System tray is not currently available; opening control panel window.",
            file=sys.stderr,
        )

    tray_app = SystemTrayApp(
        binary_path=cli_args.binary,
        dry_run=cli_args.dry_run,
    )

    if cli_args.show or not QSystemTrayIcon.isSystemTrayAvailable():
        tray_app.open_config_window()

    signal.signal(signal.SIGINT, lambda *_args: tray_app.quit_app())
    sig_timer = QTimer()
    sig_timer.start(250)
    sig_timer.timeout.connect(lambda: None)

    return app.exec()
