package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wiless/jargb/go/pkg/mysticlight"
)

func TestCLIAliasLifecycleAndProfileIsolation(t *testing.T) {
	dir := t.TempDir()

	// Set two aliases in one command
	code := run([]string{"--config", dir, "--alias", "jargb1=GPU Bar", "--alias", "jargb2=side-fans", "-q"})
	if code != 0 {
		t.Fatalf("setting aliases returned %d, want 0", code)
	}

	// Verify zones.conf exists and is NOT returned by listProfiles (*.json)
	if _, err := os.Stat(filepath.Join(dir, mysticlight.ZonesConfigFilename)); err != nil {
		t.Fatalf("expected zones.conf to exist: %v", err)
	}
	userP, _ := listProfiles(dir, "")
	if len(userP) != 0 {
		t.Fatalf("zones.conf leaked into listProfiles: %v", userP)
	}

	// Verify --aliases runs cleanly
	if code := run([]string{"--config", dir, "--aliases"}); code != 0 {
		t.Fatalf("--aliases returned %d, want 0", code)
	}

	// Verify alias resolution works when -z precedes --config
	cfg, err := parseArgs([]string{"-z", "gpu-bar", "-m", "steady", "-c", "cyan", "--config", dir})
	if err != nil {
		t.Fatalf("parseArgs error = %v", err)
	}
	aliases, err := mysticlight.LoadZoneAliases(cfg.configDir)
	if err != nil {
		t.Fatalf("LoadZoneAliases error = %v", err)
	}
	z, err := aliases.Resolve(cfg.rawActions[0].rawZone)
	if err != nil || z != mysticlight.ZoneJARGB1 {
		t.Fatalf("Resolve(gpu-bar) = (%v, %v), want (ZoneJARGB1, nil)", z, err)
	}

	// Unset by alias name
	if code := run([]string{"--config", dir, "--unset-alias", "side-fans", "-q"}); code != 0 {
		t.Fatalf("--unset-alias returned %d, want 0", code)
	}
	aliases, _ = mysticlight.LoadZoneAliases(dir)
	if _, ok := aliases[mysticlight.ZoneJARGB2]; ok {
		t.Fatalf("expected jargb2 alias to be removed")
	}
	if got := aliases[mysticlight.ZoneJARGB1]; got != "GPU Bar" {
		t.Fatalf("expected jargb1 alias to remain 'GPU Bar', got %q", got)
	}
}
