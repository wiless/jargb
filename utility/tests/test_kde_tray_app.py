#!/usr/bin/env python3
"""Unit tests for utility/jargb_tray (no hardware required)."""

from __future__ import annotations

import os
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

# Ensure Qt can run headlessly during test discovery/execution
os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")

# Allow running directly or via `python3 -m unittest discover -s utility`
UTILITY_DIR = Path(__file__).resolve().parent.parent
if str(UTILITY_DIR) not in sys.path:
    sys.path.insert(0, str(UTILITY_DIR))

from PySide6.QtWidgets import QApplication, QSystemTrayIcon

import jargb_tray


def _ensure_qapp() -> QApplication:
    app = QApplication.instance()
    if app is None:
        app = QApplication([])
    return app


def _make_drm_connector(
    drm_root: Path,
    name: str,
    *,
    status: str,
    dpms: str,
    enabled: str,
) -> None:
    conn = drm_root / name
    conn.mkdir(parents=True, exist_ok=True)
    (conn / "status").write_text(f"{status}\n", encoding="utf-8")
    (conn / "dpms").write_text(f"{dpms}\n", encoding="utf-8")
    (conn / "enabled").write_text(f"{enabled}\n", encoding="utf-8")


class TestCliRunnerHelpers(unittest.TestCase):
    def test_resolve_jargb_command_prefers_repo_bin(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            bin_path = root / "bin" / "jargb"
            bin_path.parent.mkdir(parents=True)
            bin_path.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            bin_path.chmod(bin_path.stat().st_mode | stat.S_IXUSR)

            with mock.patch.dict(os.environ, {}, clear=False):
                os.environ.pop("JARGB_BIN", None)
                cmd = jargb_tray.resolve_jargb_command(repo_root=root)
            self.assertEqual(cmd, [str(bin_path)])

    def test_resolve_jargb_command_falls_back_to_python_cli(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            py_cli = root / "python" / "jargb.py"
            py_cli.parent.mkdir(parents=True)
            py_cli.write_text("#!/usr/bin/env python3\n", encoding="utf-8")

            with mock.patch.dict(os.environ, {"JARGB_BIN": ""}, clear=False):
                with mock.patch("shutil.which", return_value=None):
                    cmd = jargb_tray.resolve_jargb_command(repo_root=root)
            self.assertEqual(cmd, [sys.executable, str(py_cli)])

    def test_build_apply_args_never_uses_invalid_volatile_flag(self) -> None:
        args = jargb_tray.build_apply_args(
            zone="jargb1",
            mode="breathing",
            colors="#00aaff, #ff00ff",
            use_rainbow=False,
            brightness=80,
            speed="fast",
            direction="left",
            persist=False,
        )
        self.assertNotIn("--volatile", args)
        self.assertNotIn("--persist", args)
        self.assertEqual(
            args,
            [
                "-z", "jargb1",
                "-m", "breathing",
                "-b", "80",
                "-s", "fast",
                "--direction", "left",
                "-c", "00aaff,ff00ff",
                "--palette",
            ],
        )

    def test_build_apply_args_rainbow_and_persist(self) -> None:
        args = jargb_tray.build_apply_args(
            zone="all",
            mode="wave",
            use_rainbow=True,
            brightness=120,
            speed="medium",
            direction="right",
            persist=True,
            dry_run=True,
        )
        self.assertEqual(
            args,
            [
                "-z", "all",
                "-m", "wave",
                "-b", "100",
                "-s", "medium",
                "--direction", "right",
                "--rainbow",
                "--persist",
                "--dry-run",
            ],
        )

    def test_build_apply_args_off_mode_minimal(self) -> None:
        args = jargb_tray.build_apply_args(zone="all", mode="off", persist=False)
        self.assertEqual(args, ["-z", "all", "-m", "off"])

    def test_build_live_adjust_args_preserves_mode_and_multi_zone(self) -> None:
        # All zones -> chains jargb1..jaf without -m or -c
        args = jargb_tray.build_live_adjust_args(zone="all", brightness=60, dry_run=True)
        self.assertEqual(
            args,
            [
                "-z", "jargb1", "-b", "60",
                "-z", "jargb2", "-b", "60",
                "-z", "jargb3", "-b", "60",
                "-z", "jaf", "-b", "60",
                "--dry-run",
            ],
        )
        self.assertNotIn("-m", args)
        self.assertNotIn("-c", args)

        # Single zone speed + persist
        single = jargb_tray.build_live_adjust_args(
            zone="jargb2", speed="fast", persist=True
        )
        self.assertEqual(single, ["-z", "jargb2", "-s", "fast", "--persist"])

        # Direction on all zones
        direction = jargb_tray.build_live_adjust_args(zone="all", direction="left")
        self.assertEqual(
            direction,
            [
                "-z", "jargb1", "--direction", "left",
                "-z", "jargb2", "--direction", "left",
                "-z", "jargb3", "--direction", "left",
                "-z", "jaf", "--direction", "left",
            ],
        )

        with self.assertRaises(ValueError):
            jargb_tray.build_live_adjust_args(zone="all")

    def test_list_profiles_deduplicates_user_and_bundled(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            user_dir = Path(td) / "user"
            bundled_dir = Path(td) / "bundled"
            user_dir.mkdir()
            bundled_dir.mkdir()
            (user_dir / "custom.json").write_text("{}", encoding="utf-8")
            (user_dir / "shared.json").write_text("{}", encoding="utf-8")
            (bundled_dir / "shared.json").write_text("{}", encoding="utf-8")
            (bundled_dir / "three-sets.json").write_text("{}", encoding="utf-8")

            user_p, bundled_p = jargb_tray.list_profiles(user_dir, bundled_dir)
            self.assertEqual(user_p, ["custom", "shared"])
            self.assertEqual(bundled_p, ["three-sets"])


class TestStateAutomationLogic(unittest.TestCase):
    def test_settings_roundtrip_does_not_pollute_json_profiles(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            cfg_dir = Path(td)
            settings = jargb_tray.TraySettings(
                automation_enabled=True,
                state_profiles={
                    "display_off": jargb_tray.STATE_ACTION_OFF,
                    "locked": "chase-blue",
                    "music_playing": "three-sets",
                    "unlocked": "chase-cyan",
                },
                poll_interval_ms=1500,
            )
            saved_path = jargb_tray.save_tray_settings(settings, cfg_dir)
            self.assertTrue(saved_path.is_file())
            self.assertNotEqual(saved_path.suffix, ".json")

            user_p, _ = jargb_tray.list_profiles(cfg_dir, bundled_dir=None)
            self.assertEqual(user_p, [])

            loaded = jargb_tray.load_tray_settings(cfg_dir)
            self.assertEqual(loaded, settings)

    def test_state_priority_resolution(self) -> None:
        settings = jargb_tray.TraySettings(
            automation_enabled=True,
            state_profiles={
                "display_off": jargb_tray.STATE_ACTION_OFF,
                "locked": "chase-blue",
                "music_playing": "three-sets",
                "unlocked": "chase-cyan",
            },
        )
        self.assertEqual(
            jargb_tray.resolve_state_action(
                jargb_tray.DesktopState(locked=False, display_off=False, music_playing=False),
                settings,
            ),
            ("unlocked", "chase-cyan"),
        )
        self.assertEqual(
            jargb_tray.resolve_state_action(
                jargb_tray.DesktopState(locked=False, display_off=False, music_playing=True),
                settings,
            ),
            ("music_playing", "three-sets"),
        )
        self.assertEqual(
            jargb_tray.resolve_state_action(
                jargb_tray.DesktopState(locked=True, display_off=False, music_playing=True),
                settings,
            ),
            ("locked", "chase-blue"),
        )
        self.assertEqual(
            jargb_tray.resolve_state_action(
                jargb_tray.DesktopState(locked=True, display_off=True, music_playing=True),
                settings,
            ),
            ("display_off", jargb_tray.STATE_ACTION_OFF),
        )
        settings.automation_enabled = False
        self.assertIsNone(
            jargb_tray.resolve_state_action(
                jargb_tray.DesktopState(locked=True, display_off=True, music_playing=True),
                settings,
            )
        )

    def test_unconfigured_higher_state_falls_through(self) -> None:
        settings = jargb_tray.TraySettings(
            automation_enabled=True,
            state_profiles={
                "display_off": jargb_tray.STATE_ACTION_NONE,
                "locked": "chase-blue",
                "music_playing": jargb_tray.STATE_ACTION_NONE,
                "unlocked": "chase-cyan",
            },
        )
        self.assertEqual(
            jargb_tray.resolve_state_action(
                jargb_tray.DesktopState(locked=True, display_off=True, music_playing=False),
                settings,
            ),
            ("locked", "chase-blue"),
        )
        self.assertEqual(
            jargb_tray.resolve_state_action(
                jargb_tray.DesktopState(locked=False, display_off=False, music_playing=True),
                settings,
            ),
            ("unlocked", "chase-cyan"),
        )

    def test_detect_display_off_with_sysfs_connectors(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            drm = Path(td)
            _make_drm_connector(drm, "card1-DP-1", status="disconnected", dpms="Off", enabled="disabled")
            _make_drm_connector(drm, "card1-Writeback-1", status="unknown", dpms="On", enabled="disabled")
            self.assertFalse(jargb_tray.detect_display_off(drm))

            _make_drm_connector(drm, "card2-DP-3", status="connected", dpms="On", enabled="enabled")
            _make_drm_connector(drm, "card2-HDMI-A-3", status="connected", dpms="Off", enabled="enabled")
            self.assertFalse(jargb_tray.detect_display_off(drm))

            _make_drm_connector(drm, "card2-DP-3", status="connected", dpms="Off", enabled="enabled")
            self.assertTrue(jargb_tray.detect_display_off(drm))

            _make_drm_connector(drm, "card2-DP-3", status="connected", dpms="On", enabled="enabled")
            self.assertFalse(jargb_tray.detect_display_off(drm))


class TestKdeTrayWidgets(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.app = _ensure_qapp()

    def test_create_tray_icon_fallback_is_non_null(self) -> None:
        icon = jargb_tray.create_tray_icon(Path("/nonexistent/icon.png"))
        self.assertFalse(icon.isNull())

    def test_tray_app_init_menu_signals_and_commands(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            user_dir = Path(td) / "cfg"
            user_dir.mkdir()
            (user_dir / "my-night.json").write_text('{"zones": {}}\n', encoding="utf-8")

            tray = jargb_tray.SystemTrayApp(
                config_dir=user_dir, dry_run=True, enable_monitor=False
            )
            self.assertIsNotNone(tray.tray_icon)
            self.assertIsNotNone(tray.tray_menu)
            self.assertIsNotNone(tray.tray_icon.contextMenu())
            self.assertIsNotNone(tray.auto_state_action)

            received = []
            tray.action_triggered.connect(lambda action, payload: received.append((action, payload)))

            fake_proc = subprocess.CompletedProcess(
                args=["jargb"], returncode=0, stdout="Wrote 290 bytes (persist=false).\n", stderr=""
            )
            with mock.patch("subprocess.run", return_value=fake_proc) as mock_run:
                res = tray.apply_quick_mode("breathing")
                self.assertTrue(res.ok)
                called_cmd = mock_run.call_args.args[0]
                self.assertIn("-m", called_cmd)
                self.assertIn("breathing", called_cmd)
                self.assertIn("--dry-run", called_cmd)
                self.assertNotIn("--volatile", called_cmd)

                tray.on_tray_activated(QSystemTrayIcon.ActivationReason.MiddleClick)
                off_cmd = mock_run.call_args.args[0]
                self.assertIn("off", off_cmd)

                tray.on_tray_activated(QSystemTrayIcon.ActivationReason.MiddleClick)
                restore_cmd = mock_run.call_args.args[0]
                self.assertIn("breathing", restore_cmd)

            self.assertTrue(any(act == "status_update" for act, _ in received))

            tray.open_config_window()
            win = tray.get_control_window()
            self.assertEqual(win.windowTitle(), "jargb Lighting Controller")
            self.assertEqual(win.tabs.count(), 3)
            self.assertEqual(set(win.state_combos.keys()), set(jargb_tray.STATE_PRIORITY))

            win.mode_combo.setCurrentIndex(win.mode_combo.findData("off"))
            self.assertFalse(win.color_input.isEnabled())
            win.mode_combo.setCurrentIndex(win.mode_combo.findData("steady"))
            self.assertTrue(win.color_input.isEnabled())
            win.hide()
            tray.tray_icon.hide()

    def test_state_transitions_trigger_expected_profiles_without_duplicates(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            user_dir = Path(td) / "cfg"
            user_dir.mkdir()
            settings = jargb_tray.TraySettings(
                automation_enabled=True,
                state_profiles={
                    "display_off": jargb_tray.STATE_ACTION_OFF,
                    "locked": "chase-blue",
                    "music_playing": "three-sets",
                    "unlocked": "chase-cyan",
                },
            )
            jargb_tray.save_tray_settings(settings, user_dir)

            tray = jargb_tray.SystemTrayApp(
                config_dir=user_dir, dry_run=True, enable_monitor=False
            )

            fake_proc = subprocess.CompletedProcess(
                args=["jargb"], returncode=0, stdout="OK\n", stderr=""
            )
            with mock.patch("subprocess.run", return_value=fake_proc) as mock_run:
                tray.state_monitor.set_state(music_playing=True)
                self.assertEqual(mock_run.call_count, 1)
                self.assertIn("three-sets", mock_run.call_args.args[0])

                tray.state_monitor.set_state(music_playing=True)
                self.assertEqual(mock_run.call_count, 1)

                tray.state_monitor.set_state(locked=True)
                self.assertEqual(mock_run.call_count, 2)
                self.assertIn("chase-blue", mock_run.call_args.args[0])

                tray.state_monitor.set_state(display_off=True)
                self.assertEqual(mock_run.call_count, 3)
                self.assertIn("off", mock_run.call_args.args[0])

                tray.state_monitor.set_state(display_off=False, locked=False, music_playing=False)
                self.assertEqual(mock_run.call_count, 4)
                self.assertIn("chase-cyan", mock_run.call_args.args[0])

            tray.tray_icon.hide()

    def test_automation_tab_saves_selected_rules(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            user_dir = Path(td) / "cfg"
            user_dir.mkdir()
            tray = jargb_tray.SystemTrayApp(
                config_dir=user_dir, dry_run=True, enable_monitor=False
            )
            tray.open_automation_tab()
            win = tray.get_control_window()
            self.assertEqual(win.tabs.currentIndex(), 1)

            win.state_combos["display_off"].setCurrentIndex(
                win.state_combos["display_off"].findData(jargb_tray.STATE_ACTION_OFF)
            )
            win.state_combos["locked"].setCurrentIndex(
                win.state_combos["locked"].findData("chase-blue")
            )
            win.state_combos["music_playing"].setCurrentIndex(
                win.state_combos["music_playing"].findData("three-sets")
            )
            win.state_combos["unlocked"].setCurrentIndex(
                win.state_combos["unlocked"].findData("chase-cyan")
            )
            win.save_automation_btn.click()

            reloaded = jargb_tray.load_tray_settings(user_dir)
            self.assertTrue(reloaded.automation_enabled)
            self.assertEqual(reloaded.state_profiles["display_off"], jargb_tray.STATE_ACTION_OFF)
            self.assertEqual(reloaded.state_profiles["locked"], "chase-blue")
            self.assertEqual(reloaded.state_profiles["music_playing"], "three-sets")
            self.assertEqual(reloaded.state_profiles["unlocked"], "chase-cyan")

            win.hide()
            tray.tray_icon.hide()

    def test_live_brightness_speed_direction_without_apply(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tray = jargb_tray.SystemTrayApp(
                config_dir=Path(td), dry_run=True, enable_monitor=False
            )
            win = tray.get_control_window()
            fake_proc = subprocess.CompletedProcess(
                args=["jargb"], returncode=0, stdout="OK\n", stderr=""
            )
            with mock.patch("subprocess.run", return_value=fake_proc) as mock_run:
                # Brightness slider release applies immediately without clicking Apply
                win.brightness_slider.setValue(60)
                win.brightness_slider.sliderReleased.emit()
                self.assertEqual(mock_run.call_count, 1)
                cmd = mock_run.call_args.args[0]
                self.assertIn("-b", cmd)
                self.assertIn("60", cmd)
                self.assertNotIn("-m", cmd)
                self.assertNotIn("-c", cmd)

                # Speed selection applies immediately on single zone
                win.zone_combo.setCurrentIndex(win.zone_combo.findData("jargb2"))
                fast_idx = win.speed_combo.findData("fast")
                win.speed_combo.setCurrentIndex(fast_idx)
                win.speed_combo.activated.emit(fast_idx)
                self.assertEqual(mock_run.call_count, 2)
                cmd = mock_run.call_args.args[0]
                self.assertIn("jargb2", cmd)
                self.assertIn("-s", cmd)
                self.assertIn("fast", cmd)
                self.assertNotIn("-m", cmd)

                # Direction selection applies immediately
                left_idx = win.direction_combo.findData("left")
                win.direction_combo.setCurrentIndex(left_idx)
                win.direction_combo.activated.emit(left_idx)
                self.assertEqual(mock_run.call_count, 3)
                cmd = mock_run.call_args.args[0]
                self.assertIn("--direction", cmd)
                self.assertIn("left", cmd)
                self.assertNotIn("-m", cmd)

            win.hide()
            tray.tray_icon.hide()

    def test_mqtt_config_roundtrip_permissions_and_tab(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            cfg_dir = Path(td)
            cfg = jargb_tray.MqttConfig(
                broker="tcp://192.168.1.25:1883",
                username="hass_user",
                password='p@ss word#1"quote',
                base_topic="pc/jargb",
                discovery_prefix="homeassistant",
                device_name="Desktop RGB",
                include_all=False,
                poll_interval="15s",
                persist=True,
                autostart=True,
            )
            saved = jargb_tray.save_mqtt_config(cfg, cfg_dir)
            self.assertTrue(saved.is_file())
            # Must have owner-only 0600 permissions and must not appear as a JSON profile
            self.assertEqual(stat.S_IMODE(saved.stat().st_mode), 0o600)
            user_p, _ = jargb_tray.list_profiles(cfg_dir, bundled_dir=None)
            self.assertEqual(user_p, [])

            loaded = jargb_tray.load_mqtt_config(cfg_dir)
            self.assertEqual(loaded, cfg)

            # Verify UI tab sync, password visibility toggle, and save
            tray = jargb_tray.SystemTrayApp(
                config_dir=cfg_dir, dry_run=True, enable_monitor=False
            )
            tray.open_mqtt_tab()
            win = tray.get_control_window()
            self.assertEqual(win.tabs.currentIndex(), 2)
            self.assertEqual(win.mqtt_broker_input.text(), "tcp://192.168.1.25:1883")
            self.assertEqual(win.mqtt_user_input.text(), "hass_user")
            self.assertEqual(win.mqtt_base_topic_input.text(), "pc/jargb")

            win.mqtt_pass_toggle_btn.setChecked(True)
            self.assertEqual(win.mqtt_pass_toggle_btn.text(), "Hide")
            win.mqtt_pass_toggle_btn.setChecked(False)
            self.assertEqual(win.mqtt_pass_toggle_btn.text(), "Show")

            win.mqtt_base_topic_input.setText("livingroom/jargb")
            win.mqtt_save_btn.click()
            reloaded = jargb_tray.load_mqtt_config(cfg_dir)
            self.assertEqual(reloaded.base_topic, "livingroom/jargb")

            win.hide()
            tray.tray_icon.hide()

    def test_resolve_mqtt_binary_and_stub_process_lifecycle(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            cfg_dir = root / "cfg"
            cfg_dir.mkdir()
            stub = root / "bin" / "mqtt-jargb"
            stub.parent.mkdir(parents=True)
            stub.write_text("#!/bin/sh\necho stub-started \"$@\"\nsleep 10\n", encoding="utf-8")
            stub.chmod(stub.stat().st_mode | stat.S_IXUSR)

            with mock.patch.dict(os.environ, {"MQTT_JARGB_BIN": ""}, clear=False):
                self.assertEqual(jargb_tray.resolve_mqtt_binary(repo_root=root), str(stub))

            mgr = jargb_tray.MqttBridgeManager(config_dir=cfg_dir, repo_root=root)
            statuses = []
            mgr.status_changed.connect(lambda text, running: statuses.append((text, running)))
            cfg = jargb_tray.MqttConfig(broker="tcp://localhost:1883", binary_path=str(stub))
            self.assertTrue(mgr.start(cfg))
            self.assertTrue(mgr._process.waitForStarted(3000))
            self.assertTrue(mgr.is_running())
            mgr.stop()
            self.assertFalse(mgr.is_running())
            self.assertTrue(any(running for _, running in statuses))

    def test_execute_command_handles_timeout(self) -> None:
        tray = jargb_tray.SystemTrayApp(enable_monitor=False)
        with mock.patch(
            "subprocess.run", side_effect=subprocess.TimeoutExpired(cmd=["jargb"], timeout=5.0)
        ):
            res = tray.execute_command(["-m", "wave"], "wave")
        self.assertFalse(res.ok)
        self.assertEqual(res.returncode, 124)
        self.assertIn("timed out", res.stderr.lower())
        tray.tray_icon.hide()

    def test_zone_aliases_persistence_and_dropdown_labels(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            cfg_dir = Path(td)
            tray = jargb_tray.SystemTrayApp(
                config_dir=cfg_dir, dry_run=True, enable_monitor=False
            )
            win = tray.get_control_window()

            # Alias button disabled on "all", enabled on physical headers
            all_idx = win.zone_combo.findData("all")
            j1_idx = win.zone_combo.findData("jargb1")
            win.zone_combo.setCurrentIndex(all_idx)
            self.assertFalse(win.zone_alias_btn.isEnabled())
            win.zone_combo.setCurrentIndex(j1_idx)
            self.assertTrue(win.zone_alias_btn.isEnabled())

            saved = tray.set_zone_alias("jargb1", "GPU Bar")
            self.assertEqual(saved.name, "zones.conf")
            self.assertEqual(win.zone_combo.itemText(j1_idx), "GPU Bar (jargb1)")
            self.assertEqual(win.zone_combo.currentData(), "jargb1")

            # zones.conf must never appear as a profile
            user_p, _ = jargb_tray.list_profiles(cfg_dir, bundled_dir=None)
            self.assertEqual(user_p, [])

            # Reloaded aliases match
            self.assertEqual(jargb_tray.load_zone_aliases(cfg_dir), {"jargb1": "GPU Bar"})

            # Duplicate alias rejected
            with self.assertRaises(ValueError):
                tray.set_zone_alias("jargb2", "gpu-bar")

            # Clear alias restores default label
            tray.set_zone_alias("jargb1", "")
            self.assertEqual(win.zone_combo.itemText(j1_idx), "JARGB 1")
            self.assertEqual(jargb_tray.load_zone_aliases(cfg_dir), {})

            win.hide()
            tray.tray_icon.hide()


if __name__ == "__main__":
    unittest.main()
