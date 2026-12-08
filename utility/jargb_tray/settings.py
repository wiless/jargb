"""Persistent tray automation settings and desktop state priority resolution."""

from __future__ import annotations

import json
from dataclasses import dataclass, field
from pathlib import Path
from typing import Dict, List, Optional, Tuple

from .cli_runner import get_config_dir

# Use .conf (JSON contents) so `jargb -lp` (*.json) never lists app settings as a profile.
SETTINGS_FILENAME = "tray_settings.conf"

STATE_ACTION_NONE = ""
STATE_ACTION_OFF = "__off__"

AUTOMATION_STATES: List[Tuple[str, str, str]] = [
    (
        "display_off",
        "Monitor Display OFF",
        "When all connected monitors enter DPMS off / power-saving mode",
    ),
    (
        "locked",
        "Screen Locked",
        "When the KDE lock screen is active",
    ),
    (
        "music_playing",
        "Music Playing",
        "When any MPRIS2 media player (Spotify, browser, VLC, etc.) is playing",
    ),
    (
        "unlocked",
        "Screen Unlocked",
        "Active desktop state (unlocked, display on, no music playing)",
    ),
]

STATE_PRIORITY: Tuple[str, ...] = tuple(key for key, _label, _desc in AUTOMATION_STATES)
STATE_LABELS: Dict[str, str] = {key: label for key, label, _desc in AUTOMATION_STATES}


@dataclass
class DesktopState:
    """Snapshot of the observed KDE desktop state."""

    locked: bool = False
    display_off: bool = False
    music_playing: bool = False

    def active_states(self) -> List[str]:
        """Return currently active automation state keys in priority order."""
        active: List[str] = []
        if self.display_off:
            active.append("display_off")
        if self.locked:
            active.append("locked")
        if self.music_playing:
            active.append("music_playing")
        if not self.locked:
            active.append("unlocked")
        return active

    def describe(self) -> str:
        lock_str = "Locked" if self.locked else "Unlocked"
        disp_str = "OFF" if self.display_off else "On"
        music_str = "Playing" if self.music_playing else "Idle"
        return f"Session: {lock_str}  |  Display: {disp_str}  |  Music: {music_str}"


def _default_state_profiles() -> Dict[str, str]:
    return {key: STATE_ACTION_NONE for key in STATE_PRIORITY}


@dataclass
class TraySettings:
    """Persistent tray automation settings."""

    automation_enabled: bool = True
    state_profiles: Dict[str, str] = field(default_factory=_default_state_profiles)
    poll_interval_ms: int = 2000

    def has_any_rule(self) -> bool:
        return any(bool(v) for v in self.state_profiles.values())


def load_tray_settings(config_dir: Optional[Path] = None) -> TraySettings:
    """Load persisted tray settings from `<config_dir>/tray_settings.conf`."""
    cfg_dir = config_dir if config_dir is not None else get_config_dir()
    path = cfg_dir / SETTINGS_FILENAME
    settings = TraySettings()
    if not path.is_file():
        return settings
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return settings

    if isinstance(raw, dict):
        settings.automation_enabled = bool(raw.get("automation_enabled", True))
        poll = raw.get("poll_interval_ms", 2000)
        if isinstance(poll, int) and 250 <= poll <= 60000:
            settings.poll_interval_ms = poll
        raw_profiles = raw.get("state_profiles", {})
        if isinstance(raw_profiles, dict):
            for key in STATE_PRIORITY:
                val = raw_profiles.get(key, STATE_ACTION_NONE)
                if isinstance(val, str):
                    settings.state_profiles[key] = val.strip()
    return settings


def save_tray_settings(settings: TraySettings, config_dir: Optional[Path] = None) -> Path:
    """Persist tray settings to `<config_dir>/tray_settings.conf`."""
    cfg_dir = config_dir if config_dir is not None else get_config_dir()
    cfg_dir.mkdir(parents=True, exist_ok=True)
    path = cfg_dir / SETTINGS_FILENAME
    payload = {
        "automation_enabled": bool(settings.automation_enabled),
        "poll_interval_ms": int(settings.poll_interval_ms),
        "state_profiles": {
            key: settings.state_profiles.get(key, STATE_ACTION_NONE)
            for key in STATE_PRIORITY
        },
    }
    path.write_text(json.dumps(payload, indent=2) + "\n", encoding="utf-8")
    return path


def resolve_state_action(
    state: DesktopState,
    settings: TraySettings,
) -> Optional[Tuple[str, str]]:
    """
    Resolve the highest-priority configured `(state_key, target_action)` for `state`.

    Priority: display_off > locked > music_playing > unlocked.
    Unconfigured states fall through to the next matching configured state.
    Returns None if automation is disabled or no matching state has a rule.
    """
    if not settings.automation_enabled:
        return None
    for state_key in state.active_states():
        target = settings.state_profiles.get(state_key, STATE_ACTION_NONE).strip()
        if target:
            return state_key, target
    return None
