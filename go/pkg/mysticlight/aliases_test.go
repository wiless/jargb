package mysticlight

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZoneAliasesSetResolveAndPersist(t *testing.T) {
	dir := t.TempDir()

	// Missing file returns empty map without error
	loaded, err := LoadZoneAliases(dir)
	if err != nil {
		t.Fatalf("LoadZoneAliases(missing) error = %v", err)
	}
	if len(loaded) != 0 {
		t.Fatalf("expected empty aliases, got %v", loaded)
	}

	if err := loaded.Set(ZoneJARGB1, "GPU Bar"); err != nil {
		t.Fatalf("Set jargb1 error = %v", err)
	}
	if err := loaded.Set(ZoneJARGB2, "side-fans"); err != nil {
		t.Fatalf("Set jargb2 error = %v", err)
	}

	// Collisions must be rejected
	if err := loaded.Set(ZoneJARGB3, "gpu_bar"); err == nil {
		t.Fatalf("expected duplicate alias collision error")
	}
	if err := loaded.Set(ZoneJARGB3, "jargb1"); err == nil {
		t.Fatalf("expected built-in zone name collision error")
	}
	if err := loaded.Set(ZoneAll, "everything"); err == nil {
		t.Fatalf("expected error setting alias on ZoneAll")
	}

	if err := SaveZoneAliases(dir, loaded); err != nil {
		t.Fatalf("SaveZoneAliases error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ZonesConfigFilename)); err != nil {
		t.Fatalf("expected %s to exist: %v", ZonesConfigFilename, err)
	}

	reloaded, err := LoadZoneAliases(dir)
	if err != nil {
		t.Fatalf("LoadZoneAliases error = %v", err)
	}

	cases := []struct {
		input string
		want  Zone
	}{
		{"GPU Bar", ZoneJARGB1},
		{"gpu-bar", ZoneJARGB1},
		{"gpu_bar", ZoneJARGB1},
		{"gpubar", ZoneJARGB1},
		{"side-fans", ZoneJARGB2},
		{"Side Fans", ZoneJARGB2},
		{"jargb1", ZoneJARGB1},
		{"0", ZoneJARGB1},
		{"all", ZoneAll},
	}
	for _, tc := range cases {
		got, err := reloaded.Resolve(tc.input)
		if err != nil {
			t.Errorf("Resolve(%q) unexpected error: %v", tc.input, err)
		}
		if got != tc.want {
			t.Errorf("Resolve(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}

	// Clearing an alias works
	if err := reloaded.Set(ZoneJARGB2, ""); err != nil {
		t.Fatalf("clear alias error = %v", err)
	}
	if _, err := reloaded.Resolve("side-fans"); err == nil {
		t.Fatalf("expected cleared alias to fail resolution")
	}
}

func TestFormatWithAliasesPreservesSlotLayout(t *testing.T) {
	rep := NewReport50()
	mode := ModeSteady
	if err := rep.ApplyZone(ZoneOptions{
		Zone:   ZoneJARGB1,
		Mode:   &mode,
		Colors: []RGB{{0x00, 0xAA, 0xFF}},
	}); err != nil {
		t.Fatal(err)
	}
	aliases := ZoneAliases{ZoneJARGB1: "GPU Bar"}
	out := rep.FormatWithAliases(false, aliases)
	if !strings.Contains(out, "jargb1 (slot  0)") || !strings.Contains(out, "leds=0 [GPU Bar]") {
		t.Fatalf("unexpected FormatWithAliases output:\n%s", out)
	}
}
