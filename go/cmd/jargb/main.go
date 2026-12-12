package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/wiless/jargb/go/pkg/mysticlight"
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
  -z,  --zone [0-3 | jargb1-3 | jaf | all | alias]
                                     Select zone by index, header name, or user alias (repeatable)
  -m,  --mode [mode]                 Set hardware mode (off, wave, steady, flame, breathing,
                                     rainbow/color-ring, lightning, meteor, direct)
  -c,  --color [color,... | random]  Set 1-4 RGB colors: hex (FF0000, #FF0000, 0xFF0000, F00),
                                     named (red, green, blue, white, cyan, magenta, yellow,
                                     orange, purple, pink, warmwhite, ...), or 'random'
  -b,  --brightness [0-100]          Brightness percentage mapped to hardware 0..5 (default: 100)
  -s,  --speed [0-100 | slow | medium | fast]
                                     Effect speed mapped to hardware slow/medium/fast
  -sz, --size [0-255]                Set zone LED count / pattern length
  -p,  --profile [name | file]       Load a saved JSON profile (from ~/.config/jargb/ or file)
  -sp, --save-profile [name]         Save current hardware state to ~/.config/jargb/<name>.json
       --config [dir]                Custom profile directory (default: ~/.config/jargb)
  -V,  --version                     Show version information
  -h,  --help                        Show this help message

Hardware-Specific Options:
       --modes                       Show verified firmware mode table (0x00..0x0a)
       --aliases                     List configured zone aliases (~/.config/jargb/zones.conf)
       --alias ZONE=NAME             Set alias for jargb1-3/jaf (empty NAME clears it; repeatable)
       --unset-alias ZONE            Remove alias for a zone
       --direction [right | left]    Animation direction (default: right)
       --rainbow                     Force internal rainbow gradient
       --palette                     Force custom RGB color palette
       --persist                     Save to motherboard flash (default: volatile RAM-only)
       --dry-run                     Preview decoded Report 0x50 without writing
  -q,  --quiet                       Minimal output
`

type pendingAction struct {
	rawZone string
	opt     mysticlight.ZoneOptions
}

type aliasEdit struct {
	zoneRaw string
	alias   string
	unset   bool
}

type cliConfig struct {
	listDevices  bool
	listDetailed bool
	listProfiles bool
	listAliases  bool
	showModes    bool
	showVersion  bool
	showHelp     bool
	device       string
	profileLoad  string
	profileSave  string
	configDir    string
	customConfig bool
	persist      bool
	dryRun       bool
	quiet        bool
	aliasEdits   []aliasEdit
	rawActions   []pendingAction
	actions      []mysticlight.ZoneOptions
}

func defaultConfigDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "jargb")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "jargb")
	}
	return "presets"
}

func bundledPresetDir() string {
	candidates := []string{"presets", filepath.Join("..", "presets"), filepath.Join("..", "..", "presets")}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "presets"),
			filepath.Join(exeDir, "..", "presets"),
			filepath.Join(exeDir, "..", "..", "presets"),
		)
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			if abs, err := filepath.Abs(c); err == nil {
				return abs
			}
			return c
		}
	}
	return ""
}

func listProfiles(configDir, bundledDir string) (userProfiles, bundledProfiles []string) {
	seen := make(map[string]bool)
	if matches, err := filepath.Glob(filepath.Join(configDir, "*.json")); err == nil {
		sort.Strings(matches)
		for _, m := range matches {
			name := strings.TrimSuffix(filepath.Base(m), ".json")
			userProfiles = append(userProfiles, name)
			seen[name] = true
		}
	}
	if bundledDir != "" && bundledDir != configDir {
		if matches, err := filepath.Glob(filepath.Join(bundledDir, "*.json")); err == nil {
			sort.Strings(matches)
			for _, m := range matches {
				name := strings.TrimSuffix(filepath.Base(m), ".json")
				if !seen[name] {
					bundledProfiles = append(bundledProfiles, name)
				}
			}
		}
	}
	return userProfiles, bundledProfiles
}

func parseArgs(argv []string) (*cliConfig, error) {
	cfg := &cliConfig{configDir: defaultConfigDir()}
	if len(argv) == 0 {
		cfg.showHelp = true
		return cfg, nil
	}

	var cur *mysticlight.ZoneOptions
	ensureAction := func() *mysticlight.ZoneOptions {
		if cur == nil {
			cfg.rawActions = append(cfg.rawActions, pendingAction{
				rawZone: "all",
				opt:     mysticlight.ZoneOptions{Zone: mysticlight.ZoneAll},
			})
			cur = &cfg.rawActions[len(cfg.rawActions)-1].opt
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
		case "--aliases":
			cfg.listAliases = true
		case "--alias":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			zRaw, aName, ok := strings.Cut(v, "=")
			if !ok {
				return nil, fmt.Errorf("--alias expects ZONE=NAME (e.g. --alias jargb1=gpu), got %q", v)
			}
			cfg.aliasEdits = append(cfg.aliasEdits, aliasEdit{zoneRaw: zRaw, alias: aName})
		case "--unset-alias":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			cfg.aliasEdits = append(cfg.aliasEdits, aliasEdit{zoneRaw: v, unset: true})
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
			cfg.customConfig = true
		case "-z", "--zone":
			v, err := getVal(arg)
			if err != nil {
				return nil, err
			}
			cfg.rawActions = append(cfg.rawActions, pendingAction{rawZone: v})
			cur = &cfg.rawActions[len(cfg.rawActions)-1].opt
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

func resolveProfile(name, dir, bundledDir string) (string, error) {
	if st, err := os.Stat(name); err == nil && !st.IsDir() {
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
	if bundledDir != "" {
		bundled := filepath.Join(bundledDir, fname)
		if _, err := os.Stat(bundled); err == nil {
			return bundled, nil
		}
	}
	userP, bundledP := listProfiles(dir, bundledDir)
	avail := append(userP, bundledP...)
	hint := "No profiles saved yet (use -sp <name> to save one)."
	if len(avail) > 0 {
		hint = "Available profiles: " + strings.Join(avail, ", ")
	}
	return "", fmt.Errorf("profile %q not found.\nProfiles are saved in: %s\n%s", name, dir, hint)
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
	bundled := ""
	if !cfg.customConfig {
		bundled = bundledPresetDir()
	}

	aliases, err := mysticlight.LoadZoneAliases(cfg.configDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading zone aliases: %v\n", err)
		return 1
	}

	if len(cfg.aliasEdits) > 0 {
		for _, ed := range cfg.aliasEdits {
			z, err := aliases.Resolve(ed.zoneRaw)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				return 2
			}
			targetName := ed.alias
			if ed.unset {
				targetName = ""
			}
			if err := aliases.Set(z, targetName); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				return 2
			}
		}
		if err := mysticlight.SaveZoneAliases(cfg.configDir, aliases); err != nil {
			fmt.Fprintf(os.Stderr, "Error saving zone aliases: %v\n", err)
			return 1
		}
		if !cfg.quiet {
			fmt.Printf("Saved zone aliases to %s\n", mysticlight.ZoneAliasesPath(cfg.configDir))
			if summary := aliases.FormatSummary(); summary != "" {
				fmt.Printf("  %s\n", summary)
			} else {
				fmt.Println("  (no aliases configured)")
			}
		}
		if !cfg.listAliases && !cfg.listProfiles && !cfg.listDevices && !cfg.listDetailed &&
			cfg.profileLoad == "" && cfg.profileSave == "" && len(cfg.rawActions) == 0 {
			return 0
		}
	}

	if cfg.listAliases {
		fmt.Printf("Zone aliases (%s):\n", mysticlight.ZoneAliasesPath(cfg.configDir))
		anyAlias := false
		for _, idx := range mysticlight.ActiveZoneSlots {
			z := mysticlight.Zone(idx)
			if name := strings.TrimSpace(aliases[z]); name != "" {
				fmt.Printf("  %-6s -> %s\n", z.String(), name)
				anyAlias = true
			}
		}
		if !anyAlias {
			fmt.Println("  (none configured — use `--alias jargb1=gpu` to add one)")
		}
		return 0
	}

	// Resolve raw -z zone tokens using loaded aliases.
	cfg.actions = make([]mysticlight.ZoneOptions, 0, len(cfg.rawActions))
	for _, pa := range cfg.rawActions {
		z, err := aliases.Resolve(pa.rawZone)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 2
		}
		pa.opt.Zone = z
		cfg.actions = append(cfg.actions, pa.opt)
	}

	if cfg.listProfiles {
		userP, bundledP := listProfiles(cfg.configDir, bundled)
		fmt.Printf("Profiles directory: %s\n", cfg.configDir)
		if len(userP) > 0 {
			for _, name := range userP {
				fmt.Printf("  %s\n", name)
			}
		} else {
			fmt.Println("  (none saved yet — use `-sp <name>` to save to ~/.config/jargb/)")
		}
		if len(bundledP) > 0 {
			fmt.Printf("Bundled examples (%s):\n", bundled)
			for _, name := range bundledP {
				fmt.Printf("  %s\n", name)
			}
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
			if summary := aliases.FormatSummary(); summary != "" {
				fmt.Printf("  Aliases:        %s\n", summary)
			}
			fmt.Println("  Current State:")
			for _, line := range strings.Split(rep.FormatWithAliases(false, aliases), "\n") {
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
		pPath, err := resolveProfile(cfg.profileLoad, cfg.configDir, bundled)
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
		fmt.Println(rep.FormatWithAliases(false, aliases))
		return 0
	}

	rep.SetPersist(cfg.persist)
	if !cfg.quiet {
		fmt.Printf("Device: %s (%s)\n", info.Path, info.Name)
		fmt.Println(rep.FormatWithAliases(false, aliases))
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
