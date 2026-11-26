package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/wilessbytes/jargb/go/pkg/mysticlight"
)

const version = "0.2.0"

const helpText = `jargb ` + version + ` (Go) - OpenRGB-compatible Linux HID controller for MSI Mystic Light (0db0:0076)

Usage:
  jargb [options] (-z ZONE -m MODE [-c RRGGBB,...] [-b 0-100] [-s 0-100|slow|medium|fast])...

OpenRGB-Compatible Options:
  -l,  --list-devices                List detected MSI Mystic Light (0db0:0076) devices
  -ld, --list-detailed               List devices with zones, supported modes, and live state
  -lp, --list-profiles               List saved JSON profiles
  -d,  --device [0-9 | "name"]       Select device by index, name, or serial (default: 0)
  -z,  --zone [0-3 | jargb1-3 | jaf | all]
                                     Select zone (repeatable in one command for multi-zone updates)
  -m,  --mode [mode]                 Set hardware mode (off, wave, steady, flame, breathing,
                                     rainbow/color-ring, lightning, meteor, direct)
  -c,  --color [RRGGBB,... | random] Set 1-4 RGB hex colors (comma-separated, e.g. FF0000,00AAFF)
  -b,  --brightness [0-100]          Brightness percentage mapped to hardware 0..5 (default: 100)
  -s,  --speed [0-100 | slow | medium | fast]
                                     Effect speed mapped to hardware slow/medium/fast
  -sz, --size [0-255]                Set zone LED count / pattern length
  -p,  --profile [name | file]       Load a saved JSON profile
  -sp, --save-profile [name]         Save current hardware state as a JSON profile
       --config [dir]                Custom profile directory (default: ./presets or ../presets)
  -V,  --version                     Show version information
  -h,  --help                        Show this help message

Hardware-Specific Options:
       --modes                       Show verified firmware mode table (0x00..0x0a)
       --direction [right | left]    Animation direction (default: right)
       --rainbow                     Force internal rainbow gradient
       --palette                     Force custom RGB color palette
       --persist                     Save to motherboard flash (default: volatile RAM-only)
       --dry-run                     Preview decoded Report 0x50 without writing
  -q,  --quiet                       Minimal output
`

type cliConfig struct {
	listDevices  bool
	listDetailed bool
	listProfiles bool
	showModes    bool
	showVersion  bool
	showHelp     bool
	device       string
	profileLoad  string
	profileSave  string
	configDir    string
	persist      bool
	dryRun       bool
	quiet        bool
	actions      []mysticlight.ZoneOptions
}

func defaultPresetDir() string {
	for _, candidate := range []string{"presets", filepath.Join("..", "presets")} {
		if st, err := os.Stat(candidate); err == nil && st.IsDir() {
			return candidate
		}
	}
	return "presets"
}

func parseArgs(argv []string) (*cliConfig, error) {
	cfg := &cliConfig{configDir: defaultPresetDir()}
	if len(argv) == 0 {
		cfg.showHelp = true
		return cfg, nil
	}

	var cur *mysticlight.ZoneOptions
	ensureAction := func() *mysticlight.ZoneOptions {
		if cur == nil {
			cfg.actions = append(cfg.actions, mysticlight.ZoneOptions{Zone: mysticlight.ZoneAll})
			cur = &cfg.actions[len(cfg.actions)-1]
		}
		return cur
	}

	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		eqVal := ""
		hasEq := false
		if strings.HasPrefix(arg, "--") {
			if k, v, ok := strings.Cut(arg, "="); ok {
				arg, eqVal, hasEq = k, v, true
			}
		}
		getVal := func(flag string) (string, error) {
			if hasEq {
				return eqVal, nil
			}
			if i+1 >= len(argv) {
				return "", fmt.Errorf("missing value for %s", flag)
			}
			i++
			return argv[i], nil
		}

		switch arg {
		case "-h", "--help":
			cfg.showHelp = true
		case "-V", "--version":
			cfg.showVersion = true
		case "-l", "--list-devices":
			cfg.listDevices = true
		case "-ld", "--list-detailed":
			cfg.listDetailed = true
		case "-lp", "--list-profiles":
			cfg.listProfiles = true
		case "--modes":
			cfg.showModes = true
		case "--persist":
			cfg.persist = true
		case "--dry-run":
			cfg.dryRun = true
		case "-q", "--quiet":
			cfg.quiet = true
		case "-d", "--device":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			cfg.device = v
		case "-p", "--profile":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			cfg.profileLoad = v
		case "-sp", "--save-profile":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			cfg.profileSave = v
		case "--config":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			cfg.configDir = v
		case "-z", "--zone":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			z, err := mysticlight.ParseZone(v)
			if err != nil {
				return nil, err
			}
			cfg.actions = append(cfg.actions, mysticlight.ZoneOptions{Zone: z})
			cur = &cfg.actions[len(cfg.actions)-1]
		case "-m", "--mode":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			m, err := mysticlight.ParseMode(v)
			if err != nil {
				return nil, err
			}
			ensureAction().Mode = &m
		case "-c", "--color":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			colors, err := mysticlight.ParseColors(v)
			if err != nil {
				return nil, err
			}
			ensureAction().Colors = colors
		case "-b", "--brightness":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			bri, err := mysticlight.ParseBrightnessPercent(v)
			if err != nil {
				return nil, err
			}
			ensureAction().Brightness = &bri
		case "-s", "--speed":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			spd, err := mysticlight.ParseSpeed(v)
			if err != nil {
				return nil, err
			}
			ensureAction().Speed = &spd
		case "-sz", "--size", "--leds":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 255 {
				return nil, fmt.Errorf("size/LED count must be 0..255 (got %q)", v)
			}
			u := uint8(n)
			ensureAction().LEDs = &u
		case "--direction":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			dir, err := mysticlight.ParseDirection(v)
			if err != nil {
				return nil, err
			}
			ensureAction().Direction = &dir
		case "--rainbow":
			ensureAction().ForceRainbow = true
		case "--palette":
			ensureAction().ForcePalette = true
		default:
			return nil, fmt.Errorf("unknown argument: %s", argv[i])
		}
	}
	return cfg, nil
}

func resolveProfile(name, dir string) (string, error) {
	if _, err := os.Stat(name); err == nil {
		return name, nil
	}
	fname := name
	if !strings.HasSuffix(fname, ".json") {
		fname += ".json"
	}
	candidate := filepath.Join(dir, fname)
	if _, err := os.Stat(candidate); err == nil {
		return candidate, nil
	}
	return "", fmt.Errorf("profile %q not found in %s", name, dir)
}

func run(argv []string) int {
	cfg, err := parseArgs(argv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 2
	}
	if cfg.showHelp {
		fmt.Print(helpText)
		return 0
	}
	if cfg.showVersion {
		fmt.Printf("jargb %s (Go, MSI Mystic Light 0db0:0076 Report 0x50 CLI)\n", version)
		return 0
	}
	if cfg.showModes {
		fmt.Println("MSI Mystic Light (0db0:0076) hardware modes (firmware-verified 0x00..0x0a):")
		for _, info := range mysticlight.AllModes {
			fmt.Printf("  0x%02x (%2d)  %-12s  cli: %-22s  [%s]\n",
				uint8(info.Mode), uint8(info.Mode), info.Name, strings.Join(info.Aliases, ", "), info.Status)
		}
		return 0
	}
	if cfg.listProfiles {
		matches, _ := filepath.Glob(filepath.Join(cfg.configDir, "*.json"))
		sort.Strings(matches)
		if len(matches) == 0 {
			fmt.Printf("No profiles found in %s\n", cfg.configDir)
			return 0
		}
		for _, m := range matches {
			fmt.Println(strings.TrimSuffix(filepath.Base(m), ".json"))
		}
		return 0
	}

	devices, err := mysticlight.Discover()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error discovering devices: %v\n", err)
		return 1
	}
	if cfg.listDevices {
		for idx, d := range devices {
			fmt.Printf("%d: %s\n", idx, d.Name)
		}
		return 0
	}
	if cfg.listDetailed {
		for idx, d := range devices {
			dev, err := mysticlight.OpenReadOnly(d)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error opening %s: %v\n", d.Path, err)
				return 1
			}
			rep, err := dev.ReadReport50()
			dev.Close()
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", d.Path, err)
				return 1
			}
			fmt.Printf("%d: %s\n", idx, d.Name)
			fmt.Println("  Type:           Motherboard")
			fmt.Println("  Description:    MSI Mystic Light Device (0db0:0076, Report 0x50)")
			fmt.Printf("  Location:       HID: %s\n", d.Path)
			fmt.Printf("  Serial:         %s\n", d.Serial)
			fmt.Println("  Modes:          Off Wave Steady Flame Breathing 'Color Ring' Lightning Meteor Direct")
			fmt.Println("  Zones:          'JARGB 1' 'JARGB 2' 'JARGB 3' JAF")
			fmt.Println("  Current State:")
			for _, line := range strings.Split(rep.Format(false), "\n") {
				fmt.Printf("  %s\n", line)
			}
		}
		return 0
	}

	info, err := mysticlight.SelectDevice(devices, cfg.device)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	var dev *mysticlight.Device
	if cfg.dryRun || (cfg.profileLoad == "" && len(cfg.actions) == 0) {
		dev, err = mysticlight.OpenReadOnly(info)
	} else {
		dev, err = mysticlight.Open(info)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error opening %s: %v\n", info.Path, err)
		return 1
	}
	defer dev.Close()

	rep, err := dev.ReadReport50()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading Report 0x50: %v\n", err)
		return 1
	}

	if cfg.profileSave != "" {
		fname := cfg.profileSave
		if !strings.HasSuffix(fname, ".json") {
			fname += ".json"
		}
		out := filepath.Join(cfg.configDir, fname)
		if err := mysticlight.SavePresetFile(out, rep.ToPreset()); err != nil {
			fmt.Fprintf(os.Stderr, "Error saving profile: %v\n", err)
			return 1
		}
		if !cfg.quiet {
			fmt.Printf("Saved profile %q to %s\n", strings.TrimSuffix(filepath.Base(out), ".json"), out)
		}
		if cfg.profileLoad == "" && len(cfg.actions) == 0 {
			return 0
		}
	}

	changed := false
	if cfg.profileLoad != "" {
		pPath, err := resolveProfile(cfg.profileLoad, cfg.configDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		preset, err := mysticlight.LoadPresetFile(pPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error loading profile: %v\n", err)
			return 1
		}
		if err := rep.ApplyPreset(preset); err != nil {
			fmt.Fprintf(os.Stderr, "Error applying profile: %v\n", err)
			return 1
		}
		changed = true
	}

	for _, act := range cfg.actions {
		if err := rep.ApplyZone(act); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 2
		}
		changed = true
	}

	if !changed {
		fmt.Println(rep.Format(false))
		return 0
	}

	rep.SetPersist(cfg.persist)
	if !cfg.quiet {
		fmt.Printf("Device: %s (%s)\n", info.Path, info.Name)
		fmt.Println(rep.Format(false))
	}
	if cfg.dryRun {
		if !cfg.quiet {
			fmt.Println("[dry-run] Not writing to device.")
		}
		return 0
	}

	n, err := dev.WriteReport50(rep)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error writing Report 0x50: %v\n", err)
		return 1
	}
	if !cfg.quiet {
		fmt.Printf("Wrote %d bytes (persist=%v).\n", n, cfg.persist)
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:]))
}
