package mysticlight

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	VID             = 0x0DB0
	PID             = 0x0076
	ReportIDConfig  = 0x50
	ReportLenConfig = 290
	NumSlots        = 18
	SlotSize        = 16
	SlotSelectAll   = 17
)

var ActiveZoneSlots = []int{0, 1, 2, 3}

// Mode represents a Report 0x50 hardware lighting mode on MSI 0db0:0076 MCUs.
// Firmware clamps any mode > 0x0A back to ModeOff (0x00).
type Mode uint8

const (
	ModeOff        Mode = 0x00
	ModeWave       Mode = 0x01
	ModeSteady     Mode = 0x02
	ModeFlame      Mode = 0x03
	ModeBreathing  Mode = 0x04
	ModeColorRing  Mode = 0x05
	ModeLightning  Mode = 0x06
	ModeRecreation Mode = 0x07
	ModeMeteor     Mode = 0x08
	ModeDirect     Mode = 0x09
	ModeGodLike    Mode = 0x0A
)

// ModeInfo describes a firmware mode and its verification status on MS-7E81.
type ModeInfo struct {
	Mode      Mode
	Name      string
	Canonical string
	Aliases   []string
	Status    string
}

var AllModes = []ModeInfo{
	{ModeOff, "Off", "off", []string{"off"}, "verified"},
	{ModeWave, "Wave", "wave", []string{"wave"}, "verified"},
	{ModeSteady, "Steady", "steady", []string{"steady", "static"}, "verified"},
	{ModeFlame, "Flame", "flame", []string{"flame"}, "verified"},
	{ModeBreathing, "Breathing", "breathing", []string{"breathing", "breath"}, "verified"},
	{ModeColorRing, "Color Ring", "rainbow", []string{"color-ring", "rainbow"}, "verified"},
	{ModeLightning, "Lightning", "lightning", []string{"lightning"}, "verified"},
	{ModeRecreation, "Recreation", "recreation", []string{"recreation"}, "inactive on MS-7E81 Report 0x50"},
	{ModeMeteor, "Meteor", "meteor", []string{"meteor"}, "verified"},
	{ModeDirect, "Direct", "direct", []string{"direct", "advanced"}, "direct per-LED streaming (OpenRGB)"},
	{ModeGodLike, "GodLike", "godlike", []string{"godlike"}, "inactive on MS-7E81 Report 0x50"},
}

func (m Mode) String() string {
	for _, info := range AllModes {
		if info.Mode == m {
			return info.Name
		}
	}
	return fmt.Sprintf("0x%02x", uint8(m))
}

func (m Mode) Canonical() string {
	for _, info := range AllModes {
		if info.Mode == m {
			return info.Canonical
		}
	}
	return fmt.Sprintf("0x%02x", uint8(m))
}

type Speed uint8

const (
	SpeedSlow   Speed = 0
	SpeedMedium Speed = 1
	SpeedFast   Speed = 2
)

func (s Speed) String() string {
	switch s {
	case SpeedSlow:
		return "slow"
	case SpeedMedium:
		return "medium"
	case SpeedFast:
		return "fast"
	default:
		return strconv.Itoa(int(s))
	}
}

type Direction uint8

const (
	DirectionRight Direction = 0
	DirectionLeft  Direction = 1
)

func (d Direction) String() string {
	if d == DirectionLeft {
		return "left"
	}
	return "right"
}

type Zone int

const (
	ZoneJARGB1 Zone = 0
	ZoneJARGB2 Zone = 1
	ZoneJARGB3 Zone = 2
	ZoneJAF    Zone = 3
	ZoneAll    Zone = SlotSelectAll
)

func (z Zone) String() string {
	switch z {
	case ZoneJARGB1:
		return "jargb1"
	case ZoneJARGB2:
		return "jargb2"
	case ZoneJARGB3:
		return "jargb3"
	case ZoneJAF:
		return "jaf"
	case ZoneAll:
		return "all"
	default:
		return fmt.Sprintf("slot%d", int(z))
	}
}

type RGB struct {
	R, G, B uint8
}

func (c RGB) Hex() string {
	return fmt.Sprintf("%02x%02x%02x", c.R, c.G, c.B)
}

var DefaultPalette = [4]RGB{
	{0xFF, 0x00, 0x00},
	{0x00, 0xFF, 0x00},
	{0x00, 0x00, 0xFF},
	{0xFF, 0xFF, 0xFF},
}

type Flags struct {
	Speed      Speed
	Brightness uint8 // 0..5
	UsePalette bool
	Direction  Direction
	GlobalSync bool
}

func (f Flags) Pack() uint8 {
	var b uint8
	if f.GlobalSync {
		b |= 1 << 7
	}
	if f.Direction == DirectionLeft {
		b |= 1 << 6
	}
	if f.UsePalette {
		b |= 1 << 5
	}
	b |= (f.Brightness & 0x07) << 2
	b |= uint8(f.Speed) & 0x03
	return b
}

func UnpackFlags(v uint8) Flags {
	return Flags{
		Speed:      Speed(v & 0x03),
		Brightness: (v >> 2) & 0x07,
		UsePalette: ((v >> 5) & 0x01) == 1,
		Direction:  Direction((v >> 6) & 0x01),
		GlobalSync: ((v >> 7) & 0x01) == 1,
	}
}

type Slot struct {
	Mode       Mode
	Colors     [4]RGB
	ColorCount uint8 // 1..4 (encoded as ColorCount-1 in byte +13)
	Flags      Flags
	LEDs       uint8 // byte +15
}

func (s Slot) Encode() [SlotSize]byte {
	var out [SlotSize]byte
	out[0] = uint8(s.Mode)
	for i := 0; i < 4; i++ {
		out[1+i*3] = s.Colors[i].R
		out[2+i*3] = s.Colors[i].G
		out[3+i*3] = s.Colors[i].B
	}
	sub := uint8(0)
	if s.ColorCount > 0 {
		sub = (s.ColorCount - 1) & 0x03
	}
	out[13] = sub
	out[14] = s.Flags.Pack()
	out[15] = s.LEDs
	return out
}

func DecodeSlot(raw []byte) Slot {
	var s Slot
	s.Mode = Mode(raw[0])
	for i := 0; i < 4; i++ {
		s.Colors[i] = RGB{raw[1+i*3], raw[2+i*3], raw[3+i*3]}
	}
	s.ColorCount = (raw[13] & 0x03) + 1
	s.Flags = UnpackFlags(raw[14])
	s.LEDs = raw[15]
	return s
}

// Report50 holds the 290-byte Feature Report 0x50 buffer.
type Report50 struct {
	Raw [ReportLenConfig]byte
}

func NewReport50() *Report50 {
	r := &Report50{}
	r.Raw[0] = ReportIDConfig
	return r
}

func (r *Report50) Persist() bool {
	return r.Raw[289] != 0
}

func (r *Report50) SetPersist(persist bool) {
	if persist {
		r.Raw[289] = 0x01
	} else {
		r.Raw[289] = 0x00
	}
}

func (r *Report50) Slot(idx int) Slot {
	off := 1 + idx*SlotSize
	return DecodeSlot(r.Raw[off : off+SlotSize])
}

func (r *Report50) SetSlot(idx int, s Slot) {
	off := 1 + idx*SlotSize
	enc := s.Encode()
	copy(r.Raw[off:off+SlotSize], enc[:])
}

func (r *Report50) IsSlotEmpty(idx int) bool {
	off := 1 + idx*SlotSize
	for i := 0; i < SlotSize; i++ {
		if r.Raw[off+i] != 0 {
			return false
		}
	}
	return true
}

// ZoneOptions configures a single zone (or ZoneAll) update on Report50.
type ZoneOptions struct {
	Zone         Zone
	Mode         *Mode
	Colors       []RGB
	Speed        *Speed
	Brightness   *uint8 // 0..5
	Direction    *Direction
	LEDs         *uint8
	ForcePalette bool
	ForceRainbow bool
}

// ApplyZone modifies Report50 in place for either ZoneAll or an individual header.
func (r *Report50) ApplyZone(opt ZoneOptions) error {
	if opt.ForcePalette && opt.ForceRainbow {
		return errors.New("cannot specify both palette and rainbow")
	}
	if len(opt.Colors) > 4 {
		return errors.New("at most 4 RGB colors are supported per zone")
	}

	refIdx := int(opt.Zone)
	if opt.Zone == ZoneAll {
		refIdx = 0
	}
	ref := r.Slot(refIdx)

	mode := ref.Mode
	if opt.Mode != nil {
		mode = *opt.Mode
	} else if len(opt.Colors) > 0 {
		mode = ModeSteady
	}

	speed := ref.Flags.Speed
	if opt.Speed != nil {
		speed = *opt.Speed
	}

	brightness := ref.Flags.Brightness
	if brightness == 0 {
		brightness = 5
	}
	if opt.Brightness != nil {
		if *opt.Brightness > 5 {
			return errors.New("brightness level must be 0..5")
		}
		brightness = *opt.Brightness
	}

	direction := ref.Flags.Direction
	if opt.Direction != nil {
		direction = *opt.Direction
	}

	usePalette := ref.Flags.UsePalette
	switch {
	case opt.ForcePalette:
		usePalette = true
	case opt.ForceRainbow:
		usePalette = false
	case len(opt.Colors) > 0:
		usePalette = true
	case opt.Mode != nil && (mode == ModeWave || mode == ModeFlame || mode == ModeColorRing || mode == ModeMeteor):
		usePalette = false
	}

	colors := ref.Colors
	colorCount := ref.ColorCount
	if len(opt.Colors) > 0 {
		for i := 0; i < 4; i++ {
			idx := i
			if idx >= len(opt.Colors) {
				idx = len(opt.Colors) - 1
			}
			colors[i] = opt.Colors[idx]
		}
		colorCount = uint8(len(opt.Colors))
	} else if !usePalette {
		colors = DefaultPalette
		colorCount = 4
	} else if mode == ModeOff || mode == ModeSteady || mode == ModeBreathing {
		colorCount = 1
	}

	if opt.Zone == ZoneAll {
		allSlot := r.Slot(SlotSelectAll)
		allSlot.Mode = mode
		allSlot.Colors = colors
		allSlot.ColorCount = colorCount
		allSlot.Flags = Flags{
			Speed:      speed,
			Brightness: brightness,
			UsePalette: usePalette,
			Direction:  direction,
			GlobalSync: true,
		}
		r.SetSlot(SlotSelectAll, allSlot)

		for _, sIdx := range ActiveZoneSlots {
			child := r.Slot(sIdx)
			child.Mode = mode
			child.Colors = colors
			child.ColorCount = colorCount
			child.Flags = Flags{
				Speed:      speed,
				Brightness: brightness,
				UsePalette: usePalette,
				Direction:  direction,
				GlobalSync: false,
			}
			if opt.LEDs != nil {
				child.LEDs = *opt.LEDs
			}
			r.SetSlot(sIdx, child)
		}
		return nil
	}

	// Independent per-zone mode: clear SelectAll GlobalSync bit
	allSlot := r.Slot(SlotSelectAll)
	allSlot.Flags.GlobalSync = false
	r.SetSlot(SlotSelectAll, allSlot)

	target := r.Slot(int(opt.Zone))
	target.Mode = mode
	target.Colors = colors
	target.ColorCount = colorCount
	target.Flags = Flags{
		Speed:      speed,
		Brightness: brightness,
		UsePalette: usePalette,
		Direction:  direction,
		GlobalSync: false,
	}
	if opt.LEDs != nil {
		target.LEDs = *opt.LEDs
	}
	r.SetSlot(int(opt.Zone), target)
	return nil
}

// Format returns a human-readable multiline decode of Report50.
func (r *Report50) Format(showEmpty bool) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Report 0x%02x (len=%d, persist=%d):\n", r.Raw[0], len(r.Raw), r.Raw[289])
	for idx := 0; idx < NumSlots; idx++ {
		if !showEmpty && r.IsSlotEmpty(idx) {
			continue
		}
		s := r.Slot(idx)
		src := "rainbow"
		if s.Flags.UsePalette {
			src = fmt.Sprintf("pal(%d)", s.ColorCount)
		}
		syncBit := 0
		if s.Flags.GlobalSync {
			syncBit = 1
		}
		fmt.Fprintf(
			&sb,
			"  %-6s (slot %2d) | mode=0x%02x (%-10s) | %-7s #%s,#%s,#%s,#%s | spd=%-6s bri=%d/5 dir=%-5s sync=%d | leds=%d\n",
			Zone(idx).String(), idx, uint8(s.Mode), s.Mode.String(),
			src, s.Colors[0].Hex(), s.Colors[1].Hex(), s.Colors[2].Hex(), s.Colors[3].Hex(),
			s.Flags.Speed.String(), s.Flags.Brightness, s.Flags.Direction.String(), syncBit, s.LEDs,
		)
	}
	return strings.TrimRight(sb.String(), "\n")
}

// Preset is the portable JSON format shared with the Python CLI.
type Preset struct {
	Zones map[string]PresetZone `json:"zones"`
}

type PresetZone struct {
	Mode       string   `json:"mode"`
	Colors     []string `json:"colors"`
	Palette    bool     `json:"palette"`
	Speed      string   `json:"speed"`
	Brightness uint8    `json:"brightness"`
	Direction  string   `json:"direction"`
	LEDs       *uint8   `json:"leds,omitempty"`
	GlobalSync bool     `json:"global_sync"`
}

func (r *Report50) ToPreset() Preset {
	p := Preset{Zones: make(map[string]PresetZone)}
	slots := append(append([]int{}, ActiveZoneSlots...), SlotSelectAll)
	for _, idx := range slots {
		s := r.Slot(idx)
		colors := make([]string, 0, s.ColorCount)
		for i := uint8(0); i < s.ColorCount && i < 4; i++ {
			colors = append(colors, s.Colors[i].Hex())
		}
		leds := s.LEDs
		p.Zones[Zone(idx).String()] = PresetZone{
			Mode:       s.Mode.Canonical(),
			Colors:     colors,
			Palette:    s.Flags.UsePalette,
			Speed:      s.Flags.Speed.String(),
			Brightness: s.Flags.Brightness,
			Direction:  s.Flags.Direction.String(),
			LEDs:       &leds,
			GlobalSync: s.Flags.GlobalSync,
		}
	}
	return p
}

func (r *Report50) ApplyPreset(p Preset) error {
	for zname, pz := range p.Zones {
		z, err := ParseZone(zname)
		if err != nil {
			return err
		}
		mode, err := ParseMode(pz.Mode)
		if err != nil {
			return err
		}
		spd, err := ParseSpeed(pz.Speed)
		if err != nil {
			return err
		}
		dir, err := ParseDirection(pz.Direction)
		if err != nil {
			return err
		}
		cur := r.Slot(int(z))
		cur.Mode = mode
		if len(pz.Colors) > 0 {
			for i := 0; i < 4; i++ {
				ci := i
				if ci >= len(pz.Colors) {
					ci = len(pz.Colors) - 1
				}
				c, err := ParseRGB(pz.Colors[ci])
				if err != nil {
					return err
				}
				cur.Colors[i] = c
			}
			cur.ColorCount = uint8(min(len(pz.Colors), 4))
		} else {
			cur.ColorCount = 4
		}
		cur.Flags = Flags{
			Speed:      spd,
			Brightness: pz.Brightness,
			UsePalette: pz.Palette,
			Direction:  dir,
			GlobalSync: pz.GlobalSync,
		}
		if pz.LEDs != nil {
			cur.LEDs = *pz.LEDs
		}
		r.SetSlot(int(z), cur)
	}
	return nil
}

func SavePresetFile(path string, p Preset) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func LoadPresetFile(path string) (Preset, error) {
	var p Preset
	data, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	return p, nil
}

// --- Parsing helpers (OpenRGB-compatible) ---

var NamedColors = map[string]RGB{
	"red":        {0xFF, 0x00, 0x00},
	"green":      {0x00, 0xFF, 0x00},
	"blue":       {0x00, 0x00, 0xFF},
	"white":      {0xFF, 0xFF, 0xFF},
	"warmwhite":  {0xFF, 0xD2, 0x96},
	"warm-white": {0xFF, 0xD2, 0x96},
	"black":      {0x00, 0x00, 0x00},
	"off":        {0x00, 0x00, 0x00},
	"yellow":     {0xFF, 0xFF, 0x00},
	"cyan":       {0x00, 0xFF, 0xFF},
	"aqua":       {0x00, 0xFF, 0xFF},
	"magenta":    {0xFF, 0x00, 0xFF},
	"orange":     {0xFF, 0x66, 0x00},
	"purple":     {0x80, 0x00, 0xFF},
	"violet":     {0x94, 0x00, 0xD3},
	"indigo":     {0x4B, 0x00, 0x82},
	"pink":       {0xFF, 0x14, 0x93},
	"lime":       {0x80, 0xFF, 0x00},
	"teal":       {0x00, 0x80, 0x80},
	"gold":       {0xFF, 0xD7, 0x00},
	"coral":      {0xFF, 0x50, 0x40},
	"silver":     {0xC0, 0xC0, 0xC0},
	"gray":       {0x80, 0x80, 0x80},
	"grey":       {0x80, 0x80, 0x80},
}

func ParseRGB(token string) (RGB, error) {
	t := strings.ToLower(strings.TrimSpace(token))
	if t == "random" {
		return RGB{uint8(rand.IntN(256)), uint8(rand.IntN(256)), uint8(rand.IntN(256))}, nil
	}
	if c, ok := NamedColors[t]; ok {
		return c, nil
	}
	t = strings.TrimPrefix(t, "#")
	t = strings.TrimPrefix(t, "0x")
	if len(t) == 3 {
		t = string([]byte{t[0], t[0], t[1], t[1], t[2], t[2]})
	}
	if len(t) != 6 {
		return RGB{}, fmt.Errorf("invalid color %q (expected RRGGBB, #RRGGBB, 0xRRGGBB, named color like red/blue/cyan, or 'random')", token)
	}
	v, err := strconv.ParseUint(t, 16, 32)
	if err != nil {
		return RGB{}, fmt.Errorf("invalid RGB hex color %q: %w", token, err)
	}
	return RGB{uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

func ParseColors(spec string) ([]RGB, error) {
	raw := strings.FieldsFunc(spec, func(r rune) bool { return r == ',' || r == ' ' })
	if len(raw) == 0 {
		return nil, errors.New("color list cannot be empty")
	}
	if len(raw) > 4 {
		return nil, errors.New("at most 4 RGB colors are supported per zone")
	}
	out := make([]RGB, 0, len(raw))
	for _, tok := range raw {
		c, err := ParseRGB(tok)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func ParseMode(s string) (Mode, error) {
	key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", "-")
	for _, info := range AllModes {
		if key == info.Canonical {
			return info.Mode, nil
		}
		for _, a := range info.Aliases {
			if key == a || key == strings.ReplaceAll(a, "-", "") {
				return info.Mode, nil
			}
		}
	}
	v, err := strconv.ParseUint(key, 0, 8)
	if err != nil {
		return 0, fmt.Errorf("unknown mode %q (expected off, wave, steady, flame, breathing, rainbow, lightning, meteor, direct, or 0x00..0x0a)", s)
	}
	return Mode(v), nil
}

func ParseZone(s string) (Zone, error) {
	key := strings.NewReplacer("_", "", " ", "").Replace(strings.ToLower(strings.TrimSpace(s)))
	switch key {
	case "0", "jargb1", "slot0":
		return ZoneJARGB1, nil
	case "1", "jargb2", "slot1":
		return ZoneJARGB2, nil
	case "2", "jargb3", "slot2":
		return ZoneJARGB3, nil
	case "3", "jaf", "slot3":
		return ZoneJAF, nil
	case "all", "17", "slot17":
		return ZoneAll, nil
	default:
		return 0, fmt.Errorf("unknown zone %q (valid: all, 0..3, jargb1..jargb3, jaf)", s)
	}
}

func ParseBrightnessPercent(s string) (uint8, error) {
	pct, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || pct < 0 || pct > 100 {
		return 0, fmt.Errorf("brightness must be 0..100 (got %q)", s)
	}
	if pct == 0 {
		return 0, nil
	}
	lvl := (pct-1)/20 + 1
	if lvl > 5 {
		lvl = 5
	}
	return uint8(lvl), nil
}

func ParseSpeed(s string) (Speed, error) {
	key := strings.ToLower(strings.TrimSpace(s))
	switch key {
	case "slow":
		return SpeedSlow, nil
	case "medium", "med":
		return SpeedMedium, nil
	case "fast":
		return SpeedFast, nil
	}
	pct, err := strconv.Atoi(key)
	if err != nil || pct < 0 || pct > 100 {
		return 0, fmt.Errorf("speed must be 0..100 or slow|medium|fast (got %q)", s)
	}
	switch {
	case pct <= 33:
		return SpeedSlow, nil
	case pct <= 66:
		return SpeedMedium, nil
	default:
		return SpeedFast, nil
	}
}

func ParseDirection(s string) (Direction, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "right", "0":
		return DirectionRight, nil
	case "left", "1":
		return DirectionLeft, nil
	default:
		return 0, fmt.Errorf("direction must be right|left (got %q)", s)
	}
}
