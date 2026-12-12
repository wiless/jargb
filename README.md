# jargb — Native Hardware RGB Controller for MSI `0db0:0076` (800-Series / JARGB_V2)

Zero-dependency **Python** and **Go** tools, a reusable **Go library**, a **Home Assistant MQTT bridge**, and a **KDE Plasma system tray utility** for controlling native MCU hardware lighting effects on MSI 800-series motherboards with the **`0db0:0076`** USB HID Mystic Light controller (tested live on **MSI B850M GAMING PLUS WIFI6E (`MS-7E81`)** on Linux).

Both CLIs support **OpenRGB-compatible flags** (`-l`, `-ld`, `-lp`, `-d`, `-z`, `-m`, `-c`, `-b`, `-s`, `-sz`, `-p`, `-sp`), repeatable per-zone blocks in a single command, portable JSON profiles, and **volatile RAM-only writes by default** (`--persist` is opt-in).

<p align="center">
  <img src="assets/HyteY50_MSIB850M.jpg" alt="HYTE Y50 with MSI B850M GAMING PLUS WIFI6E running independent per-header jargb lighting" width="520" />
  <br />
  <sub>HYTE Y50 build with MSI B850M GAMING PLUS WIFI6E (<code>MS-7E81</code>) running independent per-header native MCU effects via <code>jargb</code>.</sub>
</p>

## Why This Exists (OpenRGB Notes)

* **OpenRGB detector quirk:** MSI 800-series boards expose USB VID:PID **`0db0:0076`** (with the board code such as `7E81...` in the USB serial string), not legacy `1462:7E81`. In OpenRGB's *Supported Devices*, the detector that actually matches `0db0:0076` is **`MSI Mystic Light X870`** (not `MSI Mystic Light MS_7E81` or `MSI Mystic Light Common`).
* **Missing hardware modes in OpenRGB:** OpenRGB's `MSIMotherboard761Controller` currently exposes only **`Direct` (`0x09`)** mode. Starting OpenRGB switches Feature Report `0x50` into `0x09` (RAM-only), making it impossible to return to built-in MCU animations without rebooting.
* **`jargb`** writes Feature Report `0x50` (290 bytes) directly over `/dev/hidraw*`, restoring independent per-header hardware animations with **no background daemon** and **zero CPU overhead**.
* For the full reverse-engineering writeup (why OpenRGB misses hardware modes, Feature Report `0x50` bitfield decoding, firmware mode probing, and upstream notes), see **[RESEARCH.md](RESEARCH.md)**.

## Repository Layout

```text
.
├── LICENSE                     # MIT License
├── README.md
├── RESEARCH.md                 # Reverse-engineering notes & OpenRGB analysis
├── presets/
│   ├── chase-blue.json         # Example blue meteor profile
│   ├── chase-cyan.json         # Example cyan meteor profile
│   └── three-sets.json         # Example portable 3-header profile
├── python/
│   ├── jargb.py                # Standalone OpenRGB-compatible Python 3 CLI & module
│   └── test_jargb.py           # Unit tests
├── go/
│   ├── README.md               # Go library, CLI, and MQTT bridge documentation
│   ├── go.mod
│   ├── pkg/mysticlight/        # Reusable zero-dependency Go library + GoDoc & tests
│   ├── cmd/jargb/              # OpenRGB-compatible Go CLI
│   └── cmd/mqtt-jargb/         # Home Assistant MQTT Discovery bridge
└── utility/
    ├── README.md               # KDE tray utility documentation & binary dependencies
    ├── kde_tray_app.py         # KDE Plasma system tray launcher (PySide6)
    ├── jargb_tray/             # Modular tray UI, D-Bus/DRM state automation & runner
    └── tests/                  # Headless unit tests
```

*(Local exploration scripts and raw `.bin` captures belong in `debug/`, which is excluded via `.gitignore`.)*

## Verified Header Mapping (`MS-7E81`)

| CLI Zone (`-z`) | Slot | Hardware Header | Default Size (`-sz`) |
|---|---|---|---|
| `0` / `jargb1` | `slot0` | `JARGB_V2_1` | `8` |
| `1` / `jargb2` | `slot1` | `JARGB_V2_2` | `8` |
| `2` / `jargb3` | `slot2` | `JARGB_V2_3` | `8` |
| `3` / `jaf` | `slot3` | `JAF_1` (7-pin EZ Conn hybrid fan + ARGB) | `1` |
| `all` | `slot17` + `0`–`3` | All headers together | — |

## Verified Firmware Modes (`MS-7E81`, Report `0x50`)

The MCU firmware accepts only `0x00`–`0x0A` (any mode `>= 0x0B` is clamped back to `0x00`).

| ID | CLI Mode (`-m`) | Status on `MS-7E81` |
|---|---|---|
| `0x00` | `off` | **Verified** — LEDs off |
| `0x01` | `wave` | **Verified** — flowing rainbow / palette wave |
| `0x02` | `steady`, `static` | **Verified** — solid static color |
| `0x03` | `flame` | **Verified** — flickering flame animation |
| `0x04` | `breathing`, `breath` | **Verified** — smooth breathing pulse |
| `0x05` | `color-ring`, `rainbow` | **Verified** — swirling rainbow / color ring |
| `0x06` | `lightning` | **Verified** — colored base with white lightning strikes |
| `0x07` | `recreation` | Inactive on Report `0x50` (LEDs stay off) |
| `0x08` | `meteor` | **Verified** — shooting meteor / circular streak |
| `0x09` | `direct`, `advanced` | Direct per-LED streaming (`0x51` / `0xB0`–`0xB3`, used by OpenRGB) |
| `0x0A` | `godlike` | Inactive on Report `0x50` (LEDs stay off) |

## Python CLI Usage

Requires Python 3.9+ (standard library only, no `pip install` needed).

```bash
# Scan & inspect devices
./python/jargb.py -l
./python/jargb.py -ld
./python/jargb.py --modes

# Set all headers together (volatile RAM-only by default)
./python/jargb.py -m wave
./python/jargb.py -m breathing -c 00aaff -s 50 -b 100
./python/jargb.py -m lightning -c 00ccff
./python/jargb.py -m off

# Configure multiple headers independently in ONE atomic write
./python/jargb.py \
  -z jargb1 -m breathing -c 00aaff \
  -z jargb2 -m wave \
  -z jargb3 -m meteor -c ff00ff

# OpenRGB numeric zones, named/0x colors, comma-separated palettes, and zone size (-sz)
./python/jargb.py -z 0 -m steady -c red -z 1 -c 0x00ff00 -z 2 -m meteor -c magenta,cyan -sz 24

# Friendly zone aliases (shared via ~/.config/jargb/zones.conf across Go, Python, MQTT & KDE tray)
./python/jargb.py --alias jargb1="GPU Bar" --alias jargb2="Side Fans"
./python/jargb.py --aliases
./python/jargb.py -z gpu-bar -m breathing -c 00aaff -z side-fans -m wave
./python/jargb.py --unset-alias jargb2

# Profiles (saved in ~/.config/jargb/, with bundled examples in ./presets/)
./python/jargb.py -lp
./python/jargb.py -sp my-setup
./python/jargb.py -p my-setup
./python/jargb.py -p three-sets
./python/jargb.py -p three-sets --persist   # save to flash across reboots

# Run Python unit tests
python3 -m unittest discover -s python -v
```

## Go Package, CLI & Home Assistant MQTT Bridge

Requires Go 1.25+ (`pkg/mysticlight` and `cmd/jargb` have zero external dependencies and no cgo). See [go/README.md](go/README.md) for full Go package documentation, `pkg.go.dev` / `go doc` details, and `mqtt-jargb` Home Assistant MQTT Discovery setup.

### Build & Run Go CLI

```bash
cd go
go test -v ./...
go build -o ../bin/jargb ./cmd/jargb
go build -o ../bin/mqtt-jargb ./cmd/mqtt-jargb

../bin/jargb -ld
../bin/jargb -z jargb1 -m breathing -c 00aaff -z jargb2 -m wave -z jargb3 -m meteor -c ff00ff
../bin/jargb -p three-sets
```

### Use as a Go Library

```go
package main

import (
	"log"

	"github.com/wiless/jargb/go/pkg/mysticlight"
)

func main() {
	devices, err := mysticlight.Discover()
	if err != nil {
		log.Fatal(err)
	}
	info, err := mysticlight.SelectDevice(devices, "")
	if err != nil {
		log.Fatal(err)
	}
	dev, err := mysticlight.Open(info)
	if err != nil {
		log.Fatal(err)
	}
	defer dev.Close()

	rep, err := dev.ReadReport50()
	if err != nil {
		log.Fatal(err)
	}

	mode := mysticlight.ModeBreathing
	if err := rep.ApplyZone(mysticlight.ZoneOptions{
		Zone:   mysticlight.ZoneJARGB1,
		Mode:   &mode,
		Colors: []mysticlight.RGB{{R: 0x00, G: 0xAA, B: 0xFF}},
	}); err != nil {
		log.Fatal(err)
	}

	rep.SetPersist(false) // volatile RAM-only; set true to write NVRAM/flash
	if _, err := dev.WriteReport50(rep); err != nil {
		log.Fatal(err)
	}
}
```

## KDE Plasma System Tray Utility

A PySide6 KDE system tray controller with live brightness/speed/direction adjustments and automatic profile switching for **Monitor Display OFF**, **Screen Locked**, **Music Playing**, and **Screen Unlocked** lives in `utility/`. See [utility/README.md](utility/README.md) for dependencies and setup.

```bash
./utility/kde_tray_app.py
```

| Lighting & Profiles | State Automation | Home Assistant MQTT |
|---|---|---|
| ![Lighting & Profiles](assets/tray-lighting.png) | ![State Automation](assets/tray-automation.png) | ![Home Assistant MQTT](assets/tray-mqtt.png) |

## Protocol Summary (`0db0:0076`)

* **Feature Report `0x50` (290 bytes):**
  * `byte[0]` = `0x50` (Report ID)
  * `byte[1..288]` = 18 slots × 16 bytes (`slot0`–`slot3` = physical headers, `slot17` = global `SelectAll`)
  * `byte[289]` = Persist flag (`0x00` = volatile RAM-only, `0x01` = persist to NVRAM/flash)
* **16-Byte Slot Structure:**
  * `+0`: Mode (`0x00`–`0x0A`)
  * `+1..+12`: 4 × RGB triplets (Color 1..Color 4)
  * `+13`: Active palette color count − 1 (MCU clamps to `0`–`3`)
  * `+14`: Packed flags: `(global_sync << 7) | (direction << 6) | (use_palette << 5) | (brightness << 2) | speed`
  * `+15`: LED count / pattern length (`0`–`255`)
* **Other Feature Reports exposed by `0db0:0076`:**
  * `0x90`–`0x93` (302 bytes × 4): `JARGB_V2` Gen2 per-subdevice tables (15 × 20-byte records per header)
  * `0x51` (727 bytes) & `0xB0`–`0xB3` (761 bytes × 4): Direct mode per-LED RGB frames
  * `0xF0` (64 bytes): Controller metadata / status

## Linux Permissions (udev)

If `/dev/hidraw*` is not writable by your user (for example, if OpenRGB's udev rules are not installed), create `/etc/udev/rules.d/99-msi-mystic-light.rules`:

```udev
SUBSYSTEM=="hidraw", ATTRS{idVendor}=="0db0", ATTRS{idProduct}=="0076", MODE="0660", TAG+="uaccess"
```

Then reload: `sudo udevadm control --reload-rules && sudo udevadm trigger`.

## License

MIT — see [LICENSE](LICENSE).
