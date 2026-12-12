package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RGB represents an 8-bit RGB color triplet.
type RGB struct {
	R, G, B uint8
}

// Hex returns the lowercase 6-digit hex representation (RRGGBB).
func (c RGB) Hex() string {
	return fmt.Sprintf("%02x%02x%02x", c.R, c.G, c.B)
}

// ZoneDef describes an exposed lighting zone on the Mystic Light controller.
type ZoneDef struct {
	Key   string // CLI zone identifier, e.g. "jargb1", "jaf", "all"
	Label string // Human-friendly display name, e.g. "JARGB 1", "JAF", "All Zones"
}

// ZoneState represents the parsed hardware state of a single Report 0x50 slot.
type ZoneState struct {
	Zone       string
	Slot       int
	ModeHex    uint8
	ModeName   string
	UsePalette bool
	ColorCount int
	Colors     [4]RGB
	Speed      string // slow | medium | fast
	Brightness int    // 0..5 hardware level
	Direction  string // right | left
	GlobalSync bool
	LEDs       int
}

// IsOn reports whether the zone is currently active (mode != Off).
func (z ZoneState) IsOn() bool {
	return z.ModeHex != 0 && !strings.EqualFold(z.ModeName, "Off")
}

// DeviceMetadata holds controller metadata and initial state parsed from `jargb -ld`.
type DeviceMetadata struct {
	Index       int
	Name        string
	Description string
	Location    string
	Serial      string
	Modes       []string
	Zones       []ZoneDef
	Aliases     map[string]string
	States      map[string]ZoneState
}

// Runner abstracts interactions with the external jargb binary.
type Runner interface {
	Discover(ctx context.Context) (DeviceMetadata, error)
	QueryState(ctx context.Context) (map[string]ZoneState, error)
	Apply(ctx context.Context, args []string) (map[string]ZoneState, error)
}

// ExecRunner executes the external jargb binary and parses its text output.
// All executions are serialized with a mutex to prevent concurrent HID read-modify-write races.
type ExecRunner struct {
	Binary  string
	Device  string
	Persist bool
	Timeout time.Duration
	Verbose bool
	Logger  func(format string, args ...any)

	mu sync.Mutex
}

func (r *ExecRunner) logf(format string, args ...any) {
	if r.Verbose && r.Logger != nil {
		r.Logger(format, args...)
	}
}

func (r *ExecRunner) execLocked(ctx context.Context, args []string) (string, error) {
	runCtx := ctx
	var cancel context.CancelFunc
	if r.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}

	r.logf("exec: %s %s", r.Binary, strings.Join(args, " "))
	cmd := exec.CommandContext(runCtx, r.Binary, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		outMsg := strings.TrimSpace(stdout.String())
		if errMsg != "" {
			return "", fmt.Errorf("%s %s failed: %w: %s", r.Binary, strings.Join(args, " "), err, errMsg)
		}
		if outMsg != "" {
			return "", fmt.Errorf("%s %s failed: %w: %s", r.Binary, strings.Join(args, " "), err, outMsg)
		}
		return "", fmt.Errorf("%s %s failed: %w", r.Binary, strings.Join(args, " "), err)
	}
	return stdout.String(), nil
}

// Discover runs `jargb -ld` and returns the selected device metadata and live state.
func (r *ExecRunner) Discover(ctx context.Context) (DeviceMetadata, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	out, err := r.execLocked(ctx, []string{"-ld"})
	if err != nil {
		return DeviceMetadata{}, err
	}
	devices, err := ParseDetailedOutput(out)
	if err != nil {
		return DeviceMetadata{}, err
	}
	return SelectDeviceMetadata(devices, r.Device)
}

func (r *ExecRunner) deviceSelector() string {
	if strings.TrimSpace(r.Device) != "" {
		return r.Device
	}
	return "0"
}

func (r *ExecRunner) queryStateLocked(ctx context.Context) (map[string]ZoneState, error) {
	out, err := r.execLocked(ctx, []string{"-d", r.deviceSelector()})
	if err != nil {
		return nil, err
	}
	return ParseReportOutput(out), nil
}

// QueryState runs `jargb -d <device>` and parses the live Report 0x50 state.
func (r *ExecRunner) QueryState(ctx context.Context) (map[string]ZoneState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.queryStateLocked(ctx)
}

// Apply runs `jargb` with the given zone/effect arguments and returns the updated state.
func (r *ExecRunner) Apply(ctx context.Context, args []string) (map[string]ZoneState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	fullArgs := make([]string, 0, len(args)+4)
	if strings.TrimSpace(r.Device) != "" {
		fullArgs = append(fullArgs, "-d", r.Device)
	}
	fullArgs = append(fullArgs, args...)
	if r.Persist {
		fullArgs = append(fullArgs, "--persist")
	}

	out, err := r.execLocked(ctx, fullArgs)
	if err != nil {
		return nil, err
	}
	states := ParseReportOutput(out)
	if len(states) == 0 {
		return r.queryStateLocked(ctx)
	}
	return states, nil
}

var (
	reDeviceHeader = regexp.MustCompile(`^(\d+):\s+(.+)$`)
	reSlotLine     = regexp.MustCompile(
		`^\s*(\S+)\s+\(slot\s+(\d+)\)\s*\|\s*mode=0x([0-9a-fA-F]{2})\s+\(([^)]+)\)\s*\|\s*(rainbow|pal\((\d+)\))\s+#([0-9a-fA-F]{6}),#([0-9a-fA-F]{6}),#([0-9a-fA-F]{6}),#([0-9a-fA-F]{6})\s*\|\s*spd=(\S+)\s+bri=(\d+)/5\s+dir=(\S+)\s+sync=(\d+)\s*\|\s*leds=(\d+)`,
	)
)

// ParseDetailedOutput parses the text output of `jargb -ld`.
func ParseDetailedOutput(out string) ([]DeviceMetadata, error) {
	var devices []DeviceMetadata
	var cur *DeviceMetadata

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}

		// Top-level device line (not indented): "0: MSI MYSTIC LIGHT"
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			if m := reDeviceHeader.FindStringSubmatch(line); m != nil {
				idx, _ := strconv.Atoi(m[1])
				devices = append(devices, DeviceMetadata{
					Index:   idx,
					Name:    strings.TrimSpace(m[2]),
					Aliases: make(map[string]string),
					States:  make(map[string]ZoneState),
				})
				cur = &devices[len(devices)-1]
				continue
			}
		}

		if cur == nil {
			continue
		}

		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "Description:"):
			cur.Description = strings.TrimSpace(strings.TrimPrefix(trimmed, "Description:"))
		case strings.HasPrefix(trimmed, "Location:"):
			cur.Location = strings.TrimSpace(strings.TrimPrefix(trimmed, "Location:"))
		case strings.HasPrefix(trimmed, "Serial:"):
			cur.Serial = strings.TrimSpace(strings.TrimPrefix(trimmed, "Serial:"))
		case strings.HasPrefix(trimmed, "Modes:"):
			cur.Modes = splitQuotedTokens(strings.TrimPrefix(trimmed, "Modes:"))
		case strings.HasPrefix(trimmed, "Zones:"):
			tokens := splitQuotedTokens(strings.TrimPrefix(trimmed, "Zones:"))
			cur.Zones = make([]ZoneDef, 0, len(tokens))
			for _, label := range tokens {
				key := NormalizeZoneKey(label)
				if key != "" {
					cur.Zones = append(cur.Zones, ZoneDef{Key: key, Label: label})
				}
			}
		case strings.HasPrefix(trimmed, "Aliases:"):
			rawAliases := strings.TrimSpace(strings.TrimPrefix(trimmed, "Aliases:"))
			for _, part := range strings.Split(rawAliases, ",") {
				k, v, ok := strings.Cut(part, "=")
				if !ok {
					continue
				}
				key := NormalizeZoneKey(k)
				val := strings.TrimSpace(v)
				if key != "" && val != "" {
					if cur.Aliases == nil {
						cur.Aliases = make(map[string]string)
					}
					cur.Aliases[key] = val
				}
			}
		default:
			if st, ok := parseSlotLine(line); ok {
				cur.States[st.Zone] = st
			}
		}
	}

	if len(devices) == 0 {
		return nil, errors.New("no MSI Mystic Light devices found in `jargb -ld` output")
	}
	return devices, nil
}

// SelectDeviceMetadata selects a device by index or case-insensitive substring (matching jargb -d).
func SelectDeviceMetadata(devices []DeviceMetadata, selector string) (DeviceMetadata, error) {
	if len(devices) == 0 {
		return DeviceMetadata{}, errors.New("no MSI Mystic Light device found")
	}
	sel := strings.TrimSpace(selector)
	if sel == "" {
		return devices[0], nil
	}
	if idx, err := strconv.Atoi(sel); err == nil {
		for _, d := range devices {
			if d.Index == idx {
				return d, nil
			}
		}
		if idx >= 0 && idx < len(devices) {
			return devices[idx], nil
		}
		return DeviceMetadata{}, fmt.Errorf("device index %d out of range (found %d)", idx, len(devices))
	}
	needle := strings.ToLower(sel)
	for _, d := range devices {
		if strings.Contains(strings.ToLower(d.Name), needle) ||
			strings.Contains(strings.ToLower(d.Serial), needle) ||
			strings.Contains(strings.ToLower(d.Location), needle) {
			return d, nil
		}
	}
	return DeviceMetadata{}, fmt.Errorf("no matching MSI Mystic Light device for %q", selector)
}

// ParseReportOutput parses all Report 0x50 slot lines from jargb stdout.
func ParseReportOutput(out string) map[string]ZoneState {
	states := make(map[string]ZoneState)
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if st, ok := parseSlotLine(line); ok {
			states[st.Zone] = st
		}
	}
	return states
}

func parseSlotLine(line string) (ZoneState, bool) {
	m := reSlotLine.FindStringSubmatch(line)
	if m == nil {
		return ZoneState{}, false
	}

	slot, _ := strconv.Atoi(m[2])
	modeVal, _ := strconv.ParseUint(m[3], 16, 8)
	usePalette := strings.HasPrefix(m[5], "pal(")
	colorCount := 4
	if usePalette {
		if n, err := strconv.Atoi(m[6]); err == nil {
			colorCount = n
		}
	}

	var colors [4]RGB
	for i := 0; i < 4; i++ {
		colors[i] = parseHexRGB(m[7+i])
	}

	bri, _ := strconv.Atoi(m[12])
	leds, _ := strconv.Atoi(m[15])

	return ZoneState{
		Zone:       NormalizeZoneKey(m[1]),
		Slot:       slot,
		ModeHex:    uint8(modeVal),
		ModeName:   strings.TrimSpace(m[4]),
		UsePalette: usePalette,
		ColorCount: colorCount,
		Colors:     colors,
		Speed:      strings.ToLower(strings.TrimSpace(m[11])),
		Brightness: bri,
		Direction:  strings.ToLower(strings.TrimSpace(m[13])),
		GlobalSync: m[14] == "1",
		LEDs:       leds,
	}, true
}

func parseHexRGB(hexStr string) RGB {
	v, err := strconv.ParseUint(hexStr, 16, 32)
	if err != nil {
		return RGB{}
	}
	return RGB{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
	}
}

// NormalizeZoneKey converts a display zone label (e.g. "JARGB 1") to the CLI key ("jargb1").
func NormalizeZoneKey(label string) string {
	return strings.NewReplacer("_", "", " ", "", "-", "").Replace(strings.ToLower(strings.TrimSpace(label)))
}

// splitQuotedTokens splits whitespace-separated tokens while keeping 'single' or "double" quoted groups intact.
func splitQuotedTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	var quote rune
	inToken := false

	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
			inToken = true
		case r == ' ' || r == '\t' || r == '\r' || r == '\n':
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

// DefaultZoneState returns a safe off state for a zone slot that was omitted by jargb (all zeros).
func DefaultZoneState(zoneKey string) ZoneState {
	return ZoneState{
		Zone:       zoneKey,
		ModeHex:    0,
		ModeName:   "Off",
		UsePalette: true,
		ColorCount: 1,
		Colors:     [4]RGB{{255, 255, 255}, {255, 255, 255}, {255, 255, 255}, {255, 255, 255}},
		Speed:      "medium",
		Brightness: 5,
		Direction:  "right",
	}
}

// modeSpec maps user/HA mode names to canonical jargb CLI mode flags and display names.
type modeSpec struct {
	CLI            string
	Display        string
	PrefersPalette bool // true for modes that display a custom color rather than rainbow by default
}

var knownModes = map[string]modeSpec{
	"off":        {CLI: "off", Display: "Off", PrefersPalette: true},
	"wave":       {CLI: "wave", Display: "Wave", PrefersPalette: false},
	"steady":     {CLI: "steady", Display: "Steady", PrefersPalette: true},
	"static":     {CLI: "steady", Display: "Steady", PrefersPalette: true},
	"flame":      {CLI: "flame", Display: "Flame", PrefersPalette: false},
	"breathing":  {CLI: "breathing", Display: "Breathing", PrefersPalette: true},
	"breath":     {CLI: "breathing", Display: "Breathing", PrefersPalette: true},
	"color-ring": {CLI: "color-ring", Display: "Color Ring", PrefersPalette: false},
	"colorring":  {CLI: "color-ring", Display: "Color Ring", PrefersPalette: false},
	"rainbow":    {CLI: "color-ring", Display: "Color Ring", PrefersPalette: false},
	"lightning":  {CLI: "lightning", Display: "Lightning", PrefersPalette: true},
	"recreation": {CLI: "recreation", Display: "Recreation", PrefersPalette: false},
	"meteor":     {CLI: "meteor", Display: "Meteor", PrefersPalette: false},
	"direct":     {CLI: "direct", Display: "Direct", PrefersPalette: false},
	"advanced":   {CLI: "direct", Display: "Direct", PrefersPalette: false},
	"godlike":    {CLI: "godlike", Display: "GodLike", PrefersPalette: false},
}

// ResolveMode converts a display name or alias (e.g. "Color Ring", "rainbow", "static")
// into its jargb CLI mode flag and metadata.
func ResolveMode(name string) (modeSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	key = strings.ReplaceAll(key, "_", "-")
	key = strings.ReplaceAll(key, " ", "-")
	if spec, ok := knownModes[key]; ok {
		return spec, true
	}
	return modeSpec{}, false
}
