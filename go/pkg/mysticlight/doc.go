// Package mysticlight implements a zero-dependency Linux USB HID client and
// protocol codec for MSI 800-series Mystic Light controllers (USB 0db0:0076)
// using Feature Report 0x50.
//
// # Hardware Target
//
// MSI 800-series motherboards (such as the MSI B850M GAMING PLUS WIFI6E /
// MS-7E81) expose an integrated Mystic Light MCU at USB VID:PID 0db0:0076.
// Unlike legacy 1462:xxxx controllers, this controller manages independent
// per-header MCU animations through 290-byte Feature Report 0x50 over Linux
// /dev/hidraw* nodes, with no background daemon or CPU overhead.
//
// # Feature Report 0x50 Layout
//
// The 290-byte buffer represented by [Report50] has the following layout:
//
//   - Byte 0: Report ID (0x50).
//   - Bytes 1..288: 18 slots of 16 bytes each ([NumSlots] * [SlotSize]).
//     Slots 0..2 map to JARGB_V2 headers 1..3 ([ZoneJARGB1]..[ZoneJARGB3]),
//     slot 3 maps to the JAF header ([ZoneJAF]), and slot 17 is the global
//     sync slot ([ZoneAll] / [SlotSelectAll]).
//   - Byte 289: Persist flag (0x00 = volatile RAM-only, 0x01 = save to flash).
//
// Each 16-byte [Slot] contains:
//
//   - +0: Hardware [Mode] (0x00..0x0A; values >= 0x0B are clamped by firmware).
//   - +1..+12: Four 3-byte [RGB] palette entries.
//   - +13: Active color count minus 1 (0..3).
//   - +14: Packed [Flags] byte:
//     (global_sync << 7) | (direction << 6) | (use_palette << 5) | (brightness << 2) | speed.
//   - +15: Zone LED count / pattern length (0..255).
//
// # Volatile Writes by Default
//
// To avoid unnecessary NVRAM/flash wear, call [Report50.SetPersist](false)
// before [Device.WriteReport50] for runtime changes, and only set persist=true
// when you want settings to survive a full power cycle.
//
// # Linux Permissions
//
// Opening /dev/hidraw* for reading or writing requires appropriate permissions.
// Install a udev rule matching idVendor=="0db0" and idProduct=="0076" with
// MODE="0660", TAG+="uaccess" for non-root access.
package mysticlight
