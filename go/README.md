# jargb Go Module (`github.com/wiless/jargb/go`)

This directory contains the Go library and binaries for MSI 800-series Mystic Light (`0db0:0076`) controllers on Linux:

- **`pkg/mysticlight`** — Zero-dependency Linux USB HID (`/dev/hidraw*`) library and Feature Report `0x50` protocol codec (no cgo).
- **`cmd/jargb`** — OpenRGB-compatible standalone CLI binary for per-zone hardware effects and portable JSON profiles.
- **`cmd/mqtt-jargb`** — Home Assistant MQTT Discovery bridge that exposes each lighting header as an HA RGB Light entity plus Speed and Direction selectors.

## Requirements

- Linux with `/dev/hidraw*` permissions (see root [README.md](../README.md#linux-permissions-udev))
- Go 1.25+ (`pkg/mysticlight` and `cmd/jargb` use only the Go standard library; `cmd/mqtt-jargb` uses `github.com/eclipse/paho.mqtt.golang`)

## Building

From the `go/` directory:

```bash
# Build the standalone CLI
go build -o ../bin/jargb ./cmd/jargb

# Build the Home Assistant MQTT bridge
go build -o ../bin/mqtt-jargb ./cmd/mqtt-jargb
```

## Library Usage (`pkg/mysticlight`)

Install in another Go project:

```bash
go get github.com/wiless/jargb/go/pkg/mysticlight
```

Browse full GoDoc locally:

```bash
go doc -all ./pkg/mysticlight
```

### Example: Discover, Update a Zone, and Write (Volatile RAM-Only)

```go
package main

import (
	"fmt"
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
	spd := mysticlight.SpeedMedium
	bri := uint8(5) // hardware level 0..5

	if err := rep.ApplyZone(mysticlight.ZoneOptions{
		Zone:       mysticlight.ZoneJARGB1,
		Mode:       &mode,
		Colors:     []mysticlight.RGB{{R: 0x00, G: 0xAA, B: 0xFF}},
		Speed:      &spd,
		Brightness: &bri,
	}); err != nil {
		log.Fatal(err)
	}

	rep.SetPersist(false) // RAM-only; set true to save to motherboard flash
	n, err := dev.WriteReport50(rep)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Wrote %d bytes to %s\n", n, info.Path)
}
```

### Key API Types & Functions

| Symbol | Purpose |
|---|---|
| `Discover() ([]DeviceInfo, error)` | Scan `/sys/class/hidraw` for `0db0:0076` devices |
| `SelectDevice(devices, selector)` | Pick device by index, name, serial, or path |
| `Open(info)` / `OpenReadOnly(info)` | Open `/dev/hidraw*` handle |
| `(*Device).ReadReport50()` / `WriteReport50(r)` | Read/write 290-byte Feature Report `0x50` via ioctl |
| `(*Report50).ApplyZone(ZoneOptions)` | Update one header (`ZoneJARGB1`..`ZoneJAF`) or `ZoneAll` |
| `(*Report50).SetPersist(bool)` | Toggle RAM-only (`false`) vs NVRAM/flash (`true`) |
| `(*Report50).ToPreset()` / `ApplyPreset(Preset)` | Convert between Report `0x50` and portable JSON presets |
| `LoadPresetFile(path)` / `SavePresetFile(path, p)` | Read/write JSON preset files compatible with `python/jargb.py` |
| `ParseRGB`, `ParseColors`, `ParseMode`, `ParseZone`, `ParseBrightnessPercent`, `ParseSpeed`, `ParseDirection` | OpenRGB-compatible CLI parsers |

## CLI Usage (`cmd/jargb`)

```bash
# Inspect devices and current state
../bin/jargb -ld

# Configure multiple headers independently in one atomic Report 0x50 write
../bin/jargb \
  -z jargb1 -m breathing -c 00aaff \
  -z jargb2 -m wave \
  -z jargb3 -m meteor -c ff00ff

# Load / save JSON profiles (~/.config/jargb/ and ./presets/)
../bin/jargb -lp
../bin/jargb -sp my-setup
../bin/jargb -p three-sets
../bin/jargb -p three-sets --persist
```

## Home Assistant MQTT Bridge (`cmd/mqtt-jargb`)

`mqtt-jargb` wraps the `jargb` binary and publishes Home Assistant MQTT Discovery configs for every detected zone (`jargb1`, `jargb2`, `jargb3`, `jaf`, and optionally `all`):

- **Light entity** per zone (on/off, brightness `0..100`, RGB color, hardware effects)
- **Speed select entity** per zone (`slow`, `medium`, `fast`)
- **Direction select entity** per zone (`right`, `left`)
- **Availability topic** (`online` / `offline` via MQTT LWT)

### Configuration

Copy `cmd/mqtt-jargb/.env.example` to `.env` (gitignored) and set your broker details, or generate a starter `.env` with `-save`:

```bash
cp cmd/mqtt-jargb/.env.example .env
# Edit .env with your MQTT broker URL, credentials, and jargb binary path
../bin/mqtt-jargb -env-file .env
```

Or generate a resolved `.env` file directly:

```bash
../bin/mqtt-jargb -broker tcp://192.168.1.10:1883 -jargb-bin /usr/local/bin/jargb -save > .env
```

All flags can also be supplied via environment variables (`MQTT_BROKER`, `MQTT_USERNAME`, `MQTT_PASSWORD`, `MQTT_CLIENT_ID`, `MQTT_DISCOVERY_PREFIX`, `MQTT_BASE_TOPIC`, `JARGB_BIN`, `JARGB_DEVICE`, `JARGB_INCLUDE_ALL`, `JARGB_POLL_INTERVAL`, `JARGB_PERSIST`, `JARGB_TIMEOUT`, `VERBOSE`).

## Testing & Verification

```bash
go test -v ./...
go vet ./...
```
