package main

import (
	"fmt"
	"math"
	"strings"
)

const appVersion = "0.1.0"

// HADevice describes the Home Assistant MQTT Discovery device block.
type HADevice struct {
	Identifiers  []string `json:"identifiers"`
	Name         string   `json:"name"`
	Manufacturer string   `json:"manufacturer"`
	Model        string   `json:"model"`
	SwVersion    string   `json:"sw_version"`
	SerialNumber string   `json:"serial_number,omitempty"`
}

// HALightConfig is the Home Assistant MQTT JSON Light discovery payload.
type HALightConfig struct {
	Schema              string   `json:"schema"`
	Name                string   `json:"name"`
	UniqueID            string   `json:"unique_id"`
	StateTopic          string   `json:"state_topic"`
	CommandTopic        string   `json:"command_topic"`
	AvailabilityTopic   string   `json:"availability_topic"`
	PayloadAvailable    string   `json:"payload_available"`
	PayloadNotAvailable string   `json:"payload_not_available"`
	Brightness          bool     `json:"brightness"`
	BrightnessScale     int      `json:"brightness_scale"`
	SupportedColorModes []string `json:"supported_color_modes"`
	Effect              bool     `json:"effect"`
	EffectList          []string `json:"effect_list"`
	Optimistic          bool     `json:"optimistic"`
	QoS                 byte     `json:"qos"`
	Device              HADevice `json:"device"`
}

// HASelectConfig is the Home Assistant MQTT Select discovery payload (speed, direction).
type HASelectConfig struct {
	Name                string   `json:"name"`
	UniqueID            string   `json:"unique_id"`
	StateTopic          string   `json:"state_topic"`
	CommandTopic        string   `json:"command_topic"`
	AvailabilityTopic   string   `json:"availability_topic"`
	PayloadAvailable    string   `json:"payload_available"`
	PayloadNotAvailable string   `json:"payload_not_available"`
	Options             []string `json:"options"`
	Icon                string   `json:"icon,omitempty"`
	Optimistic          bool     `json:"optimistic"`
	QoS                 byte     `json:"qos"`
	Device              HADevice `json:"device"`
}

// LightColor represents the RGB object in Home Assistant JSON light payloads.
type LightColor struct {
	R int `json:"r"`
	G int `json:"g"`
	B int `json:"b"`
}

// LightStatePayload is published to each zone's light state topic.
type LightStatePayload struct {
	State      string      `json:"state"`
	Brightness int         `json:"brightness"`
	ColorMode  string      `json:"color_mode"`
	Color      *LightColor `json:"color"`
	Effect     string      `json:"effect,omitempty"`
}

// LightCommandPayload is received on each zone's light command topic.
type LightCommandPayload struct {
	State      *string     `json:"state,omitempty"`
	Brightness *float64    `json:"brightness,omitempty"`
	Color      *LightColor `json:"color,omitempty"`
	Effect     *string     `json:"effect,omitempty"`
}

var (
	speedOptions     = []string{"slow", "medium", "fast"}
	directionOptions = []string{"right", "left"}
	defaultEffects   = []string{"Wave", "Steady", "Flame", "Breathing", "Color Ring", "Lightning", "Meteor", "Direct"}
)

// BuildEffectList constructs the Home Assistant effect list from `jargb -ld` modes (excluding Off).
func BuildEffectList(modes []string) []string {
	if len(modes) == 0 {
		out := make([]string, len(defaultEffects))
		copy(out, defaultEffects)
		return out
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(modes))
	for _, m := range modes {
		trimmed := strings.TrimSpace(m)
		if trimmed == "" || strings.EqualFold(trimmed, "off") {
			continue
		}
		display := trimmed
		if spec, ok := ResolveMode(trimmed); ok {
			display = spec.Display
		}
		if !seen[display] {
			seen[display] = true
			out = append(out, display)
		}
	}
	if len(out) == 0 {
		out = append(out, defaultEffects...)
	}
	return out
}

// BrightnessToPercent maps hardware brightness 0..5 to percentage 0..100.
func BrightnessToPercent(hw int) int {
	if hw <= 0 {
		return 0
	}
	if hw >= 5 {
		return 100
	}
	return hw * 20
}

// ClampPercent rounds and clamps a numeric brightness value to 0..100.
func ClampPercent(v float64) int {
	n := int(math.Round(v))
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}

func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// SanitizeID turns an arbitrary string (e.g. serial or hostname) into an MQTT/HA-safe identifier.
func SanitizeID(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	res := strings.Trim(sb.String(), "_-")
	if res == "" {
		return "default"
	}
	return res
}

// LightStateFromZone converts a parsed ZoneState into a Home Assistant JSON light state payload.
func LightStateFromZone(st ZoneState) LightStatePayload {
	p := LightStatePayload{
		State:      "OFF",
		Brightness: BrightnessToPercent(st.Brightness),
		ColorMode:  "rgb",
		Color: &LightColor{
			R: int(st.Colors[0].R),
			G: int(st.Colors[0].G),
			B: int(st.Colors[0].B),
		},
	}
	if st.IsOn() {
		p.State = "ON"
		if spec, ok := ResolveMode(st.ModeName); ok {
			p.Effect = spec.Display
		} else if st.ModeName != "" {
			p.Effect = st.ModeName
		}
	}
	return p
}

// Topic helpers

func (b *Bridge) availabilityTopic() string {
	return fmt.Sprintf("%s/%s/availability", b.cfg.BaseTopic, b.cfg.DeviceID)
}

func (b *Bridge) haStatusTopic() string {
	return fmt.Sprintf("%s/status", b.cfg.DiscoveryPrefix)
}

func (b *Bridge) lightDiscoveryTopic(zone string) string {
	return fmt.Sprintf("%s/light/%s/%s/config", b.cfg.DiscoveryPrefix, b.cfg.DeviceID, zone)
}

func (b *Bridge) lightStateTopic(zone string) string {
	return fmt.Sprintf("%s/%s/%s/light/state", b.cfg.BaseTopic, b.cfg.DeviceID, zone)
}

func (b *Bridge) lightCommandTopic(zone string) string {
	return fmt.Sprintf("%s/%s/%s/light/set", b.cfg.BaseTopic, b.cfg.DeviceID, zone)
}

func (b *Bridge) selectDiscoveryTopic(zone, attr string) string {
	return fmt.Sprintf("%s/select/%s/%s_%s/config", b.cfg.DiscoveryPrefix, b.cfg.DeviceID, zone, attr)
}

func (b *Bridge) selectStateTopic(zone, attr string) string {
	return fmt.Sprintf("%s/%s/%s/%s/state", b.cfg.BaseTopic, b.cfg.DeviceID, zone, attr)
}

func (b *Bridge) selectCommandTopic(zone, attr string) string {
	return fmt.Sprintf("%s/%s/%s/%s/set", b.cfg.BaseTopic, b.cfg.DeviceID, zone, attr)
}

func (b *Bridge) buildDeviceInfo() HADevice {
	model := b.meta.Description
	if model == "" {
		model = "MSI Mystic Light (0db0:0076)"
	}
	return HADevice{
		Identifiers:  []string{b.cfg.DeviceID},
		Name:         b.cfg.DeviceName,
		Manufacturer: "MSI",
		Model:        model,
		SwVersion:    "mqtt-jargb " + appVersion,
		SerialNumber: b.meta.Serial,
	}
}

func (b *Bridge) buildLightDiscovery(z ZoneDef) HALightConfig {
	return HALightConfig{
		Schema:              "json",
		Name:                z.Label,
		UniqueID:            fmt.Sprintf("%s_%s_light", b.cfg.DeviceID, z.Key),
		StateTopic:          b.lightStateTopic(z.Key),
		CommandTopic:        b.lightCommandTopic(z.Key),
		AvailabilityTopic:   b.availabilityTopic(),
		PayloadAvailable:    "online",
		PayloadNotAvailable: "offline",
		Brightness:          true,
		BrightnessScale:     100,
		SupportedColorModes: []string{"rgb"},
		Effect:              true,
		EffectList:          b.effects,
		Optimistic:          false,
		QoS:                 1,
		Device:              b.buildDeviceInfo(),
	}
}

func (b *Bridge) buildSpeedDiscovery(z ZoneDef) HASelectConfig {
	return HASelectConfig{
		Name:                z.Label + " Speed",
		UniqueID:            fmt.Sprintf("%s_%s_speed", b.cfg.DeviceID, z.Key),
		StateTopic:          b.selectStateTopic(z.Key, "speed"),
		CommandTopic:        b.selectCommandTopic(z.Key, "speed"),
		AvailabilityTopic:   b.availabilityTopic(),
		PayloadAvailable:    "online",
		PayloadNotAvailable: "offline",
		Options:             speedOptions,
		Icon:                "mdi:speedometer",
		Optimistic:          false,
		QoS:                 1,
		Device:              b.buildDeviceInfo(),
	}
}

func (b *Bridge) buildDirectionDiscovery(z ZoneDef) HASelectConfig {
	return HASelectConfig{
		Name:                z.Label + " Direction",
		UniqueID:            fmt.Sprintf("%s_%s_direction", b.cfg.DeviceID, z.Key),
		StateTopic:          b.selectStateTopic(z.Key, "direction"),
		CommandTopic:        b.selectCommandTopic(z.Key, "direction"),
		AvailabilityTopic:   b.availabilityTopic(),
		PayloadAvailable:    "online",
		PayloadNotAvailable: "offline",
		Options:             directionOptions,
		Icon:                "mdi:swap-horizontal",
		Optimistic:          false,
		QoS:                 1,
		Device:              b.buildDeviceInfo(),
	}
}
