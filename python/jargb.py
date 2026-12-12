#!/usr/bin/env python3
"""
jargb.py - OpenRGB-compatible Linux HID CLI & library for MSI Mystic Light (0db0:0076)
native hardware effects via Feature Report 0x50 (290 bytes).

Zero external dependencies (Python 3 standard library + Linux /dev/hidraw* ioctls).
All writes are volatile (RAM-only, byte[289] = 0x00) unless --persist is passed.
"""

from __future__ import annotations

import dataclasses
import fcntl
import glob
import json
import os
import random
import sys
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

__version__ = "0.2.0"

VID = 0x0DB0
PID = 0x0076
REPORT_ID_CONFIG = 0x50
REPORT_LEN_CONFIG = 290
NUM_SLOTS = 18
SLOT_SIZE = 16
SLOT_SELECT_ALL = 17
ACTIVE_ZONE_SLOTS = (0, 1, 2, 3)

BUNDLED_PRESET_DIR = Path(__file__).resolve().parent.parent / "presets"
ZONES_CONFIG_FILENAME = "zones.conf"
PHYSICAL_ZONE_KEYS = ("jargb1", "jargb2", "jargb3", "jaf")


def default_config_dir() -> Path:
    xdg = os.environ.get("XDG_CONFIG_HOME", "").strip()
    base = Path(xdg) if xdg else (Path.home() / ".config")
    return base / "jargb"

DEFAULT_PALETTE: List[Tuple[int, int, int]] = [
    (0xFF, 0x00, 0x00),
    (0x00, 0xFF, 0x00),
    (0x00, 0x00, 0xFF),
    (0xFF, 0xFF, 0xFF),
]

NAMED_COLORS: Dict[str, Tuple[int, int, int]] = {
    "red": (0xFF, 0x00, 0x00),
    "green": (0x00, 0xFF, 0x00),
    "blue": (0x00, 0x00, 0xFF),
    "white": (0xFF, 0xFF, 0xFF),
    "warmwhite": (0xFF, 0xD2, 0x96),
    "warm-white": (0xFF, 0xD2, 0x96),
    "black": (0x00, 0x00, 0x00),
    "off": (0x00, 0x00, 0x00),
    "yellow": (0xFF, 0xFF, 0x00),
    "cyan": (0x00, 0xFF, 0xFF),
    "aqua": (0x00, 0xFF, 0xFF),
    "magenta": (0xFF, 0x00, 0xFF),
    "orange": (0xFF, 0x66, 0x00),
    "purple": (0x80, 0x00, 0xFF),
    "violet": (0x94, 0x00, 0xD3),
    "indigo": (0x4B, 0x00, 0x82),
    "pink": (0xFF, 0x14, 0x93),
    "lime": (0x80, 0xFF, 0x00),
    "teal": (0x00, 0x80, 0x80),
    "gold": (0xFF, 0xD7, 0x00),
    "coral": (0xFF, 0x50, 0x40),
    "silver": (0xC0, 0xC0, 0xC0),
    "gray": (0x80, 0x80, 0x80),
    "grey": (0x80, 0x80, 0x80),
}

# Firmware-accepted hardware modes on 0db0:0076 Report 0x50 (0x00..0x0A)
MODES: Dict[str, int] = {
    "off": 0x00,
    "wave": 0x01,
    "steady": 0x02,
    "static": 0x02,
    "flame": 0x03,
    "breathing": 0x04,
    "breath": 0x04,
    "color-ring": 0x05,
    "colorring": 0x05,
    "rainbow": 0x05,
    "lightning": 0x06,
    "recreation": 0x07,
    "meteor": 0x08,
    "direct": 0x09,
    "advanced": 0x09,
    "godlike": 0x0A,
}

MODE_NAMES: Dict[int, str] = {
    0x00: "Off",
    0x01: "Wave",
    0x02: "Steady",
    0x03: "Flame",
    0x04: "Breathing",
    0x05: "Color Ring",
    0x06: "Lightning",
    0x07: "Recreation",
    0x08: "Meteor",
    0x09: "Direct",
    0x0A: "GodLike",
}

MODE_CANONICAL: Dict[int, str] = {
    0x00: "off",
    0x01: "wave",
    0x02: "steady",
    0x03: "flame",
    0x04: "breathing",
    0x05: "rainbow",
    0x06: "lightning",
    0x07: "recreation",
    0x08: "meteor",
    0x09: "direct",
    0x0A: "godlike",
}

MODE_STATUS: Dict[int, str] = {
    0x00: "verified",
    0x01: "verified",
    0x02: "verified",
    0x03: "verified",
    0x04: "verified",
    0x05: "verified",
    0x06: "verified",
    0x07: "inactive on MS-7E81 Report 0x50",
    0x08: "verified",
    0x09: "direct per-LED streaming (OpenRGB)",
    0x0A: "inactive on MS-7E81 Report 0x50",
}

ZONE_SLOTS: Dict[str, int] = {
    "0": 0,
    "1": 1,
    "2": 2,
    "3": 3,
    "jargb1": 0,
    "jargb2": 1,
    "jargb3": 2,
    "jaf": 3,
    "slot0": 0,
    "slot1": 1,
    "slot2": 2,
    "slot3": 3,
    "all": SLOT_SELECT_ALL,
}

SLOT_NAMES: Dict[int, str] = {
    0: "jargb1",
    1: "jargb2",
    2: "jargb3",
    3: "jaf",
    17: "all",
}

SLOT_DISPLAY: Dict[int, str] = {
    0: "JARGB 1",
    1: "JARGB 2",
    2: "JARGB 3",
    3: "JAF",
    17: "All",
}

SPEED_NAMES: Dict[int, str] = {0: "slow", 1: "medium", 2: "fast", 3: "3"}
DIRECTION_NAMES: Dict[int, str] = {0: "right", 1: "left"}


def _hidiocsfeature(length: int) -> int:
    return (3 << 30) | (length << 16) | (ord("H") << 8) | 0x06


def _hidiocgfeature(length: int) -> int:
    return (3 << 30) | (length << 16) | (ord("H") << 8) | 0x07


@dataclasses.dataclass
class Device:
    path: str
    name: str
    serial: str
    phys: str = ""

    def read_report50(self) -> bytearray:
        fd = os.open(self.path, os.O_RDONLY)
        try:
            buf = bytearray(REPORT_LEN_CONFIG)
            buf[0] = REPORT_ID_CONFIG
            res = fcntl.ioctl(fd, _hidiocgfeature(REPORT_LEN_CONFIG), buf)
            if res != REPORT_LEN_CONFIG:
                raise RuntimeError(f"Expected {REPORT_LEN_CONFIG} bytes, got {res}")
            return buf
        finally:
            os.close(fd)

    def write_report50(self, buf: bytearray) -> int:
        if len(buf) != REPORT_LEN_CONFIG or buf[0] != REPORT_ID_CONFIG:
            raise ValueError("Invalid 0x50 report buffer")
        fd = os.open(self.path, os.O_RDWR)
        try:
            return fcntl.ioctl(fd, _hidiocsfeature(REPORT_LEN_CONFIG), buf)
        finally:
            os.close(fd)


def discover() -> List[Device]:
    """Scan /sys/class/hidraw for MSI Mystic Light (0db0:0076) devices."""
    devices: List[Device] = []
    for sys_path in sorted(glob.glob("/sys/class/hidraw/hidraw*")):
        uevent_path = os.path.join(sys_path, "device", "uevent")
        if not os.path.exists(uevent_path):
            continue
        with open(uevent_path, "r", encoding="utf-8", errors="ignore") as f:
            uevent = f.read()
        if f"{VID:08X}:{PID:08X}" not in uevent.upper():
            continue
        name = "MSI MYSTIC LIGHT"
        serial = ""
        phys = ""
        for line in uevent.splitlines():
            if line.startswith("HID_NAME="):
                name = line.split("=", 1)[1].strip()
            elif line.startswith("HID_UNIQ="):
                serial = line.split("=", 1)[1].strip()
            elif line.startswith("HID_PHYS="):
                phys = line.split("=", 1)[1].strip()
        devices.append(
            Device(
                path="/dev/" + os.path.basename(sys_path),
                name=name,
                serial=serial,
                phys=phys,
            )
        )
    return devices


def select_device(devices: Sequence[Device], selector: Optional[str]) -> Device:
    if not devices:
        raise RuntimeError("No MSI Mystic Light (0db0:0076) hidraw device found")
    if selector is None:
        return devices[0]
    try:
        idx = int(selector)
        if 0 <= idx < len(devices):
            return devices[idx]
        raise RuntimeError(f"Device index {idx} out of range (found {len(devices)})")
    except ValueError:
        needle = selector.lower()
        for dev in devices:
            if needle in dev.name.lower() or needle in dev.serial.lower() or needle in dev.path.lower():
                return dev
        raise RuntimeError(f"No matching MSI Mystic Light device for '{selector}'")


def parse_color_token(token: str) -> Tuple[int, int, int]:
    t = token.strip().lower()
    if t == "random":
        return random.randint(0, 255), random.randint(0, 255), random.randint(0, 255)
    if t in NAMED_COLORS:
        return NAMED_COLORS[t]
    if t.startswith("#"):
        t = t[1:]
    elif t.startswith("0x"):
        t = t[2:]
    if len(t) == 3:
        t = t[0] * 2 + t[1] * 2 + t[2] * 2
    if len(t) != 6:
        raise ValueError(
            f"Invalid color '{token}' (expected RRGGBB, #RRGGBB, 0xRRGGBB, named color like red/blue/cyan, or 'random')"
        )
    try:
        return int(t[0:2], 16), int(t[2:4], 16), int(t[4:6], 16)
    except ValueError as e:
        raise ValueError(f"Invalid RGB hex color '{token}'") from e


def parse_colors(color_spec: str) -> List[Tuple[int, int, int]]:
    parts = [p for p in color_spec.replace(" ", ",").split(",") if p]
    if not parts:
        raise ValueError("Color list cannot be empty")
    if len(parts) > 4:
        raise ValueError("At most 4 RGB colors are supported per zone")
    return [parse_color_token(p) for p in parts]


def parse_mode(mode_str: str) -> int:
    key = mode_str.strip().lower().replace("_", "-")
    if key in MODES:
        return MODES[key]
    try:
        val = int(key, 0)
    except ValueError as e:
        known = ", ".join(sorted(set(MODE_CANONICAL.values())))
        raise ValueError(f"Unknown mode '{mode_str}'. Known: {known} (or 0x00..0x0a)") from e
    if not (0 <= val <= 0xFF):
        raise ValueError("Mode value must be 0..255")
    return val


def normalize_alias_key(value: str) -> str:
    """Normalize a zone alias for case-, space-, hyphen-, and underscore-insensitive matching."""
    return value.strip().lower().replace(" ", "").replace("-", "").replace("_", "")


def canonical_zone_key(zone_str: str) -> str:
    """Resolve a built-in zone token to its canonical key ('jargb1'..'jargb3', 'jaf', 'all')."""
    key = zone_str.strip().lower().replace("_", "").replace(" ", "")
    if key in ZONE_SLOTS:
        return SLOT_NAMES[ZONE_SLOTS[key]]
    raise ValueError(f"Unknown zone '{zone_str}'. Valid: all, 0..3, jargb1..jargb3, jaf")


def zone_aliases_path(config_dir: Path) -> Path:
    return config_dir / ZONES_CONFIG_FILENAME


def set_zone_alias(aliases: Dict[str, str], zone_key: str, alias: str) -> None:
    """Assign or clear (empty alias) a friendly alias for a physical zone."""
    canon = canonical_zone_key(zone_key)
    if canon not in PHYSICAL_ZONE_KEYS:
        raise ValueError(f"Aliases are only supported for physical headers (jargb1..jargb3, jaf); got '{zone_key}'")
    trimmed = alias.strip()
    if not trimmed:
        aliases.pop(canon, None)
        return
    norm = normalize_alias_key(trimmed)
    if not norm:
        raise ValueError(f"Alias '{alias}' must contain at least one non-separator character")
    if norm in ZONE_SLOTS or trimmed.lower().replace("_", "").replace(" ", "") in ZONE_SLOTS:
        raise ValueError(f"Alias '{trimmed}' conflicts with a built-in zone name")
    for other_zone, other_alias in aliases.items():
        if other_zone == canon:
            continue
        if normalize_alias_key(other_alias) == norm:
            raise ValueError(f"Alias '{trimmed}' is already assigned to {other_zone}")
    aliases[canon] = trimmed


def load_zone_aliases(config_dir: Optional[Path]) -> Dict[str, str]:
    """Load user zone aliases from <config_dir>/zones.conf (returns {} if missing)."""
    out: Dict[str, str] = {}
    if config_dir is None:
        return out
    path = zone_aliases_path(config_dir)
    if not path.is_file():
        return out
    raw = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(raw, dict):
        return out
    entries = raw.get("aliases") if isinstance(raw.get("aliases"), dict) else raw
    for k, v in entries.items():
        if not isinstance(k, str) or not isinstance(v, str):
            continue
        try:
            canon = canonical_zone_key(k)
        except ValueError:
            continue
        if canon in PHYSICAL_ZONE_KEYS and v.strip():
            try:
                set_zone_alias(out, canon, v)
            except ValueError:
                continue
    return out


def save_zone_aliases(config_dir: Path, aliases: Dict[str, str]) -> Path:
    """Save user zone aliases to <config_dir>/zones.conf."""
    config_dir.mkdir(parents=True, exist_ok=True)
    path = zone_aliases_path(config_dir)
    ordered = {z: aliases[z].strip() for z in PHYSICAL_ZONE_KEYS if aliases.get(z, "").strip()}
    path.write_text(json.dumps(ordered, indent=2) + "\n", encoding="utf-8")
    return path


def format_aliases_summary(aliases: Optional[Dict[str, str]]) -> str:
    if not aliases:
        return ""
    parts = [f"{z}={aliases[z].strip()}" for z in PHYSICAL_ZONE_KEYS if aliases.get(z, "").strip()]
    return ", ".join(parts)


def parse_zone(zone_str: str, aliases: Optional[Dict[str, str]] = None) -> str:
    key = zone_str.strip().lower().replace("_", "").replace(" ", "")
    if key in ZONE_SLOTS:
        return key
    norm = normalize_alias_key(zone_str)
    if norm and aliases:
        for z in PHYSICAL_ZONE_KEYS:
            name = aliases.get(z, "").strip()
            if name and normalize_alias_key(name) == norm:
                return z
    summary = format_aliases_summary(aliases)
    if summary:
        raise ValueError(f"Unknown zone '{zone_str}'. Valid: all, 0..3, jargb1..jargb3, jaf (aliases: {summary})")
    raise ValueError("Unknown zone '%s'. Valid: all, 0..3, jargb1..jargb3, jaf" % zone_str)


def parse_brightness_pct(value: str) -> int:
    """Map OpenRGB percentage (0..100) to hardware brightness level (0..5)."""
    pct = int(value)
    if not (0 <= pct <= 100):
        raise ValueError("Brightness percentage must be 0..100")
    if pct == 0:
        return 0
    return min(5, (pct - 1) // 20 + 1)


def parse_speed(value: str) -> int:
    """Map OpenRGB speed percentage (0..100) or name (slow|medium|fast) to hardware speed (0..2)."""
    key = value.strip().lower()
    if key in ("slow",):
        return 0
    if key in ("medium", "med"):
        return 1
    if key in ("fast",):
        return 2
    pct = int(key)
    if not (0 <= pct <= 100):
        raise ValueError("Speed must be 0..100 or slow|medium|fast")
    if pct <= 33:
        return 0
    if pct <= 66:
        return 1
    return 2


def parse_direction(value: str) -> int:
    key = value.strip().lower()
    if key in ("right", "0"):
        return 0
    if key in ("left", "1"):
        return 1
    raise ValueError("Direction must be right|left (or 0|1)")


def pack_flags(
    speed: int,
    brightness: int,
    use_palette: bool,
    direction: int,
    global_sync: bool,
) -> int:
    if not (0 <= speed <= 3):
        raise ValueError("speed must be 0..3")
    if not (0 <= brightness <= 5):
        raise ValueError("brightness must be 0..5")
    if direction not in (0, 1):
        raise ValueError("direction must be 0 or 1")
    return (
        ((1 if global_sync else 0) << 7)
        | (direction << 6)
        | ((1 if use_palette else 0) << 5)
        | (brightness << 2)
        | speed
    )


def unpack_flags(val: int) -> Dict[str, int]:
    return {
        "speed": val & 0x03,
        "brightness": (val >> 2) & 0x07,
        "use_palette": (val >> 5) & 0x01,
        "direction": (val >> 6) & 0x01,
        "global_sync": (val >> 7) & 0x01,
    }


def write_slot(
    buf: bytearray,
    slot_idx: int,
    mode: int,
    colors: Optional[List[Tuple[int, int, int]]],
    sub: Optional[int],
    flags: int,
    leds: Optional[int] = None,
) -> None:
    off = 1 + slot_idx * SLOT_SIZE
    buf[off + 0] = mode & 0xFF
    if colors:
        for i in range(4):
            r, g, b = colors[min(i, len(colors) - 1)]
            buf[off + 1 + i * 3 + 0] = r
            buf[off + 1 + i * 3 + 1] = g
            buf[off + 1 + i * 3 + 2] = b
    if sub is not None:
        buf[off + 13] = sub & 0x03
    buf[off + 14] = flags & 0xFF
    if leds is not None:
        buf[off + 15] = leds & 0xFF


def decode_slot_dict(chunk: bytes) -> Dict[str, Any]:
    mode = chunk[0]
    flags = unpack_flags(chunk[14])
    color_count = (chunk[13] & 0x03) + 1
    all_colors = [chunk[1 + i * 3 : 4 + i * 3].hex() for i in range(4)]
    return {
        "mode": MODE_CANONICAL.get(mode, f"0x{mode:02x}"),
        "colors": all_colors[:color_count],
        "palette": bool(flags["use_palette"]),
        "speed": SPEED_NAMES.get(flags["speed"], str(flags["speed"])),
        "brightness": flags["brightness"],
        "direction": DIRECTION_NAMES.get(flags["direction"], "right"),
        "leds": chunk[15],
        "global_sync": bool(flags["global_sync"]),
    }


def format_slot_line(
    slot_idx: int,
    chunk: bytes,
    aliases: Optional[Dict[str, str]] = None,
) -> str:
    mode = chunk[0]
    mode_name = MODE_NAMES.get(mode, f"0x{mode:02x}")
    c1, c2, c3, c4 = (chunk[1 + i * 3 : 4 + i * 3].hex() for i in range(4))
    n_colors = (chunk[13] & 0x03) + 1
    flags = unpack_flags(chunk[14])
    leds = chunk[15]
    name = SLOT_NAMES.get(slot_idx, f"slot{slot_idx}")
    src = f"pal({n_colors})" if flags["use_palette"] else "rainbow"
    alias_suffix = ""
    if aliases and name in aliases and aliases[name].strip():
        alias_suffix = f" [{aliases[name].strip()}]"
    return (
        f"  {name:<6} (slot {slot_idx:2d}) | mode=0x{mode:02x} ({mode_name:<10}) | "
        f"{src:<7} #{c1},#{c2},#{c3},#{c4} | "
        f"spd={SPEED_NAMES.get(flags['speed'], '?'):<6} bri={flags['brightness']}/5 "
        f"dir={DIRECTION_NAMES.get(flags['direction'], '?'):<5} sync={flags['global_sync']} | "
        f"leds={leds}{alias_suffix}"
    )


def format_report(
    buf: bytes | bytearray,
    show_empty: bool = False,
    aliases: Optional[Dict[str, str]] = None,
) -> str:
    lines = [f"Report 0x{buf[0]:02x} (len={len(buf)}, persist={buf[289]}):"]
    for slot in range(NUM_SLOTS):
        off = 1 + slot * SLOT_SIZE
        chunk = bytes(buf[off : off + SLOT_SIZE])
        if not show_empty and all(b == 0 for b in chunk):
            continue
        lines.append(format_slot_line(slot, chunk, aliases=aliases))
    return "\n".join(lines)


@dataclasses.dataclass
class ZoneAction:
    zone: str = "all"
    mode: Optional[int] = None
    colors: Optional[List[Tuple[int, int, int]]] = None
    speed: Optional[int] = None
    brightness: Optional[int] = None
    direction: Optional[int] = None
    size: Optional[int] = None
    force_palette: bool = False
    force_rainbow: bool = False


def apply_zone_action(buf: bytearray, action: ZoneAction) -> None:
    target_slot = ZONE_SLOTS[action.zone]
    ref_slot = 0 if target_slot == SLOT_SELECT_ALL else target_slot
    ref_off = 1 + ref_slot * SLOT_SIZE
    cur_flags = unpack_flags(buf[ref_off + 14])

    if action.mode is not None:
        mode = action.mode
    elif action.colors is not None:
        # Match OpenRGB behavior: passing -c without -m defaults to Steady/Static
        mode = MODES["steady"]
    else:
        mode = buf[ref_off + 0]

    speed = action.speed if action.speed is not None else cur_flags["speed"]
    brightness = action.brightness if action.brightness is not None else (cur_flags["brightness"] or 5)
    direction = action.direction if action.direction is not None else cur_flags["direction"]

    if action.force_palette and action.force_rainbow:
        raise ValueError("Cannot specify both --palette and --rainbow")
    if action.force_palette:
        use_palette = True
    elif action.force_rainbow:
        use_palette = False
    elif action.colors is not None:
        use_palette = True
    elif action.mode is not None and action.mode in (0x01, 0x03, 0x05, 0x08):
        use_palette = False
    else:
        use_palette = bool(cur_flags["use_palette"])

    colors = action.colors
    if colors is None and not use_palette:
        colors = DEFAULT_PALETTE

    if action.colors is not None:
        sub = len(action.colors) - 1
    elif not use_palette:
        sub = 0x03
    else:
        sub = 0x00 if mode in (0x00, 0x02, 0x04) else int(buf[ref_off + 13] & 0x03)

    if target_slot == SLOT_SELECT_ALL:
        flags_all = pack_flags(speed, brightness, use_palette, direction, global_sync=True)
        flags_child = pack_flags(speed, brightness, use_palette, direction, global_sync=False)
        write_slot(buf, SLOT_SELECT_ALL, mode, colors, sub, flags_all, leds=None)
        for s in ACTIVE_ZONE_SLOTS:
            write_slot(buf, s, mode, colors, sub, flags_child, leds=action.size)
    else:
        buf[1 + SLOT_SELECT_ALL * SLOT_SIZE + 14] &= 0x7F
        flags_zone = pack_flags(speed, brightness, use_palette, direction, global_sync=False)
        write_slot(buf, target_slot, mode, colors, sub, flags_zone, leds=action.size)


def save_preset(buf: bytes | bytearray, path: Path) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    data: Dict[str, Any] = {"zones": {}}
    for slot_idx in (*ACTIVE_ZONE_SLOTS, SLOT_SELECT_ALL):
        off = 1 + slot_idx * SLOT_SIZE
        data["zones"][SLOT_NAMES[slot_idx]] = decode_slot_dict(bytes(buf[off : off + SLOT_SIZE]))
    with open(path, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2)
        f.write("\n")


def apply_preset(buf: bytearray, path: Path) -> None:
    with open(path, "r", encoding="utf-8") as f:
        data = json.load(f)
    zones = data.get("zones", {})
    for zname, cfg in zones.items():
        zkey = parse_zone(zname)
        slot_idx = ZONE_SLOTS[zkey]
        mode = parse_mode(str(cfg["mode"]))
        raw_colors = cfg.get("colors", [])
        colors = [parse_color_token(c) for c in raw_colors] if raw_colors else None
        use_palette = bool(cfg.get("palette", colors is not None))
        speed_raw = str(cfg.get("speed", "medium")).lower()
        speed = {"slow": 0, "medium": 1, "med": 1, "fast": 2}.get(speed_raw, int(speed_raw) if speed_raw.isdigit() else 1)
        brightness = int(cfg.get("brightness", 5))
        direction = parse_direction(str(cfg.get("direction", "right")))
        global_sync = bool(cfg.get("global_sync", slot_idx == SLOT_SELECT_ALL))
        leds = cfg.get("leds", None)
        sub = (len(colors) - 1) if colors else 0x03
        flags = pack_flags(speed, brightness, use_palette, direction, global_sync=global_sync)
        write_slot(buf, slot_idx, mode, colors, sub, flags, leds=leds)


def list_available_profiles(config_dir: Path, bundled_dir: Optional[Path] = BUNDLED_PRESET_DIR) -> Tuple[List[str], List[str]]:
    user_profiles: List[str] = []
    if config_dir.exists():
        user_profiles = sorted(fp.stem for fp in config_dir.glob("*.json"))
    bundled_profiles: List[str] = []
    if bundled_dir and bundled_dir.exists() and bundled_dir.resolve() != config_dir.resolve():
        user_set = set(user_profiles)
        bundled_profiles = sorted(fp.stem for fp in bundled_dir.glob("*.json") if fp.stem not in user_set)
    return user_profiles, bundled_profiles


def resolve_preset_path(name: str, preset_dir: Path, bundled_dir: Optional[Path] = BUNDLED_PRESET_DIR) -> Path:
    direct = Path(name)
    if direct.exists() and direct.is_file():
        return direct
    fname = name if name.endswith(".json") else f"{name}.json"
    candidate = preset_dir / fname
    if candidate.exists():
        return candidate
    if bundled_dir and bundled_dir.exists():
        bundled = bundled_dir / fname
        if bundled.exists():
            return bundled
    user_p, bundled_p = list_available_profiles(preset_dir, bundled_dir)
    all_avail = user_p + bundled_p
    hint = f"Available profiles: {', '.join(all_avail)}" if all_avail else "No profiles saved yet (use -sp <name> to save one)."
    raise FileNotFoundError(
        f"Profile '{name}' not found.\n"
        f"Profiles are saved in: {preset_dir}\n"
        f"{hint}"
    )


HELP_TEXT = """\
jargb {version} - OpenRGB-compatible Linux HID controller for MSI Mystic Light (0db0:0076)

Usage:
  jargb.py [options] (-z ZONE -m MODE [-c RRGGBB,...] [-b 0-100] [-s 0-100|slow|medium|fast])...

OpenRGB-Compatible Options:
  -l,  --list-devices                List detected MSI Mystic Light (0db0:0076) devices
  -ld, --list-detailed               List devices with zones, supported modes, and live state
  -lp, --list-profiles               List saved JSON profiles
  -d,  --device [0-9 | "name"]       Select device by index, name, or serial (default: 0)
  -z,  --zone [0-3 | jargb1-3 | jaf | all | alias]
                                     Select zone by index, header name, or user alias (repeatable)
  -m,  --mode [mode]                 Set hardware mode (off, wave, steady, flame, breathing,
                                     rainbow/color-ring, lightning, meteor, direct)
  -c,  --color [color,... | random]  Set 1-4 RGB colors: hex (FF0000, #FF0000, 0xFF0000, F00),
                                     named (red, green, blue, white, cyan, magenta, yellow,
                                     orange, purple, pink, warmwhite, ...), or 'random'
  -b,  --brightness [0-100]          Brightness percentage mapped to hardware 0..5 (default: 100)
  -s,  --speed [0-100 | slow | medium | fast]
                                     Effect speed mapped to hardware slow/medium/fast
  -sz, --size [0-255]                Set zone LED count / pattern length
  -p,  --profile [name | file]       Load a saved JSON profile (from ~/.config/jargb/ or file)
  -sp, --save-profile [name]         Save current hardware state to ~/.config/jargb/<name>.json
       --config [dir]                Custom profile directory (default: ~/.config/jargb)
  -V,  --version                     Show version information
  -h,  --help                        Show this help message

Hardware-Specific Options:
       --modes                       Show verified firmware mode table (0x00..0x0a)
       --aliases                     List configured zone aliases (~/.config/jargb/zones.conf)
       --alias ZONE=NAME             Set alias for jargb1-3/jaf (empty NAME clears it; repeatable)
       --unset-alias ZONE            Remove alias for a zone
       --direction [right | left]    Animation direction (default: right)
       --rainbow                     Force internal rainbow gradient
       --palette                     Force custom RGB color palette
       --persist                     Save to motherboard flash (default: volatile RAM-only)
       --dry-run                     Preview decoded Report 0x50 without writing
  -q,  --quiet                       Minimal output

Examples:
  jargb.py -ld
  jargb.py -m wave
  jargb.py -z jargb1 -m breathing -c 00aaff -z jargb2 -m wave -z jargb3 -m meteor -c ff00ff
  jargb.py -p three-sets
  jargb.py -p three-sets --persist
"""


@dataclasses.dataclass
class ParsedCLI:
    list_devices: bool = False
    list_detailed: bool = False
    list_profiles: bool = False
    list_aliases: bool = False
    show_modes: bool = False
    show_version: bool = False
    show_help: bool = False
    device: Optional[str] = None
    profile_load: Optional[str] = None
    profile_save: Optional[str] = None
    config_dir: Path = dataclasses.field(default_factory=default_config_dir)
    custom_config: bool = False
    persist: bool = False
    dry_run: bool = False
    quiet: bool = False
    alias_edits: List[Tuple[str, str]] = dataclasses.field(default_factory=list)
    actions: List[ZoneAction] = dataclasses.field(default_factory=list)


def parse_cli(argv: Sequence[str], aliases: Optional[Dict[str, str]] = None) -> ParsedCLI:
    cfg = ParsedCLI()
    if not argv:
        cfg.show_help = True
        return cfg

    current: Optional[ZoneAction] = None
    raw_zones: List[str] = []

    def ensure_action() -> ZoneAction:
        nonlocal current
        if current is None:
            current = ZoneAction(zone="all")
            cfg.actions.append(current)
            raw_zones.append("all")
        return current

    i = 0
    n = len(argv)

    def next_val(flag: str) -> str:
        nonlocal i
        if i + 1 >= n:
            raise ValueError(f"Missing value for {flag}")
        i += 1
        return argv[i]

    while i < n:
        arg = argv[i]
        eq_val: Optional[str] = None
        if arg.startswith("--") and "=" in arg:
            arg, eq_val = arg.split("=", 1)

        def get_val(flag: str) -> str:
            return eq_val if eq_val is not None else next_val(flag)

        if arg in ("-h", "--help"):
            cfg.show_help = True
        elif arg in ("-V", "--version"):
            cfg.show_version = True
        elif arg in ("-l", "--list-devices"):
            cfg.list_devices = True
        elif arg in ("-ld", "--list-detailed"):
            cfg.list_detailed = True
        elif arg in ("-lp", "--list-profiles"):
            cfg.list_profiles = True
        elif arg == "--aliases":
            cfg.list_aliases = True
        elif arg == "--alias":
            raw_val = get_val(arg)
            if "=" not in raw_val:
                raise ValueError(f"--alias expects ZONE=NAME (e.g. --alias jargb1=gpu), got '{raw_val}'")
            z_raw, a_name = raw_val.split("=", 1)
            cfg.alias_edits.append((z_raw, a_name))
        elif arg == "--unset-alias":
            cfg.alias_edits.append((get_val(arg), ""))
        elif arg == "--modes":
            cfg.show_modes = True
        elif arg in ("-d", "--device"):
            cfg.device = get_val(arg)
        elif arg in ("-p", "--profile"):
            cfg.profile_load = get_val(arg)
        elif arg in ("-sp", "--save-profile"):
            cfg.profile_save = get_val(arg)
        elif arg == "--config":
            cfg.config_dir = Path(get_val(arg))
            cfg.custom_config = True
        elif arg == "--persist":
            cfg.persist = True
        elif arg == "--dry-run":
            cfg.dry_run = True
        elif arg in ("-q", "--quiet"):
            cfg.quiet = True
        elif arg in ("-z", "--zone"):
            z_raw = get_val(arg)
            current = ZoneAction(zone=z_raw)
            cfg.actions.append(current)
            raw_zones.append(z_raw)
        elif arg in ("-m", "--mode"):
            ensure_action().mode = parse_mode(get_val(arg))
        elif arg in ("-c", "--color"):
            ensure_action().colors = parse_colors(get_val(arg))
        elif arg in ("-b", "--brightness"):
            ensure_action().brightness = parse_brightness_pct(get_val(arg))
        elif arg in ("-s", "--speed"):
            ensure_action().speed = parse_speed(get_val(arg))
        elif arg in ("-sz", "--size", "--leds"):
            sz = int(get_val(arg))
            if not (0 <= sz <= 255):
                raise ValueError("Size/LED count must be 0..255")
            ensure_action().size = sz
        elif arg == "--direction":
            ensure_action().direction = parse_direction(get_val(arg))
        elif arg == "--rainbow":
            ensure_action().force_rainbow = True
        elif arg == "--palette":
            ensure_action().force_palette = True
        else:
            raise ValueError(f"Unknown argument: {argv[i]}")
        i += 1

    # Resolve zone names (including aliases) once cfg.config_dir is finalized.
    if cfg.actions and not cfg.alias_edits:
        resolved_aliases = aliases if aliases is not None else load_zone_aliases(cfg.config_dir)
        for act, raw_z in zip(cfg.actions, raw_zones):
            act.zone = parse_zone(raw_z, aliases=resolved_aliases)

    return cfg


def print_modes_table() -> None:
    print("MSI Mystic Light (0db0:0076) hardware modes (firmware-verified 0x00..0x0a):")
    for code in sorted(MODE_NAMES):
        aliases = [k for k, v in sorted(MODES.items()) if v == code]
        status = MODE_STATUS.get(code, "")
        print(f"  0x{code:02x} ({code:2d})  {MODE_NAMES[code]:<12}  cli: {', '.join(aliases):<28}  [{status}]")


def main(argv: Optional[Sequence[str]] = None) -> int:
    try:
        cfg = parse_cli(sys.argv[1:] if argv is None else argv)
    except ValueError as e:
        print(f"Error: {e}", file=sys.stderr)
        return 2

    if cfg.show_help:
        print(HELP_TEXT.format(version=__version__))
        return 0
    if cfg.show_version:
        print(f"jargb {__version__} (MSI Mystic Light 0db0:0076 Report 0x50 CLI)")
        return 0
    if cfg.show_modes:
        print_modes_table()
        return 0
    bundled = None if cfg.custom_config else BUNDLED_PRESET_DIR
    try:
        aliases = load_zone_aliases(cfg.config_dir)
    except (OSError, ValueError) as e:
        print(f"Error loading zone aliases: {e}", file=sys.stderr)
        return 1

    if cfg.alias_edits:
        try:
            for z_raw, a_name in cfg.alias_edits:
                z_resolved = parse_zone(z_raw, aliases=aliases)
                set_zone_alias(aliases, z_resolved, a_name)
            saved_path = save_zone_aliases(cfg.config_dir, aliases)
            for act in cfg.actions:
                act.zone = parse_zone(act.zone, aliases=aliases)
        except (ValueError, OSError) as e:
            print(f"Error: {e}", file=sys.stderr)
            return 2
        if not cfg.quiet:
            print(f"Saved zone aliases to {saved_path}")
            summary = format_aliases_summary(aliases)
            print(f"  {summary}" if summary else "  (no aliases configured)")
        if (
            not cfg.list_aliases
            and not cfg.list_profiles
            and not cfg.list_devices
            and not cfg.list_detailed
            and not cfg.profile_load
            and not cfg.profile_save
            and not cfg.actions
        ):
            return 0

    if cfg.list_aliases:
        print(f"Zone aliases ({zone_aliases_path(cfg.config_dir)}):")
        any_alias = False
        for z in PHYSICAL_ZONE_KEYS:
            if aliases.get(z, "").strip():
                print(f"  {z:<6} -> {aliases[z].strip()}")
                any_alias = True
        if not any_alias:
            print("  (none configured — use `--alias jargb1=gpu` to add one)")
        return 0

    if cfg.list_profiles:
        user_p, bundled_p = list_available_profiles(cfg.config_dir, bundled)
        print(f"Profiles directory: {cfg.config_dir}")
        if user_p:
            for name in user_p:
                print(f"  {name}")
        else:
            print("  (none saved yet — use `-sp <name>` to save to ~/.config/jargb/)")
        if bundled_p:
            print(f"Bundled examples ({bundled}):")
            for name in bundled_p:
                print(f"  {name}")
        return 0

    devices = discover()
    if cfg.list_devices:
        for idx, dev in enumerate(devices):
            print(f"{idx}: {dev.name}")
        return 0

    if cfg.list_detailed:
        for idx, dev in enumerate(devices):
            buf = dev.read_report50()
            verified_modes = [
                f"'{MODE_NAMES[c]}'" if " " in MODE_NAMES[c] else MODE_NAMES[c]
                for c in (0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x08, 0x09)
            ]
            print(f"{idx}: {dev.name}")
            print("  Type:           Motherboard")
            print("  Description:    MSI Mystic Light Device (0db0:0076, Report 0x50)")
            print(f"  Location:       HID: {dev.path}")
            print(f"  Serial:         {dev.serial}")
            print(f"  Modes:          {' '.join(verified_modes)}")
            print("  Zones:          'JARGB 1' 'JARGB 2' 'JARGB 3' JAF")
            summary = format_aliases_summary(aliases)
            if summary:
                print(f"  Aliases:        {summary}")
            print("  Current State:")
            for line in format_report(buf, aliases=aliases).splitlines():
                print(f"  {line}")
        return 0

    try:
        dev = select_device(devices, cfg.device)
        buf = dev.read_report50()

        if cfg.profile_save:
            out = cfg.config_dir / (cfg.profile_save if cfg.profile_save.endswith(".json") else f"{cfg.profile_save}.json")
            save_preset(buf, out)
            if not cfg.quiet:
                print(f"Saved profile '{out.stem}' to {out}")
            if not cfg.profile_load and not cfg.actions:
                return 0

        changed = False
        if cfg.profile_load:
            p = resolve_preset_path(cfg.profile_load, cfg.config_dir, bundled)
            apply_preset(buf, p)
            changed = True

        for action in cfg.actions:
            apply_zone_action(buf, action)
            changed = True
    except (FileNotFoundError, RuntimeError, ValueError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    if not changed:
        print(format_report(buf, aliases=aliases))
        return 0

    buf[289] = 0x01 if cfg.persist else 0x00
    if not cfg.quiet:
        print(f"Device: {dev.path} ({dev.name})")
        print(format_report(buf, aliases=aliases))
    if cfg.dry_run:
        if not cfg.quiet:
            print("[dry-run] Not writing to device.")
        return 0

    written = dev.write_report50(buf)
    if not cfg.quiet:
        print(f"Wrote {written} bytes (persist={cfg.persist}).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
