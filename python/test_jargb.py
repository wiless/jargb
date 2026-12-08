#!/usr/bin/env python3
"""Unit tests for python/jargb.py (no hardware access required)."""

import json
import tempfile
import unittest
from pathlib import Path

import jargb


def make_blank_report() -> bytearray:
    buf = bytearray(jargb.REPORT_LEN_CONFIG)
    buf[0] = jargb.REPORT_ID_CONFIG
    for s, tail in ((0, 8), (1, 8), (2, 8), (3, 1), (17, 0)):
        off = 1 + s * jargb.SLOT_SIZE
        buf[off + 0] = 0x09
        buf[off + 14] = 0x95 if s == 17 else 0x15
        buf[off + 15] = tail
    return buf


class TestJargb(unittest.TestCase):
    def test_color_parsing_formats(self) -> None:
        self.assertEqual(jargb.parse_color_token("ff0000"), (255, 0, 0))
        self.assertEqual(jargb.parse_color_token("#00aaff"), (0, 170, 255))
        self.assertEqual(jargb.parse_color_token("0xff0000"), (255, 0, 0))
        self.assertEqual(jargb.parse_color_token("0X00FF00"), (0, 255, 0))
        self.assertEqual(jargb.parse_color_token("#0f8"), (0, 255, 136))
        self.assertEqual(jargb.parse_color_token("red"), (255, 0, 0))
        self.assertEqual(jargb.parse_color_token("Cyan"), (0, 255, 255))
        self.assertEqual(jargb.parse_color_token("white"), (255, 255, 255))
        self.assertEqual(jargb.parse_colors("red,0x00ff00,#0000ff,white"), [
            (255, 0, 0), (0, 255, 0), (0, 0, 255), (255, 255, 255)
        ])

    def test_brightness_and_speed_mapping(self) -> None:
        self.assertEqual(jargb.parse_brightness_pct("0"), 0)
        self.assertEqual(jargb.parse_brightness_pct("20"), 1)
        self.assertEqual(jargb.parse_brightness_pct("50"), 3)
        self.assertEqual(jargb.parse_brightness_pct("100"), 5)
        self.assertEqual(jargb.parse_speed("slow"), 0)
        self.assertEqual(jargb.parse_speed("0"), 0)
        self.assertEqual(jargb.parse_speed("50"), 1)
        self.assertEqual(jargb.parse_speed("fast"), 2)
        self.assertEqual(jargb.parse_speed("100"), 2)

    def test_flags_roundtrip(self) -> None:
        packed = jargb.pack_flags(speed=2, brightness=5, use_palette=True, direction=1, global_sync=True)
        unpacked = jargb.unpack_flags(packed)
        self.assertEqual(
            unpacked,
            {"speed": 2, "brightness": 5, "use_palette": 1, "direction": 1, "global_sync": 1},
        )

    def test_chained_openrgb_cli(self) -> None:
        cfg = jargb.parse_cli(
            [
                "-z", "jargb1", "-m", "breathing", "-c", "00aaff", "-b", "100", "-s", "50",
                "-z", "1", "-m", "wave",
                "-z", "jargb3", "-m", "meteor", "-c", "ff00ff,00ffff", "-sz", "24",
                "--dry-run",
            ]
        )
        self.assertTrue(cfg.dry_run)
        self.assertEqual(len(cfg.actions), 3)

        buf = make_blank_report()
        for act in cfg.actions:
            jargb.apply_zone_action(buf, act)

        # slot0: breathing cyan, pal(1), leds preserved at 8
        off0 = 1 + 0 * 16
        self.assertEqual(buf[off0], 0x04)
        self.assertEqual(bytes(buf[off0 + 1 : off0 + 4]), b"\x00\xaa\xff")
        self.assertEqual(buf[off0 + 13], 0)
        self.assertEqual(buf[off0 + 15], 8)

        # slot1: wave rainbow
        off1 = 1 + 1 * 16
        self.assertEqual(buf[off1], 0x01)
        self.assertEqual(jargb.unpack_flags(buf[off1 + 14])["use_palette"], 0)

        # slot2: meteor 2-color palette, size=24
        off2 = 1 + 2 * 16
        self.assertEqual(buf[off2], 0x08)
        self.assertEqual(buf[off2 + 13], 1)
        self.assertEqual(buf[off2 + 15], 24)

        # slot17 global sync cleared for independent per-zone control
        self.assertEqual(jargb.unpack_flags(buf[1 + 17 * 16 + 14])["global_sync"], 0)

    def test_all_zone_mirrors_slots(self) -> None:
        cfg = jargb.parse_cli(["-m", "wave", "-s", "fast"])
        buf = make_blank_report()
        jargb.apply_zone_action(buf, cfg.actions[0])
        for s in (0, 1, 2, 3, 17):
            self.assertEqual(buf[1 + s * 16], 0x01)
        self.assertEqual(jargb.unpack_flags(buf[1 + 17 * 16 + 14])["global_sync"], 1)

    def test_preset_save_and_load_roundtrip(self) -> None:
        buf = make_blank_report()
        for act in jargb.parse_cli(["-z", "0", "-m", "breathing", "-c", "112233", "-z", "2", "-m", "meteor", "-c", "ff00ff"]).actions:
            jargb.apply_zone_action(buf, act)

        with tempfile.TemporaryDirectory() as td:
            p = Path(td) / "test.json"
            jargb.save_preset(buf, p)
            data = json.loads(p.read_text(encoding="utf-8"))
            self.assertNotIn("serial", data)

            buf2 = make_blank_report()
            jargb.apply_preset(buf2, p)
            self.assertEqual(buf2[1 : 1 + 4 * 16], buf[1 : 1 + 4 * 16])

    def test_missing_profile_error_lists_available(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            pdir = Path(td)
            (pdir / "chase-blue.json").write_text('{"zones": {}}\n', encoding="utf-8")
            with self.assertRaises(FileNotFoundError) as ctx:
                jargb.resolve_preset_path("chase", pdir, bundled_dir=None)
            msg = str(ctx.exception)
            self.assertIn("chase-blue", msg)
            self.assertIn(str(pdir), msg)


if __name__ == "__main__":
    unittest.main()
