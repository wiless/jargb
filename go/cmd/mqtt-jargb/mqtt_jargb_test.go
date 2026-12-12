package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const sampleDetailedOutput = `0: MSI MYSTIC LIGHT
  Type:           Motherboard
  Description:    MSI Mystic Light Device (0db0:0076, Report 0x50)
  Location:       HID: /dev/hidraw3
  Serial:         7E8124052901
  Modes:          Off Wave Steady Flame Breathing 'Color Ring' Lightning Meteor Direct
  Zones:          'JARGB 1' 'JARGB 2' 'JARGB 3' JAF
  Current State:
  Report 0x50 (len=290, persist=0):
    jargb1 (slot  0) | mode=0x04 (Breathing ) | pal(1)  #00aaff,#00aaff,#00aaff,#00aaff | spd=medium bri=5/5 dir=right sync=0 | leds=8
    jargb2 (slot  1) | mode=0x01 (Wave      ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=fast   bri=4/5 dir=left  sync=0 | leds=8
    jargb3 (slot  2) | mode=0x08 (Meteor    ) | pal(2)  #00ffff,#000000,#000000,#000000 | spd=slow   bri=3/5 dir=right sync=0 | leds=8
    all    (slot 17) | mode=0x01 (Wave      ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=medium bri=5/5 dir=right sync=0 | leds=0
`

func TestParseDetailedOutput(t *testing.T) {
	devices, err := ParseDetailedOutput(sampleDetailedOutput)
	if err != nil {
		t.Fatalf("ParseDetailedOutput failed: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devices))
	}
	d := devices[0]
	if d.Name != "MSI MYSTIC LIGHT" {
		t.Errorf("Name = %q, want MSI MYSTIC LIGHT", d.Name)
	}
	if d.Serial != "7E8124052901" {
		t.Errorf("Serial = %q, want 7E8124052901", d.Serial)
	}
	wantZones := []ZoneDef{
		{Key: "jargb1", Label: "JARGB 1"},
		{Key: "jargb2", Label: "JARGB 2"},
		{Key: "jargb3", Label: "JARGB 3"},
		{Key: "jaf", Label: "JAF"},
	}
	if !reflect.DeepEqual(d.Zones, wantZones) {
		t.Errorf("Zones = %+v, want %+v", d.Zones, wantZones)
	}
	if len(d.Modes) != 9 || d.Modes[5] != "Color Ring" {
		t.Errorf("Modes = %+v", d.Modes)
	}

	s1, ok := d.States["jargb1"]
	if !ok {
		t.Fatalf("missing jargb1 state")
	}
	if s1.ModeHex != 0x04 || s1.ModeName != "Breathing" || !s1.UsePalette || s1.ColorCount != 1 {
		t.Errorf("unexpected jargb1 mode/palette: %+v", s1)
	}
	if s1.Colors[0] != (RGB{0x00, 0xAA, 0xFF}) || s1.Speed != "medium" || s1.Brightness != 5 || s1.Direction != "right" {
		t.Errorf("unexpected jargb1 details: %+v", s1)
	}

	s2 := d.States["jargb2"]
	if s2.UsePalette || s2.Speed != "fast" || s2.Brightness != 4 || s2.Direction != "left" {
		t.Errorf("unexpected jargb2 details: %+v", s2)
	}

	// jaf was omitted (empty slot) in sampleDetailedOutput; verify it wasn't falsely fabricated by parser
	if _, exists := d.States["jaf"]; exists {
		t.Errorf("did not expect jaf in raw parsed states")
	}
}

type fakePublisher struct {
	mu       sync.Mutex
	messages map[string][]byte
	count    int
}

func newFakePublisher() *fakePublisher {
	return &fakePublisher{messages: make(map[string][]byte)}
}

func (f *fakePublisher) Publish(topic string, _ byte, _ bool, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]byte, len(payload))
	copy(cp, payload)
	f.messages[topic] = cp
	f.count++
	return nil
}

type fakeRunner struct {
	mu          sync.Mutex
	calls       [][]string
	nextStates  map[string]ZoneState
	queryStates map[string]ZoneState
}

func (f *fakeRunner) Discover(_ context.Context) (DeviceMetadata, error) {
	devs, err := ParseDetailedOutput(sampleDetailedOutput)
	if err != nil {
		return DeviceMetadata{}, err
	}
	return devs[0], nil
}

func (f *fakeRunner) QueryState(_ context.Context) (map[string]ZoneState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queryStates, nil
}

func (f *fakeRunner) Apply(_ context.Context, args []string) (map[string]ZoneState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]string, len(args))
	copy(cp, args)
	f.calls = append(f.calls, cp)
	return f.nextStates, nil
}

func TestBridgeDiscoveryAndCommands(t *testing.T) {
	devs, err := ParseDetailedOutput(sampleDetailedOutput)
	if err != nil {
		t.Fatal(err)
	}
	meta := devs[0]

	runner := &fakeRunner{nextStates: make(map[string]ZoneState)}
	for k, v := range meta.States {
		runner.nextStates[k] = v
	}
	pub := newFakePublisher()

	cfg := BridgeConfig{
		DiscoveryPrefix: "homeassistant",
		BaseTopic:       "jargb",
		DeviceID:        "jargb_7e8124052901",
		DeviceName:      "MSI Mystic Light (pc)",
		IncludeAll:      true,
	}
	b := NewBridge(cfg, runner, pub, meta)

	if err := b.PublishOnline(); err != nil {
		t.Fatalf("PublishOnline failed: %v", err)
	}

	// Verify discovery for all 5 zones (4 physical + all)
	for _, z := range []string{"jargb1", "jargb2", "jargb3", "jaf", "all"} {
		lightTopic := "homeassistant/light/jargb_7e8124052901/" + z + "/config"
		raw, ok := pub.messages[lightTopic]
		if !ok {
			t.Fatalf("missing light discovery topic %s", lightTopic)
		}
		var lc HALightConfig
		if err := json.Unmarshal(raw, &lc); err != nil {
			t.Fatalf("invalid light discovery json for %s: %v", z, err)
		}
		if lc.Schema != "json" || !lc.Brightness || lc.BrightnessScale != 100 || !lc.Effect {
			t.Errorf("unexpected light config for %s: %+v", z, lc)
		}
		if len(lc.SupportedColorModes) != 1 || lc.SupportedColorModes[0] != "rgb" {
			t.Errorf("unexpected color modes for %s: %+v", z, lc.SupportedColorModes)
		}
		if _, ok := pub.messages["homeassistant/select/jargb_7e8124052901/"+z+"_speed/config"]; !ok {
			t.Errorf("missing speed discovery for %s", z)
		}
		if _, ok := pub.messages["homeassistant/select/jargb_7e8124052901/"+z+"_direction/config"]; !ok {
			t.Errorf("missing direction discovery for %s", z)
		}
	}

	if string(pub.messages["jargb/jargb_7e8124052901/availability"]) != "online" {
		t.Errorf("availability = %q, want online", string(pub.messages["jargb/jargb_7e8124052901/availability"]))
	}

	// Verify jaf defaulted to OFF state when omitted from Report50
	var jafState LightStatePayload
	if err := json.Unmarshal(pub.messages["jargb/jargb_7e8124052901/jaf/light/state"], &jafState); err != nil {
		t.Fatalf("unmarshal jaf state: %v", err)
	}
	if jafState.State != "OFF" {
		t.Errorf("jaf initial state = %q, want OFF", jafState.State)
	}

	// 1. Change color on jargb1 (currently Breathing): must preserve -m breathing!
	ctx := context.Background()
	st1 := runner.nextStates["jargb1"]
	st1.Colors[0] = RGB{0xFF, 0x00, 0x80}
	runner.nextStates["jargb1"] = st1
	if err := b.HandleLightCommand(ctx, "jargb1", []byte(`{"state":"ON","color":{"r":255,"g":0,"b":128}}`)); err != nil {
		t.Fatalf("HandleLightCommand color failed: %v", err)
	}
	wantArgs := []string{"-z", "jargb1", "-m", "breathing", "-c", "ff0080"}
	if got := runner.calls[len(runner.calls)-1]; !reflect.DeepEqual(got, wantArgs) {
		t.Errorf("color cmd args = %v, want %v", got, wantArgs)
	}

	// 2. Turn jargb1 OFF
	st1.ModeHex = 0
	st1.ModeName = "Off"
	runner.nextStates["jargb1"] = st1
	if err := b.HandleLightCommand(ctx, "jargb1", []byte(`{"state":"OFF"}`)); err != nil {
		t.Fatalf("HandleLightCommand off failed: %v", err)
	}
	wantArgs = []string{"-z", "jargb1", "-m", "off"}
	if got := runner.calls[len(runner.calls)-1]; !reflect.DeepEqual(got, wantArgs) {
		t.Errorf("off cmd args = %v, want %v", got, wantArgs)
	}

	// 3. Turn jargb1 back ON: must restore Breathing + --palette!
	st1.ModeHex = 0x04
	st1.ModeName = "Breathing"
	runner.nextStates["jargb1"] = st1
	if err := b.HandleLightCommand(ctx, "jargb1", []byte(`{"state":"ON"}`)); err != nil {
		t.Fatalf("HandleLightCommand restore failed: %v", err)
	}
	wantArgs = []string{"-z", "jargb1", "-m", "breathing", "--palette"}
	if got := runner.calls[len(runner.calls)-1]; !reflect.DeepEqual(got, wantArgs) {
		t.Errorf("restore cmd args = %v, want %v", got, wantArgs)
	}

	// 4. Select Color Ring + brightness 60 on jargb2
	if err := b.HandleLightCommand(ctx, "jargb2", []byte(`{"state":"ON","effect":"Color Ring","brightness":60}`)); err != nil {
		t.Fatalf("HandleLightCommand effect+brightness failed: %v", err)
	}
	wantArgs = []string{"-z", "jargb2", "-m", "color-ring", "-b", "60"}
	if got := runner.calls[len(runner.calls)-1]; !reflect.DeepEqual(got, wantArgs) {
		t.Errorf("effect+brightness args = %v, want %v", got, wantArgs)
	}

	// 5. Speed & Direction commands
	if err := b.HandleSpeedCommand(ctx, "jargb3", []byte("fast")); err != nil {
		t.Fatalf("HandleSpeedCommand failed: %v", err)
	}
	if got := runner.calls[len(runner.calls)-1]; !reflect.DeepEqual(got, []string{"-z", "jargb3", "-s", "fast"}) {
		t.Errorf("speed args = %v", got)
	}

	if err := b.HandleDirectionCommand(ctx, "jargb3", []byte("left")); err != nil {
		t.Fatalf("HandleDirectionCommand failed: %v", err)
	}
	if got := runner.calls[len(runner.calls)-1]; !reflect.DeepEqual(got, []string{"-z", "jargb3", "--direction", "left"}) {
		t.Errorf("direction args = %v", got)
	}
}

func TestExecRunnerWithStubBinary(t *testing.T) {
	dir := t.TempDir()
	logFile := filepath.Join(dir, "args.log")
	script := filepath.Join(dir, "jargb")

	content := `#!/bin/sh
echo "$@" >> "` + logFile + `"
if [ "$1" = "-ld" ]; then
cat <<'EOF'
0: MSI MYSTIC LIGHT
  Type:           Motherboard
  Description:    MSI Mystic Light Device (0db0:0076, Report 0x50)
  Location:       HID: /dev/hidraw3
  Serial:         7E8124052901
  Modes:          Off Wave Steady Flame Breathing 'Color Ring' Lightning Meteor Direct
  Zones:          'JARGB 1' 'JARGB 2' 'JARGB 3' JAF
  Current State:
  Report 0x50 (len=290, persist=0):
    jargb1 (slot  0) | mode=0x02 (Steady    ) | pal(1)  #ff0000,#ff0000,#ff0000,#ff0000 | spd=medium bri=5/5 dir=right sync=0 | leds=8
EOF
exit 0
fi
cat <<'EOF'
Device: /dev/hidraw3 (MSI MYSTIC LIGHT)
Report 0x50 (len=290, persist=0):
  jargb1 (slot  0) | mode=0x08 (Meteor    ) | pal(1)  #00ffff,#00ffff,#00ffff,#00ffff | spd=fast   bri=4/5 dir=left  sync=0 | leds=8
Wrote 290 bytes (persist=false).
EOF
`
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}

	runner := &ExecRunner{
		Binary:  script,
		Timeout: 3 * time.Second,
	}

	ctx := context.Background()
	meta, err := runner.Discover(ctx)
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if meta.Serial != "7E8124052901" || len(meta.Zones) != 4 {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	states, err := runner.Apply(ctx, []string{"-z", "jargb1", "-m", "meteor", "-c", "00ffff", "-s", "fast", "-b", "80", "--direction", "left"})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	s := states["jargb1"]
	if s.ModeName != "Meteor" || s.Colors[0].Hex() != "00ffff" || s.Speed != "fast" || s.Brightness != 4 || s.Direction != "left" {
		t.Fatalf("unexpected applied state: %+v", s)
	}

	// Verify QueryState always passes -d 0 so jargb doesn't print help
	if _, err := runner.QueryState(ctx); err != nil {
		t.Fatalf("QueryState failed: %v", err)
	}
	logged, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 invocations, got %d: %v", len(lines), lines)
	}
	if lines[0] != "-ld" || lines[2] != "-d 0" {
		t.Errorf("unexpected invocations: %v", lines)
	}
}

func TestParseDotEnv(t *testing.T) {
	input := `
# comment line
MQTT_BROKER=tcp://192.168.1.50:1883 # inline comment
export MQTT_USERNAME=ha_user
MQTT_PASSWORD="p@ss #1 \"quoted\" \\end"
MQTT_DEVICE_NAME='MSI Board (Desk)' # trailing comment
JARGB_DEVICE=
`
	got, err := parseDotEnv(strings.NewReader(input))
	if err != nil {
		t.Fatalf("parseDotEnv failed: %v", err)
	}
	want := map[string]string{
		"MQTT_BROKER":      "tcp://192.168.1.50:1883",
		"MQTT_USERNAME":    "ha_user",
		"MQTT_PASSWORD":    `p@ss #1 "quoted" \end`,
		"MQTT_DEVICE_NAME": "MSI Board (Desk)",
		"JARGB_DEVICE":     "",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseDotEnv =\n%#v\nwant:\n%#v", got, want)
	}
}

func TestLoadEnvFilePrecedence(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("TEST_JARGB_A=from_file\nTEST_JARGB_B=from_file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TEST_JARGB_A", "from_process")
	os.Unsetenv("TEST_JARGB_B")
	t.Cleanup(func() { os.Unsetenv("TEST_JARGB_B") })

	if err := loadEnvFile(envPath, true); err != nil {
		t.Fatalf("loadEnvFile failed: %v", err)
	}
	if got := os.Getenv("TEST_JARGB_A"); got != "from_process" {
		t.Errorf("TEST_JARGB_A = %q, want from_process", got)
	}
	if got := os.Getenv("TEST_JARGB_B"); got != "from_file" {
		t.Errorf("TEST_JARGB_B = %q, want from_file", got)
	}

	// Missing default .env is ignored; missing explicit path errors.
	missing := filepath.Join(dir, "does-not-exist.env")
	if err := loadEnvFile(missing, false); err != nil {
		t.Errorf("expected nil for missing implicit env file, got %v", err)
	}
	if err := loadEnvFile(missing, true); err == nil {
		t.Errorf("expected error for missing explicit env file")
	}
}

func TestFindEnvFileArg(t *testing.T) {
	cases := []struct {
		args     []string
		wantPath string
		wantExp  bool
	}{
		{nil, ".env", false},
		{[]string{"-save"}, ".env", false},
		{[]string{"-env-file", "custom.env"}, "custom.env", true},
		{[]string{"--env-file=other.env"}, "other.env", true},
		{[]string{"-env-file="}, "", true},
		{[]string{"--", "-env-file", "ignored.env"}, ".env", false},
	}
	for _, tc := range cases {
		gotPath, gotExp := findEnvFileArg(tc.args)
		if gotPath != tc.wantPath || gotExp != tc.wantExp {
			t.Errorf("findEnvFileArg(%v) = (%q, %v), want (%q, %v)", tc.args, gotPath, gotExp, tc.wantPath, tc.wantExp)
		}
	}
}

func TestFormatEnvFileRoundTrip(t *testing.T) {
	entries := []envEntry{
		{Key: "MQTT_BROKER", Value: "tcp://localhost:1883"},
		{Key: "MQTT_USERNAME", Value: ""},
		{Key: "MQTT_PASSWORD", Value: `s3cr#t "pass" \1`},
		{Key: "MQTT_DEVICE_NAME", Value: "MSI Mystic Light (pc)"},
		{Key: "JARGB_INCLUDE_ALL", Value: "true"},
	}
	formatted := formatEnvFile(entries)
	parsed, err := parseDotEnv(strings.NewReader(formatted))
	if err != nil {
		t.Fatalf("round-trip parse failed: %v\noutput:\n%s", err, formatted)
	}
	for _, e := range entries {
		if got := parsed[e.Key]; got != e.Value {
			t.Errorf("round-trip %s = %q, want %q", e.Key, got, e.Value)
		}
	}
}

func TestResolveDeviceIdentity(t *testing.T) {
	id, name := resolveDeviceIdentity("workstation", "", "", DeviceMetadata{
		Index:  0,
		Name:   "MSI MYSTIC LIGHT",
		Serial: "7E8124052901",
	})
	if id != "jargb_7e8124052901" || name != "MSI MYSTIC LIGHT (workstation)" {
		t.Errorf("with discovery = (%q, %q)", id, name)
	}

	id, name = resolveDeviceIdentity("workstation", "", "", DeviceMetadata{})
	if id != "jargb_workstation_0" || name != "MSI Mystic Light (workstation)" {
		t.Errorf("fallback = (%q, %q)", id, name)
	}

	id, name = resolveDeviceIdentity("workstation", "custom_id", "Custom Name", DeviceMetadata{
		Name:   "MSI MYSTIC LIGHT",
		Serial: "7E8124052901",
	})
	if id != "custom_id" || name != "Custom Name" {
		t.Errorf("override = (%q, %q)", id, name)
	}
}

func TestZoneAliasesInDetailedOutputAndBridge(t *testing.T) {
	sample := `0: MSI MYSTIC LIGHT
  Type:           Motherboard
  Description:    MSI Mystic Light Device (0db0:0076, Report 0x50)
  Location:       HID: /dev/hidraw4
  Serial:         7E8125032101
  Modes:          Off Wave Steady Breathing
  Zones:          'JARGB 1' 'JARGB 2' 'JARGB 3' JAF
  Aliases:        jargb1=GPU Bar, jargb2=Side Fans
  Current State:
  Report 0x50 (len=290, persist=0):
    jargb1 (slot  0) | mode=0x04 (Breathing ) | pal(1)  #00aaff,#00aaff,#00aaff,#00aaff | spd=medium bri=5/5 dir=right sync=0 | leds=10 [GPU Bar]
    jargb2 (slot  1) | mode=0x01 (Wave      ) | rainbow #ff0000,#00ff00,#0000ff,#ffffff | spd=medium bri=5/5 dir=right sync=0 | leds=8 [Side Fans]
`
	devices, err := ParseDetailedOutput(sample)
	if err != nil {
		t.Fatalf("ParseDetailedOutput error = %v", err)
	}
	meta := devices[0]
	if meta.Aliases["jargb1"] != "GPU Bar" || meta.Aliases["jargb2"] != "Side Fans" {
		t.Fatalf("unexpected meta.Aliases: %#v", meta.Aliases)
	}
	if meta.States["jargb1"].LEDs != 10 {
		t.Fatalf("expected jargb1 leds=10 with alias suffix, got %d", meta.States["jargb1"].LEDs)
	}

	bridge := NewBridge(BridgeConfig{
		DeviceID:    "jargb_test",
		DeviceName:  "Test PC",
		IncludeAll:  true,
		ZoneAliases: map[string]string{"jargb3": "Rear Fan"},
	}, nil, nil, meta)

	labels := make(map[string]string)
	for _, z := range bridge.Zones() {
		labels[z.Key] = z.Label
	}
	if labels["jargb1"] != "GPU Bar" {
		t.Errorf("jargb1 label = %q, want GPU Bar", labels["jargb1"])
	}
	if labels["jargb2"] != "Side Fans" {
		t.Errorf("jargb2 label = %q, want Side Fans", labels["jargb2"])
	}
	if labels["jargb3"] != "Rear Fan" {
		t.Errorf("jargb3 label = %q, want Rear Fan", labels["jargb3"])
	}
	if labels["jaf"] != "JAF" {
		t.Errorf("jaf label = %q, want JAF", labels["jaf"])
	}
}
