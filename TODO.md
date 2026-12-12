# TODO

- [x] Capture photos of the HYTE Y50 case running `jargb` per-header RGB effects and add to `assets/` + `README.md`.
- [x] Capture screenshots of the KDE Plasma system tray utility (**Lighting & Profiles** and **State Automation** tabs) and embed in `utility/README.md` and `README.md`.
- [x] Tag a versioned Go module release (e.g. `git tag go/v0.2.0 && git push origin go/v0.2.0`) for `pkg.go.dev`.

## Wishlist

- [ ] **Direct Mode (`0x09`) per-LED RGB streaming (`0x51` / `0xB0`–`0xB3`)**:
  - Implement Feature Report `0x51` (727 bytes) and/or per-header `0xB0`–`0xB3` (761 bytes × 4) frame writers in `go/pkg/mysticlight` and `python/jargb.py` (volatile RAM-only, `persist=0`).
  - Save and automatically restore the previous Report `0x50` hardware animation state on exit/stop so LEDs return cleanly to zero-CPU MCU modes.
- [ ] **OpenRGB-style Plugin System**:
  - Define a lightweight plugin host/interface (Python plugins under `~/.config/jargb/plugins/` and/or a language-agnostic `jargb stream` stdin/Unix-socket protocol for Python/Go/Rust/`cava` integrations).
  - Coordinate exclusive `/dev/hidraw*` ownership cleanly with the KDE tray app and MQTT bridge.
- [ ] **FFT Audio / Music Sync Plugin**:
  - Capture Linux desktop audio loopback via PipeWire/PulseAudio (`@DEFAULT_MONITOR@`), run Hann-windowed `rfft` with log-spaced frequency bands, attack/decay smoothing, and auto-gain control.
  - Provide per-LED Direct-mode visualizers (spectrum bars, VU meter, beat ripple, frequency gradient) and an optional lightweight Report `0x50` per-zone fallback.
  - Integrate with the KDE tray utility's existing MPRIS2 **Music Playing** state automation to launch the FFT plugin when playback starts and restore the hardware lighting profile when playback pauses/stops.

