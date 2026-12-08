"""jargb KDE System Tray utility package."""

from .cli_runner import (
    BUNDLED_PRESET_DIR,
    REPO_ROOT,
    CommandResult,
    build_apply_args,
    build_live_adjust_args,
    build_profile_args,
    build_save_profile_args,
    get_config_dir,
    list_profiles,
    resolve_jargb_command,
    run_jargb_command,
)
from .control_panel import ControlPanelWindow
from .icon import create_tray_icon
from .mqtt_manager import (
    MqttBridgeManager,
    MqttConfig,
    load_mqtt_config,
    mqtt_env_path,
    resolve_mqtt_binary,
    save_mqtt_config,
)
from .settings import (
    AUTOMATION_STATES,
    STATE_ACTION_NONE,
    STATE_ACTION_OFF,
    STATE_LABELS,
    STATE_PRIORITY,
    DesktopState,
    TraySettings,
    load_tray_settings,
    resolve_state_action,
    save_tray_settings,
)
from .state_monitor import DesktopStateMonitor, detect_display_off
from .tray_app import SystemTrayApp, main, parse_args

__all__ = [
    "AUTOMATION_STATES",
    "BUNDLED_PRESET_DIR",
    "CommandResult",
    "ControlPanelWindow",
    "DesktopState",
    "DesktopStateMonitor",
    "MqttBridgeManager",
    "MqttConfig",
    "REPO_ROOT",
    "STATE_ACTION_NONE",
    "STATE_ACTION_OFF",
    "STATE_LABELS",
    "STATE_PRIORITY",
    "SystemTrayApp",
    "TraySettings",
    "build_apply_args",
    "build_live_adjust_args",
    "build_profile_args",
    "build_save_profile_args",
    "create_tray_icon",
    "detect_display_off",
    "get_config_dir",
    "list_profiles",
    "load_mqtt_config",
    "load_tray_settings",
    "main",
    "mqtt_env_path",
    "parse_args",
    "resolve_jargb_command",
    "resolve_mqtt_binary",
    "resolve_state_action",
    "run_jargb_command",
    "save_mqtt_config",
    "save_tray_settings",
]
