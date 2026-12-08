# jargb KDE System Tray Utility

A PySide6 (Qt6) system tray utility for KDE Plasma (Wayland & X11) to control MSI Mystic Light (`0db0:0076`) lighting and automatically switch profiles based on desktop state.

## Screenshots

| Lighting & Profiles | State Automation | Home Assistant MQTT |
|---|---|---|
| ![Lighting & Profiles](../assets/tray-lighting.png) | ![State Automation](../assets/tray-automation.png) | ![Home Assistant MQTT](../assets/tray-mqtt.png) |

## Dependencies

### 1. `jargb` Binary (Primary Backend)

This utility is a GUI wrapper that executes the compiled Go **`jargb`** CLI binary to read and write hardware lighting state. It does **not** import `python/jargb.py`.

#### Building the `jargb` Binary

From the repository root:

```bash
cd go
go build -o ../bin/jargb ./cmd/jargb
```

#### Binary Discovery Order

At runtime, `jargb_tray` resolves the executable in the following order:

1. Explicit CLI flag: `--binary /path/to/jargb`
2. Environment variable: `JARGB_BIN=/path/to/jargb`
3. `<repo>/bin/jargb`
4. `<repo>/go/bin/jargb`
5. `<repo>/go/cmd/jargb/jargb`
6. `jargb` found in `$PATH`
7. Last-resort fallback: `python3 <repo>/python/jargb.py` (if no compiled binary is present)

### 2. Python & Qt6 Packages

- Python 3.9+
- `PySide6` (Qt6 Widgets & QtDBus)
  - Arch Linux: `sudo pacman -S pyside6`
  - Fedora: `sudo dnf install python3-pyside6`
  - Ubuntu / Debian: `sudo apt install python3-pyside6.qtwidgets python3-pyside6.qtdbus`
  - pip / venv: `pip install -r utility/requirements.txt`

### 3. Linux HID Permissions (`udev`)

The `jargb` binary writes to `/dev/hidraw*`. If you encounter permission errors, install the udev rule described in the root [README.md](../README.md#linux-permissions-udev).

## Running the Utility

```bash
# Start in the KDE system tray
./utility/kde_tray_app.py

# Open the control panel window immediately on launch
./utility/kde_tray_app.py --show

# Specify a custom jargb binary location
./utility/kde_tray_app.py --binary /usr/local/bin/jargb

# Dry-run mode (preview commands without writing to hardware)
./utility/kde_tray_app.py --show --dry-run
```

You can also run it as a module from inside `utility/`:

```bash
cd utility
python3 -m jargb_tray
```

## Features

- **System Tray Controls**:
  - **Left-click**: toggle the Control Panel window
  - **Middle-click**: quick toggle lights off / restore last lighting state
  - **Right-click**: open panel, configure state rules, configure Home Assistant MQTT, pause/resume auto state profiles, start/stop MQTT bridge, quick modes, user & bundled profiles, turn lights off, read hardware state, quit
- **Lighting & Profiles Tab**:
  - Per-zone (`all`, `jargb1`–`jargb3`, `jaf`) or global mode, rainbow/palette selection, color picker + multi-color hex input, live brightness/speed/direction controls (no Apply needed), optional `--persist` (volatile RAM-only by default), and profile load/save.
- **State Automation Tab**:
  - Automatically applies a profile or turns lights off based on desktop state, in priority order:
    1. **Monitor Display OFF** — detected via Linux kernel DRM sysfs (`/sys/class/drm/card*-*/{status,dpms,enabled}`)
    2. **Screen Locked** — detected via KDE/freedesktop D-Bus (`org.freedesktop.ScreenSaver`)
    3. **Music Playing** — detected via MPRIS2 D-Bus (`org.mpris.MediaPlayer2.*`)
    4. **Screen Unlocked** — default active desktop state
  - Settings are persisted in `~/.config/jargb/tray_settings.conf` (keeping `~/.config/jargb/*.json` clean for lighting profiles).
- **Home Assistant MQTT Tab**:
  - Configure MQTT broker URL, username, password (masked), base topic, Home Assistant discovery prefix, optional device name, poll interval, and auto-start on launch.
  - Start, restart, and stop the `mqtt-jargb` Go bridge directly from the tray UI with live status and bridge log streaming.
  - Saves settings to `~/.config/jargb/mqtt.env` with owner-only (`0600`) permissions (passed via `-env-file` so passwords are never exposed in process arguments). Build `mqtt-jargb` with `cd go && go build -o ../bin/mqtt-jargb ./cmd/mqtt-jargb`.

## KDE Plasma Autostart (Optional)

To launch automatically when logging into KDE Plasma, create `~/.config/autostart/jargb-tray.desktop`:

```ini
[Desktop Entry]
Type=Application
Name=jargb Lighting Controller
Comment=System tray controller for MSI Mystic Light (0db0:0076)
Exec=/path/to/jargb/utility/kde_tray_app.py
Icon=preferences-desktop-color
Terminal=false
X-KDE-autostart-after=panel
```

*(Update `Exec=` to the absolute path of `utility/kde_tray_app.py` on your machine.)*

## Package Layout

```text
utility/
├── README.md
├── requirements.txt          # Python dependency (PySide6)
├── kde_tray_app.py           # Executable entrypoint
├── jargb_tray/
│   ├── cli_runner.py         # Binary discovery, CLI args, profile listing
│   ├── settings.py           # Persistent automation rules & priority resolution
│   ├── state_monitor.py      # KDE ScreenSaver, MPRIS2 D-Bus & DRM DPMS monitor
│   ├── icon.py               # Tray icon loader & RGB ring fallback renderer
│   ├── mqtt_manager.py       # Home Assistant mqtt-jargb config & process manager
│   ├── control_panel.py      # Qt6 Control Panel window
│   └── tray_app.py           # SystemTrayApp controller & CLI main()
└── tests/
    └── test_kde_tray_app.py  # Headless unit tests
```

## Running Unit Tests

```bash
python3 -m unittest discover -s utility/tests -v
```
