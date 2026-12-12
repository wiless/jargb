"""Native Qt6 control panel window with Lighting & State Automation tabs."""

from __future__ import annotations

from typing import TYPE_CHECKING, Dict, List, Optional

from PySide6.QtCore import Qt, QTimer
from PySide6.QtGui import QCloseEvent, QColor
from PySide6.QtWidgets import (
    QCheckBox,
    QColorDialog,
    QComboBox,
    QFormLayout,
    QGroupBox,
    QHBoxLayout,
    QInputDialog,
    QLabel,
    QLineEdit,
    QMainWindow,
    QPlainTextEdit,
    QPushButton,
    QSlider,
    QSystemTrayIcon,
    QTabWidget,
    QVBoxLayout,
    QWidget,
)

from .cli_runner import (
    DIRECTIONS,
    MODES,
    QUICK_COLORS,
    RAINBOW_DEFAULT_MODES,
    SPEEDS,
    ZONES,
    CommandResult,
    build_apply_args,
    build_live_adjust_args,
    list_profiles,
)
from .mqtt_manager import MqttConfig
from .settings import (
    AUTOMATION_STATES,
    STATE_ACTION_NONE,
    STATE_ACTION_OFF,
    STATE_LABELS,
    DesktopState,
    TraySettings,
    format_zone_display,
    resolve_state_action,
)

if TYPE_CHECKING:
    from .tray_app import SystemTrayApp


class ControlPanelWindow(QMainWindow):
    """Native Qt6 control panel window for configuring jargb lighting & state automation."""

    def __init__(self, controller: "SystemTrayApp", parent: Optional[QWidget] = None):
        super().__init__(parent)
        self.controller = controller
        self._current_color = QColor("#00aaff")
        self.state_combos: Dict[str, QComboBox] = {}
        self._brightness_debounce = QTimer(self)
        self._brightness_debounce.setSingleShot(True)
        self._brightness_debounce.setInterval(120)
        self._brightness_debounce.timeout.connect(self.apply_live_brightness)
        self.setWindowTitle("jargb Lighting Controller")
        self.setWindowIcon(controller.icon)
        self.setMinimumWidth(480)

        self._build_ui()
        self.refresh_profiles()
        self.sync_automation_from_settings()
        self.sync_mqtt_from_config()
        self.update_live_state_display(controller.state_monitor.state)
        self.update_mqtt_status(
            controller.mqtt_manager.status_text,
            controller.mqtt_manager.is_running(),
        )
        self._on_mode_changed()

    def _build_ui(self) -> None:
        central = QWidget(self)
        self.setCentralWidget(central)
        outer = QVBoxLayout(central)
        outer.setSpacing(8)

        self.tabs = QTabWidget(central)
        outer.addWidget(self.tabs, 1)

        self.tabs.addTab(self._build_lighting_tab(), "Lighting & Profiles")
        self.tabs.addTab(self._build_automation_tab(), "State Automation")
        self.tabs.addTab(self._build_mqtt_tab(), "Home Assistant MQTT")

        # --- Shared Status & Hardware Output ---
        status_group = QGroupBox("Device State & Output")
        status_layout = QVBoxLayout(status_group)

        status_header = QHBoxLayout()
        self.status_label = QLabel("Ready")
        self.status_label.setWordWrap(True)
        self.refresh_state_btn = QPushButton("Read Hardware")
        self.refresh_state_btn.clicked.connect(self.refresh_hardware_state)
        status_header.addWidget(self.status_label, 1)
        status_header.addWidget(self.refresh_state_btn)
        status_layout.addLayout(status_header)

        self.output_view = QPlainTextEdit()
        self.output_view.setReadOnly(True)
        self.output_view.setMaximumHeight(120)
        self.output_view.setPlaceholderText("Command output and hardware state will appear here.")
        status_layout.addWidget(self.output_view)

        outer.addWidget(status_group)
        self._sync_swatch_from_text(self.color_input.text())

    def _build_lighting_tab(self) -> QWidget:
        tab = QWidget()
        root = QVBoxLayout(tab)
        root.setSpacing(10)

        controls_group = QGroupBox("Lighting Control")
        form = QFormLayout(controls_group)

        zone_row = QHBoxLayout()
        self.zone_combo = QComboBox()
        for key, label in ZONES:
            self.zone_combo.addItem(
                format_zone_display(key, label, self.controller.zone_aliases),
                key,
            )
        self.zone_combo.currentIndexChanged.connect(self._update_zone_alias_button)
        self.zone_alias_btn = QPushButton("Alias...")
        self.zone_alias_btn.setToolTip(
            "Set or clear a friendly alias for the selected header (saved to zones.conf)"
        )
        self.zone_alias_btn.clicked.connect(self._on_edit_zone_alias)
        zone_row.addWidget(self.zone_combo, 1)
        zone_row.addWidget(self.zone_alias_btn)
        form.addRow("Zone:", zone_row)
        self._update_zone_alias_button()

        self.mode_combo = QComboBox()
        for key, label in MODES:
            self.mode_combo.addItem(label, key)
        self.mode_combo.setCurrentIndex(1)  # wave
        self.mode_combo.currentIndexChanged.connect(self._on_mode_changed)
        form.addRow("Mode:", self.mode_combo)

        self.rainbow_checkbox = QCheckBox("Use hardware rainbow gradient (--rainbow)")
        self.rainbow_checkbox.toggled.connect(self._update_color_controls_enabled)
        form.addRow("Palette:", self.rainbow_checkbox)

        color_row = QHBoxLayout()
        self.color_input = QLineEdit("00aaff")
        self.color_input.setPlaceholderText("RRGGBB or up to 4 comma-separated colors")
        self.color_input.textChanged.connect(self._sync_swatch_from_text)
        self.color_pick_btn = QPushButton("Pick...")
        self.color_pick_btn.clicked.connect(self._open_color_dialog)
        color_row.addWidget(self.color_input, 1)
        color_row.addWidget(self.color_pick_btn)
        form.addRow("Color(s):", color_row)

        swatch_row = QHBoxLayout()
        swatch_row.setSpacing(4)
        self._swatch_buttons: List[QPushButton] = []
        for name, hex_code in QUICK_COLORS:
            btn = QPushButton()
            btn.setToolTip(f"{name} ({hex_code})")
            btn.setFixedSize(24, 24)
            btn.setStyleSheet(
                f"background-color: {hex_code}; border: 1px solid #666; border-radius: 4px;"
            )
            btn.clicked.connect(lambda _checked=False, c=hex_code: self._set_color(c))
            swatch_row.addWidget(btn)
            self._swatch_buttons.append(btn)
        swatch_row.addStretch(1)
        form.addRow("Quick Colors:", swatch_row)

        brightness_row = QHBoxLayout()
        self.brightness_slider = QSlider(Qt.Orientation.Horizontal)
        self.brightness_slider.setRange(0, 100)
        self.brightness_slider.setSingleStep(20)
        self.brightness_slider.setPageStep(20)
        self.brightness_slider.setTickInterval(20)
        self.brightness_slider.setTickPosition(QSlider.TickPosition.TicksBelow)
        self.brightness_slider.setValue(100)
        self.brightness_slider.setToolTip("Adjusts brightness live in the current mode")
        self.brightness_label = QLabel("100%")
        self.brightness_label.setMinimumWidth(42)
        self.brightness_slider.valueChanged.connect(self._on_brightness_value_changed)
        self.brightness_slider.sliderReleased.connect(self._on_brightness_slider_released)
        brightness_row.addWidget(self.brightness_slider, 1)
        brightness_row.addWidget(self.brightness_label)
        form.addRow("Brightness:", brightness_row)

        self.speed_combo = QComboBox()
        for key, label in SPEEDS:
            self.speed_combo.addItem(label, key)
        self.speed_combo.setCurrentIndex(1)  # medium
        self.speed_combo.setToolTip("Adjusts speed live in the current mode")
        self.speed_combo.activated.connect(lambda _idx: self.apply_live_speed())
        form.addRow("Speed:", self.speed_combo)

        self.direction_combo = QComboBox()
        for key, label in DIRECTIONS:
            self.direction_combo.addItem(label, key)
        self.direction_combo.setToolTip("Adjusts direction live in the current mode")
        self.direction_combo.activated.connect(lambda _idx: self.apply_live_direction())
        form.addRow("Direction:", self.direction_combo)

        self.persist_checkbox = QCheckBox("Persist to motherboard flash (--persist)")
        self.persist_checkbox.setToolTip(
            "By default changes are volatile (RAM-only). Check this to save across reboots."
        )
        form.addRow("Storage:", self.persist_checkbox)

        action_row = QHBoxLayout()
        self.apply_btn = QPushButton("Apply")
        self.apply_btn.setDefault(True)
        self.apply_btn.clicked.connect(self._on_apply_clicked)

        self.off_btn = QPushButton("Turn Off")
        self.off_btn.clicked.connect(self._on_off_clicked)

        action_row.addWidget(self.apply_btn, 2)
        action_row.addWidget(self.off_btn, 1)
        form.addRow("", action_row)

        root.addWidget(controls_group)

        profiles_group = QGroupBox("Profiles")
        profiles_layout = QHBoxLayout(profiles_group)

        self.profile_combo = QComboBox()
        self.profile_combo.setMinimumWidth(160)
        profiles_layout.addWidget(self.profile_combo, 1)

        self.load_profile_btn = QPushButton("Load")
        self.load_profile_btn.clicked.connect(self._on_load_profile)
        profiles_layout.addWidget(self.load_profile_btn)

        self.save_profile_btn = QPushButton("Save Current...")
        self.save_profile_btn.clicked.connect(self._on_save_profile)
        profiles_layout.addWidget(self.save_profile_btn)

        self.refresh_profiles_btn = QPushButton("Refresh")
        self.refresh_profiles_btn.clicked.connect(self.refresh_profiles)
        profiles_layout.addWidget(self.refresh_profiles_btn)

        root.addWidget(profiles_group)
        return tab

    def _build_automation_tab(self) -> QWidget:
        tab = QWidget()
        layout = QVBoxLayout(tab)
        layout.setSpacing(10)

        self.automation_enabled_checkbox = QCheckBox(
            "Automatically switch lighting profiles on desktop state changes"
        )
        self.automation_enabled_checkbox.toggled.connect(self._on_automation_checkbox_toggled)
        layout.addWidget(self.automation_enabled_checkbox)

        self.live_state_label = QLabel("Session: Unlocked  |  Display: On  |  Music: Idle")
        self.live_state_label.setWordWrap(True)
        self.live_state_label.setStyleSheet("font-weight: bold; padding: 4px 0;")
        layout.addWidget(self.live_state_label)

        rules_group = QGroupBox("State Profile Rules (Priority: top to bottom)")
        rules_form = QFormLayout(rules_group)

        self.state_combos.clear()
        for state_key, state_label, state_desc in AUTOMATION_STATES:
            row = QHBoxLayout()
            combo = QComboBox()
            combo.setToolTip(state_desc)
            test_btn = QPushButton("Test")
            test_btn.setToolTip(f"Apply the selected action for '{state_label}' right now")
            test_btn.clicked.connect(
                lambda _checked=False, k=state_key: self._on_test_state_rule(k)
            )
            row.addWidget(combo, 1)
            row.addWidget(test_btn)
            rules_form.addRow(f"{state_label}:", row)
            self.state_combos[state_key] = combo

        layout.addWidget(rules_group)

        hint_label = QLabel(
            "Priority order: Monitor Display OFF > Screen Locked > Music Playing > Screen Unlocked.\n"
            "States set to '(None — do nothing)' fall through without changing lighting."
        )
        hint_label.setWordWrap(True)
        layout.addWidget(hint_label)

        btn_row = QHBoxLayout()
        self.save_automation_btn = QPushButton("Save Rules")
        self.save_automation_btn.clicked.connect(self._on_save_automation_clicked)

        self.apply_current_state_btn = QPushButton("Save && Apply Current State")
        self.apply_current_state_btn.clicked.connect(self._on_save_and_apply_automation)

        btn_row.addWidget(self.save_automation_btn)
        btn_row.addWidget(self.apply_current_state_btn)
        layout.addLayout(btn_row)
        layout.addStretch(1)
        return tab

    def _build_mqtt_tab(self) -> QWidget:
        tab = QWidget()
        layout = QVBoxLayout(tab)
        layout.setSpacing(10)

        conn_group = QGroupBox("Home Assistant MQTT Discovery Bridge")
        form = QFormLayout(conn_group)

        self.mqtt_broker_input = QLineEdit()
        self.mqtt_broker_input.setPlaceholderText("tcp://192.168.1.10:1883")
        form.addRow("Broker URL:", self.mqtt_broker_input)

        self.mqtt_user_input = QLineEdit()
        self.mqtt_user_input.setPlaceholderText("(optional)")
        form.addRow("Username:", self.mqtt_user_input)

        pass_row = QHBoxLayout()
        self.mqtt_pass_input = QLineEdit()
        self.mqtt_pass_input.setEchoMode(QLineEdit.EchoMode.Password)
        self.mqtt_pass_input.setPlaceholderText("(optional)")
        self.mqtt_pass_toggle_btn = QPushButton("Show")
        self.mqtt_pass_toggle_btn.setCheckable(True)
        self.mqtt_pass_toggle_btn.toggled.connect(self._on_mqtt_password_toggled)
        pass_row.addWidget(self.mqtt_pass_input, 1)
        pass_row.addWidget(self.mqtt_pass_toggle_btn)
        form.addRow("Password:", pass_row)

        self.mqtt_base_topic_input = QLineEdit()
        self.mqtt_base_topic_input.setPlaceholderText("jargb")
        form.addRow("Base Topic:", self.mqtt_base_topic_input)

        self.mqtt_discovery_input = QLineEdit()
        self.mqtt_discovery_input.setPlaceholderText("homeassistant")
        form.addRow("HA Discovery Prefix:", self.mqtt_discovery_input)

        self.mqtt_device_name_input = QLineEdit()
        self.mqtt_device_name_input.setPlaceholderText("(auto-detected from motherboard)")
        form.addRow("Device Name:", self.mqtt_device_name_input)

        self.mqtt_poll_input = QLineEdit()
        self.mqtt_poll_input.setPlaceholderText("30s")
        form.addRow("Poll Interval:", self.mqtt_poll_input)

        self.mqtt_include_all_checkbox = QCheckBox("Expose 'All Zones' entity in Home Assistant")
        form.addRow("Zones:", self.mqtt_include_all_checkbox)

        self.mqtt_autostart_checkbox = QCheckBox("Auto-start MQTT bridge when tray app launches")
        form.addRow("Startup:", self.mqtt_autostart_checkbox)

        layout.addWidget(conn_group)

        ctrl_row = QHBoxLayout()
        self.mqtt_status_label = QLabel("Status: Stopped")
        self.mqtt_status_label.setStyleSheet("font-weight: bold;")
        self.mqtt_save_btn = QPushButton("Save Config")
        self.mqtt_save_btn.clicked.connect(self._on_mqtt_save_clicked)
        self.mqtt_start_btn = QPushButton("Start Bridge")
        self.mqtt_start_btn.clicked.connect(self._on_mqtt_start_clicked)
        self.mqtt_stop_btn = QPushButton("Stop Bridge")
        self.mqtt_stop_btn.setEnabled(False)
        self.mqtt_stop_btn.clicked.connect(self._on_mqtt_stop_clicked)

        ctrl_row.addWidget(self.mqtt_status_label, 1)
        ctrl_row.addWidget(self.mqtt_save_btn)
        ctrl_row.addWidget(self.mqtt_start_btn)
        ctrl_row.addWidget(self.mqtt_stop_btn)
        layout.addLayout(ctrl_row)

        self.mqtt_log_view = QPlainTextEdit()
        self.mqtt_log_view.setReadOnly(True)
        self.mqtt_log_view.setMaximumHeight(110)
        self.mqtt_log_view.setPlaceholderText("mqtt-jargb bridge logs will appear here.")
        layout.addWidget(self.mqtt_log_view)
        return tab

    def _on_mqtt_password_toggled(self, visible: bool) -> None:
        self.mqtt_pass_input.setEchoMode(
            QLineEdit.EchoMode.Normal if visible else QLineEdit.EchoMode.Password
        )
        self.mqtt_pass_toggle_btn.setText("Hide" if visible else "Show")

    def sync_mqtt_from_config(self) -> None:
        """Populate MQTT tab inputs from the controller's MqttConfig."""
        cfg = self.controller.mqtt_config
        self.mqtt_broker_input.setText(cfg.broker)
        self.mqtt_user_input.setText(cfg.username)
        self.mqtt_pass_input.setText(cfg.password)
        self.mqtt_base_topic_input.setText(cfg.base_topic)
        self.mqtt_discovery_input.setText(cfg.discovery_prefix)
        self.mqtt_device_name_input.setText(cfg.device_name)
        self.mqtt_poll_input.setText(cfg.poll_interval)
        self.mqtt_include_all_checkbox.setChecked(cfg.include_all)
        self.mqtt_autostart_checkbox.setChecked(cfg.autostart)

    def _collect_mqtt_config(self) -> MqttConfig:
        return MqttConfig(
            broker=self.mqtt_broker_input.text().strip() or "tcp://localhost:1883",
            username=self.mqtt_user_input.text().strip(),
            password=self.mqtt_pass_input.text(),
            base_topic=self.mqtt_base_topic_input.text().strip() or "jargb",
            discovery_prefix=self.mqtt_discovery_input.text().strip() or "homeassistant",
            device_name=self.mqtt_device_name_input.text().strip(),
            include_all=self.mqtt_include_all_checkbox.isChecked(),
            poll_interval=self.mqtt_poll_input.text().strip() or "30s",
            persist=self.persist_checkbox.isChecked(),
            autostart=self.mqtt_autostart_checkbox.isChecked(),
            binary_path=self.controller.mqtt_config.binary_path,
        )

    def _on_mqtt_save_clicked(self) -> None:
        cfg = self._collect_mqtt_config()
        saved = self.controller.update_mqtt_config(cfg)
        self.status_label.setText(f"Saved MQTT configuration to {saved}")

    def _on_mqtt_start_clicked(self) -> None:
        cfg = self._collect_mqtt_config()
        self.mqtt_log_view.clear()
        self.controller.start_mqtt_bridge(cfg)

    def _on_mqtt_stop_clicked(self) -> None:
        self.controller.stop_mqtt_bridge()

    def update_mqtt_status(self, status_text: str, is_running: bool) -> None:
        self.mqtt_status_label.setText(f"Status: {status_text}")
        self.mqtt_start_btn.setText("Restart Bridge" if is_running else "Start Bridge")
        self.mqtt_stop_btn.setEnabled(is_running)

    def append_mqtt_log(self, line: str) -> None:
        self.mqtt_log_view.appendPlainText(line)

    def _populate_state_combos(
        self,
        user_profiles: List[str],
        bundled_profiles: List[str],
    ) -> None:
        for state_key, combo in self.state_combos.items():
            prev = combo.currentData()
            if prev is None:
                prev = self.controller.settings.state_profiles.get(state_key, STATE_ACTION_NONE)
            combo.blockSignals(True)
            combo.clear()
            combo.addItem("(None — do nothing)", STATE_ACTION_NONE)
            combo.addItem("Turn Lights Off", STATE_ACTION_OFF)
            for name in user_profiles:
                combo.addItem(name, name)
            for name in bundled_profiles:
                combo.addItem(f"{name} (bundled)", name)
            idx = combo.findData(prev)
            combo.setCurrentIndex(idx if idx >= 0 else 0)
            combo.blockSignals(False)

    def sync_automation_from_settings(self) -> None:
        """Load current TraySettings into the State Automation tab widgets."""
        settings = self.controller.settings
        self.automation_enabled_checkbox.blockSignals(True)
        self.automation_enabled_checkbox.setChecked(settings.automation_enabled)
        self.automation_enabled_checkbox.blockSignals(False)
        for state_key, combo in self.state_combos.items():
            target = settings.state_profiles.get(state_key, STATE_ACTION_NONE)
            idx = combo.findData(target)
            combo.setCurrentIndex(idx if idx >= 0 else 0)

    def update_live_state_display(self, state: DesktopState) -> None:
        resolved = resolve_state_action(state, self.controller.settings)
        if resolved:
            state_key, target = resolved
            target_label = "Turn Lights Off" if target == STATE_ACTION_OFF else target
            active_text = f"Active rule: {STATE_LABELS[state_key]} -> {target_label}"
        else:
            active_text = "Active rule: none"
        self.live_state_label.setText(f"{state.describe()}\n{active_text}")

    def _collect_automation_settings(self) -> TraySettings:
        return TraySettings(
            automation_enabled=self.automation_enabled_checkbox.isChecked(),
            state_profiles={
                key: str(combo.currentData() or STATE_ACTION_NONE)
                for key, combo in self.state_combos.items()
            },
            poll_interval_ms=self.controller.settings.poll_interval_ms,
        )

    def _on_automation_checkbox_toggled(self, enabled: bool) -> None:
        settings = self._collect_automation_settings()
        settings.automation_enabled = enabled
        self.controller.update_automation_settings(settings, apply_now=False)
        self.update_live_state_display(self.controller.state_monitor.state)

    def _on_save_automation_clicked(self) -> None:
        settings = self._collect_automation_settings()
        self.controller.update_automation_settings(settings, apply_now=False)
        self.update_live_state_display(self.controller.state_monitor.state)
        self.status_label.setText("Saved state automation rules.")

    def _on_save_and_apply_automation(self) -> None:
        settings = self._collect_automation_settings()
        result = self.controller.update_automation_settings(settings, apply_now=True)
        self.update_live_state_display(self.controller.state_monitor.state)
        if result is not None:
            self.show_command_result(result, "Saved rules and applied current state")
        else:
            self.status_label.setText("Saved rules (no rule configured for current state).")

    def _on_test_state_rule(self, state_key: str) -> None:
        combo = self.state_combos[state_key]
        target = str(combo.currentData() or STATE_ACTION_NONE)
        if not target:
            self.status_label.setText(f"No action configured for {STATE_LABELS[state_key]}.")
            return
        result = self.controller.apply_state_target(state_key, target)
        label = "Turn Lights Off" if target == STATE_ACTION_OFF else f"profile '{target}'"
        self.show_command_result(result, f"Tested {STATE_LABELS[state_key]} ({label})")

    def _on_brightness_value_changed(self, value: int) -> None:
        self.brightness_label.setText(f"{value}%")
        self._brightness_debounce.start()

    def _on_brightness_slider_released(self) -> None:
        if self._brightness_debounce.isActive():
            self._brightness_debounce.stop()
        self.apply_live_brightness()

    def apply_live_brightness(self) -> CommandResult:
        """Apply brightness immediately in the current hardware mode."""
        zone = self.zone_combo.currentData()
        value = self.brightness_slider.value()
        args = build_live_adjust_args(
            zone=zone,
            brightness=value,
            persist=self.persist_checkbox.isChecked(),
            dry_run=self.controller.dry_run,
        )
        result = self.controller.execute_command(args, f"Set brightness {value}% on {zone}")
        self.show_command_result(result, f"Brightness set to {value}% on {zone}")
        return result

    def apply_live_speed(self) -> CommandResult:
        """Apply speed immediately in the current hardware mode."""
        zone = self.zone_combo.currentData()
        speed = self.speed_combo.currentData()
        args = build_live_adjust_args(
            zone=zone,
            speed=speed,
            persist=self.persist_checkbox.isChecked(),
            dry_run=self.controller.dry_run,
        )
        result = self.controller.execute_command(args, f"Set speed {speed} on {zone}")
        self.show_command_result(result, f"Speed set to {speed} on {zone}")
        return result

    def apply_live_direction(self) -> CommandResult:
        """Apply animation direction immediately in the current hardware mode."""
        zone = self.zone_combo.currentData()
        direction = self.direction_combo.currentData()
        args = build_live_adjust_args(
            zone=zone,
            direction=direction,
            persist=self.persist_checkbox.isChecked(),
            dry_run=self.controller.dry_run,
        )
        result = self.controller.execute_command(args, f"Set direction {direction} on {zone}")
        self.show_command_result(result, f"Direction set to {direction} on {zone}")
        return result

    def _update_zone_alias_button(self) -> None:
        zone = self.zone_combo.currentData()
        self.zone_alias_btn.setEnabled(zone is not None and zone != "all")

    def refresh_zone_labels(self) -> None:
        """Update zone combo labels from controller.zone_aliases while preserving selection."""
        current = self.zone_combo.currentData()
        self.zone_combo.blockSignals(True)
        for idx, (key, default_label) in enumerate(ZONES):
            if idx < self.zone_combo.count():
                self.zone_combo.setItemText(
                    idx,
                    format_zone_display(key, default_label, self.controller.zone_aliases),
                )
        if current is not None:
            pos = self.zone_combo.findData(current)
            if pos >= 0:
                self.zone_combo.setCurrentIndex(pos)
        self.zone_combo.blockSignals(False)
        self._update_zone_alias_button()

    def _on_edit_zone_alias(self) -> None:
        zone = str(self.zone_combo.currentData() or "")
        if not zone or zone == "all":
            return
        current_alias = self.controller.zone_aliases.get(zone, "")
        alias, ok = QInputDialog.getText(
            self,
            f"Zone Alias ({zone})",
            f"Friendly alias for {zone} (leave blank to clear):",
            text=current_alias,
        )
        if not ok:
            return
        try:
            saved = self.controller.set_zone_alias(zone, alias)
        except ValueError as exc:
            self.status_label.setText(f"Error: {exc}")
            return
        if alias.strip():
            self.status_label.setText(f"Aliased {zone} -> '{alias.strip()}' ({saved})")
        else:
            self.status_label.setText(f"Cleared alias for {zone} ({saved})")

    def _on_mode_changed(self) -> None:
        mode = self.mode_combo.currentData()
        is_off = mode == "off"
        self.rainbow_checkbox.setEnabled(not is_off)
        if not is_off:
            self.rainbow_checkbox.setChecked(mode in RAINBOW_DEFAULT_MODES)
        self._update_color_controls_enabled()

    def _update_color_controls_enabled(self) -> None:
        mode = self.mode_combo.currentData()
        enabled = mode != "off" and not self.rainbow_checkbox.isChecked()
        self.color_input.setEnabled(enabled)
        self.color_pick_btn.setEnabled(enabled)
        for btn in self._swatch_buttons:
            btn.setEnabled(enabled)

    def _set_color(self, hex_code: str) -> None:
        clean = hex_code.strip().lstrip("#")
        self.rainbow_checkbox.setChecked(False)
        self.color_input.setText(clean)

    def _sync_swatch_from_text(self, text: str) -> None:
        first = text.split(",")[0].strip()
        if first and not first.startswith("#"):
            first = f"#{first}"
        color = QColor(first)
        if color.isValid():
            self._current_color = color
            fg = "#000000" if color.lightness() > 140 else "#ffffff"
            self.color_pick_btn.setStyleSheet(
                f"background-color: {color.name()}; color: {fg};"
            )
        else:
            self.color_pick_btn.setStyleSheet("")

    def _open_color_dialog(self) -> None:
        chosen = QColorDialog.getColor(self._current_color, self, "Select LED Color")
        if chosen.isValid():
            self._set_color(chosen.name())

    def _on_apply_clicked(self) -> None:
        mode = self.mode_combo.currentData()
        zone = self.zone_combo.currentData()
        args = build_apply_args(
            zone=zone,
            mode=mode,
            colors=self.color_input.text(),
            use_rainbow=self.rainbow_checkbox.isChecked(),
            brightness=self.brightness_slider.value(),
            speed=self.speed_combo.currentData(),
            direction=self.direction_combo.currentData(),
            persist=self.persist_checkbox.isChecked(),
            dry_run=self.controller.dry_run,
        )
        result = self.controller.execute_command(args, f"Apply {mode} on {zone}")
        self.show_command_result(result, f"Applied {mode} on {zone}")

    def _on_off_clicked(self) -> None:
        zone = self.zone_combo.currentData()
        args = build_apply_args(
            zone=zone,
            mode="off",
            persist=self.persist_checkbox.isChecked(),
            dry_run=self.controller.dry_run,
        )
        result = self.controller.execute_command(args, f"Turn off {zone}")
        self.show_command_result(result, f"Turned off {zone}")

    def refresh_profiles(self) -> None:
        current = self.profile_combo.currentData()
        self.profile_combo.clear()
        user_profiles, bundled_profiles = list_profiles(
            self.controller.config_dir, self.controller.bundled_preset_dir
        )
        for name in user_profiles:
            self.profile_combo.addItem(name, name)
        for name in bundled_profiles:
            self.profile_combo.addItem(f"{name} (bundled)", name)

        has_profiles = self.profile_combo.count() > 0
        self.load_profile_btn.setEnabled(has_profiles)
        if not has_profiles:
            self.profile_combo.addItem("(no profiles found)", "")
        elif current:
            idx = self.profile_combo.findData(current)
            if idx >= 0:
                self.profile_combo.setCurrentIndex(idx)

        self._populate_state_combos(user_profiles, bundled_profiles)

    def _on_load_profile(self) -> None:
        name = self.profile_combo.currentData()
        if not name:
            return
        result = self.controller.load_profile(name, persist=self.persist_checkbox.isChecked())
        self.show_command_result(result, f"Loaded profile '{name}'")

    def _on_save_profile(self) -> None:
        name, ok = QInputDialog.getText(
            self,
            "Save Profile",
            f"Profile name (saved in {self.controller.config_dir}):",
        )
        name = name.strip()
        if not ok or not name:
            return
        result = self.controller.save_profile(name)
        if result.ok:
            self.refresh_profiles()
            idx = self.profile_combo.findData(name)
            if idx >= 0:
                self.profile_combo.setCurrentIndex(idx)
        self.show_command_result(result, f"Saved profile '{name}'")

    def refresh_hardware_state(self) -> None:
        result = self.controller.read_device_state()
        self.show_command_result(result, "Read hardware state")

    def show_command_result(self, result: CommandResult, success_label: str) -> None:
        if result.ok:
            self.status_label.setText(success_label)
        else:
            self.status_label.setText(f"Error: {result.summary}")
        output = result.stdout.strip()
        if result.stderr.strip():
            output = f"{output}\n{result.stderr.strip()}".strip()
        self.output_view.setPlainText(output or result.summary)

    def closeEvent(self, event: QCloseEvent) -> None:
        """Hide to system tray when available; otherwise quit cleanly."""
        if QSystemTrayIcon.isSystemTrayAvailable() and self.controller.tray_icon is not None:
            event.ignore()
            self.hide()
        else:
            event.accept()
            self.controller.quit_app()
