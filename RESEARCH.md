# Reverse-Engineering MSI 800-Series Mystic Light (`0db0:0076`) on Linux

This document explains why OpenRGB does not currently expose native hardware lighting modes on MSI 800-series motherboards (such as the **MSI B850M GAMING PLUS WIFI6E / `MS-7E81`**), how we reverse-engineered the controller's **Feature Report `0x50`** using zero-dependency Python scripts over Linux `/dev/hidraw*`, and how those findings led to `jargb`.

---

## 1. Why OpenRGB Only Shows `Direct` Mode

Two separate quirks affect MSI 800-series boards in OpenRGB:

### 1.1 USB VID:PID Detector Mismatch

Legacy MSI Mystic Light controllers exposed USB VID `0x1462` with a board-specific PID (for example, `1462:7E81`). On MSI 800-series motherboards, MSI moved to a unified MCU exposing:

- **USB VID:PID:** `0db0:0076`
- **HID Name (`HID_NAME`):** `MSI MYSTIC LIGHT`
- **USB Serial (`HID_UNIQ`):** starts with the motherboard code (e.g., `7E81...`)

Because of this, OpenRGB's `MSI Mystic Light MS_7E81` and `MSI Mystic Light Common` detectors do not match the board. The detector that actually matches `0db0:0076` is **`MSI Mystic Light X870`**.

### 1.2 `MSIMotherboard761Controller` Only Implements `Direct` (`0x09`)

OpenRGB binds `0db0:0076` to `MSIMotherboard761Controller`, which currently exposes only **`Direct` (`0x09`)** mode (host-driven per-LED RGB streaming via Feature Reports `0x51` and `0xB0`–`0xB3`).

When OpenRGB starts, it sends Feature Report `0x50` (with volatile flag `persist=0`) switching every slot on the MCU into `mode=0x09` (`Direct`). Once OpenRGB exits, the MCU remains in `0x09` with no host streaming frames — leaving LEDs frozen or dark and making it impossible to return to built-in MCU animations (Wave, Breathing, Meteor, Flame, Lightning, etc.) without rebooting.

---

## 2. Reverse-Engineering Methodology (Python + `/dev/hidraw*`)

Rather than relying on Windows packet captures or external HID libraries, we probed the controller directly on Linux using Python's standard library (`os`, `fcntl`, `glob`) and kernel `hidraw` ioctls:

```python
# Linux hidraw ioctl numbers (_IOWR('H', nr, length))
HIDIOCSFEATURE = lambda length: (3 << 30) | (length << 16) | (ord("H") << 8) | 0x06
HIDIOCGFEATURE = lambda length: (3 << 30) | (length << 16) | (ord("H") << 8) | 0x07
```

### Step 1: Locating the Device in `sysfs`

Scanning `/sys/class/hidraw/hidraw*/device/uevent` for `00000DB0:00000076` identifies the exact `/dev/hidraw*` node along with `HID_NAME`, `HID_UNIQ` (board serial), and `HID_PHYS`.

### Step 2: Read-Only Feature Report Inspection & Backup

Before writing anything to the controller, we wrote a read-only Python inspector (`HIDIOCGFEATURE`) to enumerate the controller's Feature Reports and save a raw 290-byte backup (`backup_report_50.bin`):

| Report ID | Size | Purpose |
|---|---|---|
| `0x50` | 290 bytes | Native hardware lighting configuration table (18 × 16-byte slots + persist byte) |
| `0x51` | 727 bytes | Direct mode per-LED RGB frame (used by OpenRGB) |
| `0x90`–`0x93` | 302 bytes × 4 | `JARGB_V2` Gen2 per-subdevice tables (15 × 20-byte records per header) |
| `0xB0`–`0xB3` | 761 bytes × 4 | Per-header Direct mode per-LED RGB frames |
| `0xF0` | 64 bytes | Controller metadata / status |

Decoding the backup captured immediately after running OpenRGB confirmed what OpenRGB had written:

```text
Report 0x50 (len=290, persist=0):
  jargb1 (slot  0) | mode=0x09 (Direct    ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=medium bri=5/5 dir=right sync=0 | leds=8
  jargb2 (slot  1) | mode=0x09 (Direct    ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=medium bri=5/5 dir=right sync=0 | leds=8
  jargb3 (slot  2) | mode=0x09 (Direct    ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=medium bri=5/5 dir=right sync=0 | leds=8
  jaf    (slot  3) | mode=0x09 (Direct    ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=medium bri=5/5 dir=right sync=0 | leds=1
  all    (slot 17) | mode=0x09 (Direct    ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=medium bri=5/5 dir=right sync=1 | leds=0
```

Notice two crucial clues right in that initial dump:
1. Only slots `0`, `1`, `2`, `3`, and `17` were populated (`slot4`–`slot16` were all zero).
2. `byte[289]` (`persist`) was `0x00` — meaning writes with `byte[289] = 0x00` only update MCU RAM and never wear motherboard flash/NVRAM.

---

## 3. Feature Report `0x50` Wire Format (290 Bytes)

```text
Offset      Size       Field
----------  ---------  ------------------------------------------------------
0           1 byte     Report ID = 0x50
1..288      288 bytes  18 slots × 16 bytes (slot 0..17)
289         1 byte     Persist flag: 0x00 = volatile RAM-only, 0x01 = flash
```

### Slot-to-Header Mapping (`MS-7E81`)

| Slot | Byte Offset | Hardware Header | Default `leds` (`+15`) |
|---|---|---|---|
| `slot0` | `1..16` | `JARGB_V2_1` (`jargb1`) | `8` |
| `slot1` | `17..32` | `JARGB_V2_2` (`jargb2`) | `8` |
| `slot2` | `33..48` | `JARGB_V2_3` (`jargb3`) | `8` |
| `slot3` | `49..64` | `JAF_1` 7-pin EZ Conn hybrid fan/ARGB (`jaf`) | `1` |
| `slot4..16` | `65..272` | Unused (all zeros on `MS-7E81`) | `0` |
| `slot17` | `273..288` | Global `SelectAll` (`all`) | `0` |

### 16-Byte Slot Structure

```text
Offset  Size      Field
------  --------  ------------------------------------------------------------
+0      1 byte    Mode ID (0x00..0x0A; values >= 0x0B clamped to 0x00 by MCU)
+1..+3  3 bytes   Color 1 (R, G, B)
+4..+6  3 bytes   Color 2 (R, G, B)
+7..+9  3 bytes   Color 3 (R, G, B)
+10..+12 3 bytes  Color 4 (R, G, B)
+13     1 byte    Active palette color count - 1 (clamped by MCU to 0..3)
+14     1 byte    Packed flags bitfield (see below)
+15     1 byte    LED count / pattern length (0..255)
```

### Packed Flags Byte (`+14`)

```text
Bit:    7            6          5            4  3  2       1  0
      +------------+----------+------------+-------------+-------+
      | global_sync| direction| use_palette| brightness  | speed |
      +------------+----------+------------+-------------+-------+
```

- **Bit 7 (`global_sync`)**: When `1` on `slot17`, the MCU mirrors `slot17` across all headers. Clearing bit 7 on `slot17` unlocks independent per-header hardware effects on `slot0`–`slot3`.
- **Bit 6 (`direction`)**: `0` = right, `1` = left.
- **Bit 5 (`use_palette`)**: `0` = internal MCU rainbow gradient, `1` = custom RGB palette from bytes `+1..+12` (using `(byte[+13] & 0x03) + 1` colors).
- **Bits 4..2 (`brightness`)**: Hardware brightness `0..5` (mapped from `0%..100%`).
- **Bits 1..0 (`speed`)**: `0` = slow, `1` = medium, `2` = fast.

---

## 4. Probing Firmware Mode IDs Safely

Because `byte[289] = 0x00` keeps every write volatile in RAM, we safely tested mode bytes via `HIDIOCSFEATURE` and immediately read back Report `0x50` via `HIDIOCGFEATURE` to observe MCU validation and clamping behavior:

- Writing any mode ID `>= 0x0B` is rejected/clamped back to `0x00` (`Off`) by the MCU firmware on read-back.
- Only `0x00`–`0x0A` are retained by the firmware:

| Mode Byte | Name | Observed Hardware Behavior (`MS-7E81`) |
|---|---|---|
| `0x00` | Off | LEDs off |
| `0x01` | Wave | Flowing rainbow or custom palette wave |
| `0x02` | Steady | Solid static color |
| `0x03` | Flame | Flickering flame animation |
| `0x04` | Breathing | Smooth breathing pulse |
| `0x05` | Color Ring / Rainbow | Swirling rainbow / color ring |
| `0x06` | Lightning | Colored base with white lightning strikes |
| `0x07` | Recreation | Accepted by MCU, inactive on Report `0x50` (LEDs remain off) |
| `0x08` | Meteor | Shooting meteor / circular streak |
| `0x09` | Direct | Host per-LED streaming (`0x51` / `0xB0`–`0xB3`, used by OpenRGB) |
| `0x0A` | GodLike | Accepted by MCU, inactive on Report `0x50` (LEDs remain off) |

---

## 5. Key Breakthrough: Independent Per-Header MCU Animations

Early single-slot writes appeared ignored whenever `slot17` still had `global_sync=1` (as left behind by OpenRGB). Clearing bit 7 on `slot17` (`buf[1 + 17*16 + 14] &= 0x7F`) immediately enabled independent per-header animations in a single atomic 290-byte write.

For example, the verified multi-zone capture (`presets/three-sets.json`):

```text
Report 0x50 (len=290, persist=0):
  jargb1 (slot  0) | mode=0x04 (Breathing ) | pal(1)  #00aaff,#00aaff,#00aaff,#00aaff | spd=medium bri=5/5 dir=right sync=0 | leds=8
  jargb2 (slot  1) | mode=0x01 (Wave      ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=medium bri=5/5 dir=right sync=0 | leds=8
  jargb3 (slot  2) | mode=0x08 (Meteor    ) | pal(4)  #ff00ff,#ff00ff,#ff00ff,#ff00ff | spd=medium bri=5/5 dir=right sync=0 | leds=8
  jaf    (slot  3) | mode=0x02 (Steady    ) | pal(1)  #ffffff,#ffffff,#ffffff,#ffffff | spd=medium bri=5/5 dir=right sync=0 | leds=1
  all    (slot 17) | mode=0x01 (Wave      ) | rainbow #ff0000,#ff0000,#ff0000,#ff0000 | spd=medium bri=5/5 dir=right sync=0 | leds=0
```

All four headers run their respective animations autonomously on the motherboard MCU with **zero CPU usage** and **no background daemon**.

---

## 6. How We Solved It in `jargb`

1. **Python CLI & Library ([python/jargb.py](python/jargb.py))** — Turned the Python `fcntl.ioctl` prototype into a zero-dependency OpenRGB-compatible CLI supporting repeatable `-z` per-zone blocks in one atomic Report `0x50` read-modify-write, volatile writes by default (`--persist` opt-in), and portable JSON presets.
2. **Go Library & CLI ([go/pkg/mysticlight](go/pkg/mysticlight/), [go/cmd/jargb](go/cmd/jargb/))** — Ported the exact Report `0x50` codec and Linux `syscall.SYS_IOCTL` hidraw backend to a zero-dependency Go library and fast native binary.
3. **Home Assistant MQTT Bridge ([go/cmd/mqtt-jargb](go/cmd/mqtt-jargb/))** — Exposed every physical header as Home Assistant MQTT Light, Speed, and Direction entities backed by `jargb`.
4. **KDE Plasma System Tray Utility ([utility/](utility/))** — Built a PySide6 tray app with live brightness/speed/direction tuning (preserving multi-zone modes via chained `-z jargb1..jaf` updates) and automatic profile switching for Display OFF, Screen Locked, Music Playing, and Screen Unlocked.

### Notes for Upstream OpenRGB Contributors

Adding native hardware modes to OpenRGB's `MSIMotherboard761Controller` requires:
1. Reading the current 290-byte Feature Report `0x50` (`hid_get_feature_report`).
2. Mapping zones `0..3` to slots `0..3` (and global sync to `slot17`), clearing bit 7 (`0x80`) of `slot17[+14]` for per-zone updates.
3. Encoding mode (`0x00`–`0x06`, `0x08`), up to 4 RGB colors (`+1..+12`), color count − 1 (`+13`), packed flags (`+14`), and preserving `leds` (`+15`).
4. Writing Report `0x50` (`hid_send_feature_report`) with `byte[289] = 0x00` for volatile updates or `0x01` for save-to-device.
