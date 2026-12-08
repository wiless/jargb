"""CLI binary discovery, argument builders, profile discovery, and subprocess execution."""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path
from typing import List, Optional, Sequence, Tuple

REPO_ROOT = Path(__file__).resolve().parent.parent.parent
BUNDLED_PRESET_DIR = REPO_ROOT / "presets"

MODES: List[Tuple[str, str]] = [
    ("off", "Off"),
    ("wave", "Wave"),
    ("steady", "Steady"),
    ("flame", "Flame"),
    ("breathing", "Breathing"),
    ("rainbow", "Color Ring / Rainbow"),
    ("lightning", "Lightning"),
    ("meteor", "Meteor"),
]

RAINBOW_DEFAULT_MODES = {"wave", "flame", "rainbow"}

ZONES: List[Tuple[str, str]] = [
    ("all", "All Zones"),
    ("jargb1", "JARGB 1"),
    ("jargb2", "JARGB 2"),
    ("jargb3", "JARGB 3"),
    ("jaf", "JAF"),
]

INDIVIDUAL_ZONES: Tuple[str, ...] = ("jargb1", "jargb2", "jargb3", "jaf")

SPEEDS: List[Tuple[str, str]] = [
    ("slow", "Slow"),
    ("medium", "Medium"),
    ("fast", "Fast"),
]

DIRECTIONS: List[Tuple[str, str]] = [
    ("right", "Right"),
    ("left", "Left"),
]

QUICK_COLORS: List[Tuple[str, str]] = [
    ("Red", "#ff0000"),
    ("Orange", "#ff6600"),
    ("Yellow", "#ffff00"),
    ("Green", "#00ff00"),
    ("Cyan", "#00ffff"),
    ("Sky", "#00aaff"),
    ("Blue", "#0000ff"),
    ("Purple", "#8000ff"),
    ("Magenta", "#ff00ff"),
    ("White", "#ffffff"),
]


def get_config_dir() -> Path:
    """Return the jargb user configuration/profiles directory."""
    xdg = os.environ.get("XDG_CONFIG_HOME", "").strip()
    base = Path(xdg) if xdg else (Path.home() / ".config")
    return base / "jargb"


def resolve_jargb_command(
    explicit_binary: Optional[str] = None,
    repo_root: Path = REPO_ROOT,
) -> List[str]:
    """
    Locate the `jargb` executable command prefix.

    Search order:
      1. Explicit binary path argument
      2. JARGB_BIN environment variable
      3. <repo>/bin/jargb
      4. <repo>/go/bin/jargb
      5. <repo>/go/cmd/jargb/jargb
      6. `jargb` found in PATH
      7. Fallback to `[sys.executable, "<repo>/python/jargb.py"]`
    """
    candidates: List[Path] = []
    if explicit_binary:
        candidates.append(Path(explicit_binary).expanduser())

    env_bin = os.environ.get("JARGB_BIN", "").strip()
    if env_bin:
        candidates.append(Path(env_bin).expanduser())

    candidates.extend(
        [
            repo_root / "bin" / "jargb",
            repo_root / "go" / "bin" / "jargb",
            repo_root / "go" / "cmd" / "jargb" / "jargb",
        ]
    )

    for candidate in candidates:
        if candidate.is_file() and os.access(candidate, os.X_OK):
            return [str(candidate)]

    which_bin = shutil.which("jargb")
    if which_bin:
        return [which_bin]

    py_cli = repo_root / "python" / "jargb.py"
    if py_cli.is_file():
        return [sys.executable, str(py_cli)]

    raise FileNotFoundError(
        "Could not locate the jargb binary or python/jargb.py. "
        "Build with `cd go && go build -o ../bin/jargb ./cmd/jargb` or set JARGB_BIN."
    )


def list_profiles(
    config_dir: Optional[Path] = None,
    bundled_dir: Optional[Path] = BUNDLED_PRESET_DIR,
) -> Tuple[List[str], List[str]]:
    """Return sorted (user_profiles, bundled_profiles) profile names."""
    cfg_dir = config_dir if config_dir is not None else get_config_dir()
    user_profiles: List[str] = []
    if cfg_dir.is_dir():
        user_profiles = sorted(p.stem for p in cfg_dir.glob("*.json") if p.is_file())

    bundled_profiles: List[str] = []
    if bundled_dir and bundled_dir.is_dir():
        try:
            same_dir = bundled_dir.resolve() == cfg_dir.resolve()
        except OSError:
            same_dir = False
        if not same_dir:
            seen = set(user_profiles)
            bundled_profiles = sorted(
                p.stem for p in bundled_dir.glob("*.json") if p.is_file() and p.stem not in seen
            )
    return user_profiles, bundled_profiles


def normalize_color_spec(color_spec: str) -> str:
    """Normalize a single or comma-separated color string for jargb `-c`."""
    parts = [part.strip().lstrip("#") for part in color_spec.split(",") if part.strip()]
    return ",".join(parts)


def build_apply_args(
    *,
    zone: str = "all",
    mode: str = "wave",
    colors: Optional[str] = None,
    use_rainbow: bool = False,
    brightness: int = 100,
    speed: str = "medium",
    direction: str = "right",
    persist: bool = False,
    dry_run: bool = False,
) -> List[str]:
    """Build valid jargb CLI arguments (volatile RAM-only by default)."""
    args: List[str] = ["-z", zone, "-m", mode]

    if mode != "off":
        clamped_brightness = max(0, min(100, int(brightness)))
        args.extend(["-b", str(clamped_brightness), "-s", speed, "--direction", direction])
        if use_rainbow:
            args.append("--rainbow")
        else:
            normalized = normalize_color_spec(colors or "")
            if normalized:
                args.extend(["-c", normalized, "--palette"])

    if persist:
        args.append("--persist")
    if dry_run:
        args.append("--dry-run")

    return args


def build_profile_args(
    profile_name: str,
    *,
    persist: bool = False,
    dry_run: bool = False,
) -> List[str]:
    """Build CLI arguments for loading a profile."""
    args = ["-p", profile_name]
    if persist:
        args.append("--persist")
    if dry_run:
        args.append("--dry-run")
    return args


def build_save_profile_args(profile_name: str) -> List[str]:
    """Build CLI arguments for saving the current hardware state as a profile."""
    return ["-sp", profile_name]


def build_live_adjust_args(
    *,
    zone: str = "all",
    brightness: Optional[int] = None,
    speed: Optional[str] = None,
    direction: Optional[str] = None,
    persist: bool = False,
    dry_run: bool = False,
) -> List[str]:
    """
    Build CLI args to adjust brightness, speed, and/or direction in the current
    hardware mode without changing mode or colors.

    When `zone == "all"`, chains all individual zones in one atomic write so
    multi-zone profiles preserve their independent modes and colors.
    """
    delta: List[str] = []
    if brightness is not None:
        clamped = max(0, min(100, int(brightness)))
        delta.extend(["-b", str(clamped)])
    if speed is not None:
        delta.extend(["-s", speed])
    if direction is not None:
        delta.extend(["--direction", direction])

    if not delta:
        raise ValueError("At least one of brightness, speed, or direction must be provided")

    zones = INDIVIDUAL_ZONES if zone == "all" else (zone,)
    args: List[str] = []
    for z in zones:
        args.extend(["-z", z, *delta])

    if persist:
        args.append("--persist")
    if dry_run:
        args.append("--dry-run")

    return args


@dataclass
class CommandResult:
    ok: bool
    returncode: int
    stdout: str
    stderr: str
    command: List[str]

    @property
    def summary(self) -> str:
        text = self.stderr.strip() or self.stdout.strip()
        if not text:
            return "OK" if self.ok else f"Command failed (exit code {self.returncode})"
        return text.splitlines()[-1]


def run_jargb_command(
    args: Sequence[str],
    *,
    explicit_binary: Optional[str] = None,
    timeout: float = 5.0,
    description: str = "",
) -> CommandResult:
    """Execute the resolved jargb CLI with `args` and return a structured CommandResult."""
    try:
        cmd_prefix = resolve_jargb_command(explicit_binary)
    except FileNotFoundError as exc:
        return CommandResult(
            ok=False,
            returncode=127,
            stdout="",
            stderr=str(exc),
            command=list(args),
        )

    full_command = cmd_prefix + list(args)
    try:
        proc = subprocess.run(
            full_command,
            capture_output=True,
            text=True,
            check=False,
            timeout=timeout,
        )
        return CommandResult(
            ok=(proc.returncode == 0),
            returncode=proc.returncode,
            stdout=proc.stdout,
            stderr=proc.stderr,
            command=full_command,
        )
    except subprocess.TimeoutExpired:
        return CommandResult(
            ok=False,
            returncode=124,
            stdout="",
            stderr=f"Command timed out after {timeout:.1f}s ({description})",
            command=full_command,
        )
    except OSError as exc:
        return CommandResult(
            ok=False,
            returncode=1,
            stdout="",
            stderr=f"Failed to launch {' '.join(full_command)}: {exc}",
            command=full_command,
        )
