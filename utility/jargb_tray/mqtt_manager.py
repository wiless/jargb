"""MQTT / Home Assistant bridge configuration persistence and QProcess lifecycle."""

from __future__ import annotations

import os
import shutil
from dataclasses import dataclass
from pathlib import Path
from typing import Dict, List, Optional

from PySide6.QtCore import QObject, QProcess, QProcessEnvironment, Signal, Slot

from .cli_runner import REPO_ROOT, get_config_dir, resolve_jargb_command

# Stored with .env extension (and 0600 perms) so `jargb -lp` (*.json) ignores it
# and `mqtt-jargb -env-file` can load it directly without exposing passwords in argv.
MQTT_ENV_FILENAME = "mqtt.env"


@dataclass
class MqttConfig:
    """Configuration for the Home Assistant `mqtt-jargb` bridge."""

    broker: str = "tcp://localhost:1883"
    username: str = ""
    password: str = ""
    base_topic: str = "jargb"
    discovery_prefix: str = "homeassistant"
    device_name: str = ""
    include_all: bool = True
    poll_interval: str = "30s"
    persist: bool = False
    autostart: bool = False
    binary_path: str = ""


def _parse_env_value(raw: str) -> str:
    raw = raw.strip()
    if not raw:
        return ""
    if len(raw) >= 2 and raw[0] == '"' and raw[-1] == '"':
        inner = raw[1:-1]
        return (
            inner.replace(r"\\", "\\")
            .replace(r'\"', '"')
            .replace(r"\n", "\n")
            .replace(r"\r", "\r")
            .replace(r"\t", "\t")
        )
    if len(raw) >= 2 and raw[0] == "'" and raw[-1] == "'":
        return raw[1:-1]
    return raw


def _format_env_value(value: str) -> str:
    if value == "":
        return ""
    if any(ch in value for ch in (' ', '\t', '\r', '\n', '#', '"', "'", '\\', '$')):
        escaped = (
            value.replace("\\", r"\\")
            .replace('"', r'\"')
            .replace("\n", r"\n")
            .replace("\r", r"\r")
            .replace("\t", r"\t")
        )
        return f'"{escaped}"'
    return value


def _parse_bool(raw: str, default: bool) -> bool:
    key = raw.strip().lower()
    if key in ("1", "true", "yes", "on"):
        return True
    if key in ("0", "false", "no", "off"):
        return False
    return default


def mqtt_env_path(config_dir: Optional[Path] = None) -> Path:
    cfg_dir = config_dir if config_dir is not None else get_config_dir()
    return cfg_dir / MQTT_ENV_FILENAME


def load_mqtt_config(config_dir: Optional[Path] = None) -> MqttConfig:
    """Load MQTT bridge settings from `<config_dir>/mqtt.env`."""
    path = mqtt_env_path(config_dir)
    cfg = MqttConfig()
    if not path.is_file():
        return cfg

    values: Dict[str, str] = {}
    try:
        for line in path.read_text(encoding="utf-8").splitlines():
            stripped = line.strip()
            if not stripped or stripped.startswith("#"):
                continue
            if stripped.startswith("export "):
                stripped = stripped[len("export "):].strip()
            if "=" not in stripped:
                continue
            key, val = stripped.split("=", 1)
            values[key.strip()] = _parse_env_value(val)
    except OSError:
        return cfg

    if values.get("MQTT_BROKER"):
        cfg.broker = values["MQTT_BROKER"]
    cfg.username = values.get("MQTT_USERNAME", cfg.username)
    cfg.password = values.get("MQTT_PASSWORD", cfg.password)
    if values.get("MQTT_BASE_TOPIC"):
        cfg.base_topic = values["MQTT_BASE_TOPIC"]
    if values.get("MQTT_DISCOVERY_PREFIX"):
        cfg.discovery_prefix = values["MQTT_DISCOVERY_PREFIX"]
    cfg.device_name = values.get("MQTT_DEVICE_NAME", cfg.device_name)
    cfg.include_all = _parse_bool(values.get("JARGB_INCLUDE_ALL", ""), cfg.include_all)
    if values.get("JARGB_POLL_INTERVAL"):
        cfg.poll_interval = values["JARGB_POLL_INTERVAL"]
    cfg.persist = _parse_bool(values.get("JARGB_PERSIST", ""), cfg.persist)
    cfg.autostart = _parse_bool(values.get("MQTT_AUTOSTART", ""), cfg.autostart)
    cfg.binary_path = values.get("MQTT_JARGB_BIN", cfg.binary_path)
    return cfg


def save_mqtt_config(cfg: MqttConfig, config_dir: Optional[Path] = None) -> Path:
    """
    Save MQTT bridge settings to `<config_dir>/mqtt.env` with owner-only (0600)
    permissions so credentials are protected on disk.
    """
    cfg_dir = config_dir if config_dir is not None else get_config_dir()
    cfg_dir.mkdir(parents=True, exist_ok=True)
    path = cfg_dir / MQTT_ENV_FILENAME

    entries = [
        ("MQTT_BROKER", cfg.broker.strip() or "tcp://localhost:1883"),
        ("MQTT_USERNAME", cfg.username.strip()),
        ("MQTT_PASSWORD", cfg.password),
        ("MQTT_DISCOVERY_PREFIX", cfg.discovery_prefix.strip() or "homeassistant"),
        ("MQTT_BASE_TOPIC", cfg.base_topic.strip() or "jargb"),
        ("MQTT_DEVICE_NAME", cfg.device_name.strip()),
        ("JARGB_INCLUDE_ALL", "true" if cfg.include_all else "false"),
        ("JARGB_POLL_INTERVAL", cfg.poll_interval.strip() or "30s"),
        ("JARGB_PERSIST", "true" if cfg.persist else "false"),
        ("MQTT_AUTOSTART", "true" if cfg.autostart else "false"),
        ("MQTT_JARGB_BIN", cfg.binary_path.strip()),
    ]

    lines = [
        "# jargb Home Assistant MQTT bridge configuration (managed by kde_tray_app)",
        "# Can also be passed directly to: mqtt-jargb -env-file ~/.config/jargb/mqtt.env",
        "",
    ]
    for key, val in entries:
        lines.append(f"{key}={_format_env_value(val)}")
    content = "\n".join(lines) + "\n"

    fd = os.open(str(path), os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    try:
        os.write(fd, content.encode("utf-8"))
    finally:
        os.close(fd)
    try:
        os.chmod(path, 0o600)
    except OSError:
        pass
    return path


def resolve_mqtt_binary(
    explicit_binary: Optional[str] = None,
    repo_root: Path = REPO_ROOT,
) -> str:
    """
    Locate the compiled `mqtt-jargb` binary.

    Search order:
      1. Explicit binary path
      2. MQTT_JARGB_BIN environment variable
      3. <repo>/bin/mqtt-jargb
      4. <repo>/go/bin/mqtt-jargb
      5. <repo>/go/cmd/mqtt-jargb/mqtt-jargb
      6. `mqtt-jargb` in PATH
    """
    candidates: List[Path] = []
    if explicit_binary:
        candidates.append(Path(explicit_binary).expanduser())

    env_bin = os.environ.get("MQTT_JARGB_BIN", "").strip()
    if env_bin:
        candidates.append(Path(env_bin).expanduser())

    candidates.extend(
        [
            repo_root / "bin" / "mqtt-jargb",
            repo_root / "go" / "bin" / "mqtt-jargb",
            repo_root / "go" / "cmd" / "mqtt-jargb" / "mqtt-jargb",
        ]
    )

    for candidate in candidates:
        if candidate.is_file() and os.access(candidate, os.X_OK):
            return str(candidate)

    which_bin = shutil.which("mqtt-jargb")
    if which_bin:
        return which_bin

    raise FileNotFoundError(
        "Could not locate the `mqtt-jargb` binary. "
        "Build it with `cd go && go build -o ../bin/mqtt-jargb ./cmd/mqtt-jargb`."
    )


class MqttBridgeManager(QObject):
    """Manages launching, monitoring, and stopping the `mqtt-jargb` child process."""

    status_changed = Signal(str, bool)
    log_received = Signal(str)

    def __init__(
        self,
        parent: Optional[QObject] = None,
        *,
        config_dir: Optional[Path] = None,
        explicit_jargb_binary: Optional[str] = None,
        repo_root: Path = REPO_ROOT,
    ):
        super().__init__(parent)
        self.config_dir = config_dir if config_dir is not None else get_config_dir()
        self.explicit_jargb_binary = explicit_jargb_binary
        self.repo_root = repo_root

        self._process = QProcess(self)
        self._process.setProcessChannelMode(QProcess.ProcessChannelMode.MergedChannels)
        self._process.started.connect(self._on_started)
        self._process.finished.connect(self._on_finished)
        self._process.errorOccurred.connect(self._on_error)
        self._process.readyReadStandardOutput.connect(self._on_output)

        self._status_text = "Stopped"

    @property
    def status_text(self) -> str:
        return self._status_text

    def is_running(self) -> bool:
        return self._process.state() != QProcess.ProcessState.NotRunning

    def start(self, cfg: MqttConfig) -> bool:
        """Persist `cfg` to `mqtt.env` and start `mqtt-jargb`."""
        if self.is_running():
            self.stop()

        env_file = save_mqtt_config(cfg, self.config_dir)

        try:
            mqtt_bin = resolve_mqtt_binary(cfg.binary_path or None, repo_root=self.repo_root)
        except FileNotFoundError as exc:
            self._set_status(f"Error: {exc}", False)
            self.log_received.emit(str(exc))
            return False

        # Ensure mqtt-jargb finds the compiled jargb binary automatically
        env = QProcessEnvironment.systemEnvironment()
        try:
            jargb_cmd = resolve_jargb_command(self.explicit_jargb_binary, repo_root=self.repo_root)
            if len(jargb_cmd) == 1:
                env.insert("JARGB_BIN", jargb_cmd[0])
        except FileNotFoundError:
            pass
        # Clear any inherited MQTT_* vars so mqtt.env values always take effect cleanly
        for key in (
            "MQTT_BROKER",
            "MQTT_USERNAME",
            "MQTT_PASSWORD",
            "MQTT_DISCOVERY_PREFIX",
            "MQTT_BASE_TOPIC",
            "MQTT_DEVICE_NAME",
            "JARGB_INCLUDE_ALL",
            "JARGB_POLL_INTERVAL",
            "JARGB_PERSIST",
        ):
            env.remove(key)

        self._process.setProcessEnvironment(env)
        self._set_status("Starting...", False)
        self.log_received.emit(f"Launching: {mqtt_bin} -env-file {env_file}")
        self._process.start(mqtt_bin, ["-env-file", str(env_file)])
        return True

    def stop(self) -> None:
        """Gracefully terminate `mqtt-jargb` (so it publishes LWT/offline cleanly)."""
        if not self.is_running():
            return
        self._process.terminate()
        if not self._process.waitForFinished(3000):
            self._process.kill()
            self._process.waitForFinished(1000)
        self._set_status("Stopped", False)

    def _set_status(self, text: str, running: bool) -> None:
        self._status_text = text
        self.status_changed.emit(text, running)

    @Slot()
    def _on_started(self) -> None:
        pid = self._process.processId()
        self._set_status(f"Running (PID {pid})", True)

    @Slot(int, QProcess.ExitStatus)
    def _on_finished(self, exit_code: int, _exit_status: QProcess.ExitStatus) -> None:
        if exit_code == 0:
            self._set_status("Stopped", False)
        else:
            self._set_status(f"Exited (code {exit_code})", False)

    @Slot(QProcess.ProcessError)
    def _on_error(self, error: QProcess.ProcessError) -> None:
        if error == QProcess.ProcessError.Crashed and not self.is_running():
            return
        msg = self._process.errorString()
        self._set_status(f"Error: {msg}", False)
        self.log_received.emit(f"Process error: {msg}")

    @Slot()
    def _on_output(self) -> None:
        raw = bytes(self._process.readAllStandardOutput()).decode("utf-8", errors="replace")
        if raw:
            self.log_received.emit(raw.rstrip("\n"))
