package mysticlight

import (
	"path/filepath"
	"testing"
)

func makeTestReport() *Report50 {
	r := NewReport50()
	for _, pair := range [][2]int{{0, 8}, {1, 8}, {2, 8}, {3, 1}, {17, 0}} {
		s := Slot{
			Mode:       ModeDirect,
			Colors:     DefaultPalette,
			ColorCount: 4,
			Flags: Flags{
				Speed:      SpeedMedium,
				Brightness: 5,
				UsePalette: false,
				Direction:  DirectionRight,
				GlobalSync: pair[0] == SlotSelectAll,
			},
			LEDs: uint8(pair[1]),
		}
		r.SetSlot(pair[0], s)
	}
	return r
}

func TestParseRGBFormats(t *testing.T) {
	cases := map[string]RGB{
		"ff0000":   {0xFF, 0x00, 0x00},
		"#00aaff":  {0x00, 0xAA, 0xFF},
		"0xff0000": {0xFF, 0x00, 0x00},
		"0X00FF00": {0x00, 0xFF, 0x00},
		"#0f8":     {0x00, 0xFF, 0x88},
		"red":      {0xFF, 0x00, 0x00},
		"Cyan":     {0x00, 0xFF, 0xFF},
		"white":    {0xFF, 0xFF, 0xFF},
	}
	for input, want := range cases {
		got, err := ParseRGB(input)
		if err != nil {
			t.Fatalf("ParseRGB(%q) unexpected error: %v", input, err)
		}
		if got != want {
			t.Fatalf("ParseRGB(%q) = %+v, want %+v", input, got, want)
		}
	}
}

func TestFlagsRoundTrip(t *testing.T) {
	in := Flags{
		Speed:      SpeedFast,
		Brightness: 5,
		UsePalette: true,
		Direction:  DirectionLeft,
		GlobalSync: true,
	}
	got := UnpackFlags(in.Pack())
	if got != in {
		t.Fatalf("flags mismatch: got %+v, want %+v", got, in)
	}
}

func TestApplyIndependentZones(t *testing.T) {
	r := makeTestReport()
	mBreath := ModeBreathing
	mWave := ModeWave
	mMeteor := ModeMeteor
	leds24 := uint8(24)

	if err := r.ApplyZone(ZoneOptions{
		Zone:   ZoneJARGB1,
		Mode:   &mBreath,
		Colors: []RGB{{0x00, 0xAA, 0xFF}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyZone(ZoneOptions{
		Zone: ZoneJARGB2,
		Mode: &mWave,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyZone(ZoneOptions{
		Zone:   ZoneJARGB3,
		Mode:   &mMeteor,
		Colors: []RGB{{0xFF, 0x00, 0xFF}, {0x00, 0xFF, 0xFF}},
		LEDs:   &leds24,
	}); err != nil {
		t.Fatal(err)
	}

	s0 := r.Slot(0)
	if s0.Mode != ModeBreathing || s0.ColorCount != 1 || s0.Colors[0] != (RGB{0x00, 0xAA, 0xFF}) || s0.LEDs != 8 {
		t.Fatalf("unexpected slot0: %+v", s0)
	}
	s1 := r.Slot(1)
	if s1.Mode != ModeWave || s1.Flags.UsePalette {
		t.Fatalf("unexpected slot1: %+v", s1)
	}
	s2 := r.Slot(2)
	if s2.Mode != ModeMeteor || s2.ColorCount != 2 || s2.LEDs != 24 {
		t.Fatalf("unexpected slot2: %+v", s2)
	}
	if r.Slot(SlotSelectAll).Flags.GlobalSync {
		t.Fatalf("expected slot17 GlobalSync cleared for per-zone updates")
	}
}

func TestApplyAllZoneMirrorsSlots(t *testing.T) {
	r := makeTestReport()
	mWave := ModeWave
	spdFast := SpeedFast
	if err := r.ApplyZone(ZoneOptions{
		Zone:  ZoneAll,
		Mode:  &mWave,
		Speed: &spdFast,
	}); err != nil {
		t.Fatal(err)
	}
	for _, idx := range []int{0, 1, 2, 3, SlotSelectAll} {
		s := r.Slot(idx)
		if s.Mode != ModeWave || s.Flags.Speed != SpeedFast {
			t.Fatalf("slot %d not mirrored: %+v", idx, s)
		}
	}
	if !r.Slot(SlotSelectAll).Flags.GlobalSync {
		t.Fatalf("expected slot17 GlobalSync=true for ZoneAll")
	}
}

func TestPresetFileRoundTrip(t *testing.T) {
	r := makeTestReport()
	mBreath := ModeBreathing
	if err := r.ApplyZone(ZoneOptions{
		Zone:   ZoneJARGB1,
		Mode:   &mBreath,
		Colors: []RGB{{0x11, 0x22, 0x33}},
	}); err != nil {
		t.Fatal(err)
	}

	pPath := filepath.Join(t.TempDir(), "test.json")
	if err := SavePresetFile(pPath, r.ToPreset()); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPresetFile(pPath)
	if err != nil {
		t.Fatal(err)
	}
	r2 := makeTestReport()
	if err := r2.ApplyPreset(loaded); err != nil {
		t.Fatal(err)
	}
	if r2.Slot(0) != r.Slot(0) {
		t.Fatalf("preset roundtrip mismatch: got %+v, want %+v", r2.Slot(0), r.Slot(0))
	}
}
