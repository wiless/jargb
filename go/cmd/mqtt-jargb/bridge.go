package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// Publisher abstracts MQTT publishing for testability and decoupling from Paho.
type Publisher interface {
	Publish(topic string, qos byte, retained bool, payload []byte) error
}

// BridgeConfig controls MQTT topics, naming, and polling behavior.
type BridgeConfig struct {
	DiscoveryPrefix string
	BaseTopic       string
	DeviceID        string
	DeviceName      string
	IncludeAll      bool
	PollInterval    time.Duration
	Verbose         bool
	ZoneAliases     map[string]string
}

type activeMemory struct {
	ModeCLI    string
	UsePalette bool
}

type publishedSnapshot struct {
	lightJSON string
	speed     string
	direction string
}

// Bridge synchronizes an MSI Mystic Light device (via jargb) with Home Assistant over MQTT.
type Bridge struct {
	cfg     BridgeConfig
	runner  Runner
	pub     Publisher
	meta    DeviceMetadata
	zones   []ZoneDef
	zoneSet map[string]bool
	effects []string

	mu            sync.Mutex
	states        map[string]ZoneState
	lastActive    map[string]activeMemory
	lastPublished map[string]publishedSnapshot
}

// NewBridge initializes a Bridge from discovered device metadata.
func NewBridge(cfg BridgeConfig, runner Runner, pub Publisher, meta DeviceMetadata) *Bridge {
	cfg.DiscoveryPrefix = strings.Trim(cfg.DiscoveryPrefix, "/")
	if cfg.DiscoveryPrefix == "" {
		cfg.DiscoveryPrefix = "homeassistant"
	}
	cfg.BaseTopic = strings.Trim(cfg.BaseTopic, "/")
	if cfg.BaseTopic == "" {
		cfg.BaseTopic = "jargb"
	}

	zones := make([]ZoneDef, 0, len(meta.Zones)+1)
	zoneSet := make(map[string]bool)
	for _, z := range meta.Zones {
		if !zoneSet[z.Key] {
			zones = append(zones, z)
			zoneSet[z.Key] = true
		}
	}
	// Fallback if `Zones:` header was missing in output
	if len(zones) == 0 {
		defaults := []ZoneDef{
			{Key: "jargb1", Label: "JARGB 1"},
			{Key: "jargb2", Label: "JARGB 2"},
			{Key: "jargb3", Label: "JARGB 3"},
			{Key: "jaf", Label: "JAF"},
		}
		for _, z := range defaults {
			zones = append(zones, z)
			zoneSet[z.Key] = true
		}
	}
	if cfg.IncludeAll && !zoneSet["all"] {
		zones = append(zones, ZoneDef{Key: "all", Label: "All Zones"})
		zoneSet["all"] = true
	}

	// Apply user-configured zone aliases to display labels while keeping
	// canonical zone keys (jargb1..jaf) stable for MQTT topics and unique_ids.
	for i := range zones {
		if zones[i].Key == "all" {
			continue
		}
		if alias := strings.TrimSpace(meta.Aliases[zones[i].Key]); alias != "" {
			zones[i].Label = alias
		}
		if alias := strings.TrimSpace(cfg.ZoneAliases[zones[i].Key]); alias != "" {
			zones[i].Label = alias
		}
	}

	b := &Bridge{
		cfg:           cfg,
		runner:        runner,
		pub:           pub,
		meta:          meta,
		zones:         zones,
		zoneSet:       zoneSet,
		effects:       BuildEffectList(meta.Modes),
		states:        make(map[string]ZoneState),
		lastActive:    make(map[string]activeMemory),
		lastPublished: make(map[string]publishedSnapshot),
	}

	b.ingestStatesLocked(meta.States)
	return b
}

// Zones returns the ordered list of exposed zones.
func (b *Bridge) Zones() []ZoneDef {
	out := make([]ZoneDef, len(b.zones))
	copy(out, b.zones)
	return out
}

// Subscriptions returns all MQTT command and status topics this bridge needs to subscribe to.
func (b *Bridge) Subscriptions() []string {
	topics := []string{b.haStatusTopic()}
	for _, z := range b.zones {
		topics = append(topics,
			b.lightCommandTopic(z.Key),
			b.selectCommandTopic(z.Key, "speed"),
			b.selectCommandTopic(z.Key, "direction"),
		)
	}
	return topics
}

// PublishOnline announces discovery configs, online availability, and all current zone states.
func (b *Bridge) PublishOnline() error {
	if err := b.PublishDiscovery(); err != nil {
		return err
	}
	if err := b.pub.Publish(b.availabilityTopic(), 1, true, []byte("online")); err != nil {
		return fmt.Errorf("publish availability online: %w", err)
	}
	return b.PublishStates(true)
}

// PublishOffline publishes offline availability during graceful shutdown.
func (b *Bridge) PublishOffline() error {
	return b.pub.Publish(b.availabilityTopic(), 1, true, []byte("offline"))
}

// PublishDiscovery publishes Home Assistant MQTT Discovery payloads for every zone's light, speed, and direction.
func (b *Bridge) PublishDiscovery() error {
	for _, z := range b.zones {
		if err := b.publishJSON(b.lightDiscoveryTopic(z.Key), true, b.buildLightDiscovery(z)); err != nil {
			return fmt.Errorf("publish light discovery for %s: %w", z.Key, err)
		}
		if err := b.publishJSON(b.selectDiscoveryTopic(z.Key, "speed"), true, b.buildSpeedDiscovery(z)); err != nil {
			return fmt.Errorf("publish speed discovery for %s: %w", z.Key, err)
		}
		if err := b.publishJSON(b.selectDiscoveryTopic(z.Key, "direction"), true, b.buildDirectionDiscovery(z)); err != nil {
			return fmt.Errorf("publish direction discovery for %s: %w", z.Key, err)
		}
	}
	return nil
}

// PublishStates publishes current state for all zones. When force is false, only changed entities are published.
func (b *Bridge) PublishStates(force bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.publishStatesLocked(force)
}

func (b *Bridge) publishStatesLocked(force bool) error {
	var firstErr error
	for _, z := range b.zones {
		st, ok := b.states[z.Key]
		if !ok {
			st = DefaultZoneState(z.Key)
		}

		lightPayload, err := json.Marshal(LightStateFromZone(st))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		lightStr := string(lightPayload)

		speed := normalizeSpeed(st.Speed)
		if speed == "" {
			speed = "medium"
		}
		dir := normalizeDirection(st.Direction)
		if dir == "" {
			dir = "right"
		}

		prev, hasPrev := b.lastPublished[z.Key]

		if force || !hasPrev || prev.lightJSON != lightStr {
			if err := b.pub.Publish(b.lightStateTopic(z.Key), 1, true, lightPayload); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				prev.lightJSON = lightStr
			}
		}

		if force || !hasPrev || prev.speed != speed {
			if err := b.pub.Publish(b.selectStateTopic(z.Key, "speed"), 1, true, []byte(speed)); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				prev.speed = speed
			}
		}

		if force || !hasPrev || prev.direction != dir {
			if err := b.pub.Publish(b.selectStateTopic(z.Key, "direction"), 1, true, []byte(dir)); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				prev.direction = dir
			}
		}

		b.lastPublished[z.Key] = prev
	}
	return firstErr
}

func (b *Bridge) ingestStatesLocked(fresh map[string]ZoneState) {
	for _, z := range b.zones {
		st, ok := fresh[z.Key]
		if !ok {
			if existing, has := b.states[z.Key]; has {
				// If a previously known slot disappeared from Report50 output, it became all-zero (Off).
				existing.ModeHex = 0
				existing.ModeName = "Off"
				st = existing
			} else {
				st = DefaultZoneState(z.Key)
			}
		}
		b.states[z.Key] = st
		if st.IsOn() {
			if spec, ok := ResolveMode(st.ModeName); ok && spec.CLI != "off" {
				b.lastActive[z.Key] = activeMemory{
					ModeCLI:    spec.CLI,
					UsePalette: st.UsePalette,
				}
			}
		}
	}
}

// Refresh queries hardware state via jargb and publishes any changes.
func (b *Bridge) Refresh(ctx context.Context, forcePublish bool) error {
	fresh, err := b.runner.QueryState(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ingestStatesLocked(fresh)
	return b.publishStatesLocked(forcePublish)
}

// HandleMessage routes an incoming MQTT message to the appropriate handler.
func (b *Bridge) HandleMessage(ctx context.Context, topic string, payload []byte) {
	if topic == b.haStatusTopic() {
		if strings.EqualFold(strings.TrimSpace(string(payload)), "online") {
			log.Printf("Home Assistant came online; republishing discovery and states")
			if err := b.PublishOnline(); err != nil {
				log.Printf("Error republishing on HA birth: %v", err)
			}
		}
		return
	}

	prefix := b.cfg.BaseTopic + "/" + b.cfg.DeviceID + "/"
	rest, ok := strings.CutPrefix(topic, prefix)
	if !ok {
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || parts[2] != "set" {
		return
	}
	zoneKey, attr := parts[0], parts[1]
	if !b.zoneSet[zoneKey] {
		log.Printf("Ignoring command for unknown zone %q (topic %s)", zoneKey, topic)
		return
	}

	var err error
	switch attr {
	case "light":
		err = b.HandleLightCommand(ctx, zoneKey, payload)
	case "speed":
		err = b.HandleSpeedCommand(ctx, zoneKey, payload)
	case "direction":
		err = b.HandleDirectionCommand(ctx, zoneKey, payload)
	default:
		return
	}
	if err != nil {
		log.Printf("Error handling %s command for zone %s: %v", attr, zoneKey, err)
	}
}

// HandleLightCommand processes a Home Assistant JSON light command for a zone.
func (b *Bridge) HandleLightCommand(ctx context.Context, zoneKey string, payload []byte) error {
	var cmd LightCommandPayload
	if err := json.Unmarshal(payload, &cmd); err != nil {
		return fmt.Errorf("invalid light JSON payload %q: %w", string(payload), err)
	}

	b.mu.Lock()
	cur, hasCur := b.states[zoneKey]
	if !hasCur {
		cur = DefaultZoneState(zoneKey)
	}
	mem := b.lastActive[zoneKey]
	b.mu.Unlock()

	args, noop, err := buildLightArgs(zoneKey, cur, mem, cmd)
	if err != nil {
		return err
	}
	if noop {
		return b.PublishStates(true)
	}

	if b.cfg.Verbose {
		log.Printf("zone=%s light cmd=%s -> jargb %s", zoneKey, strings.TrimSpace(string(payload)), strings.Join(args, " "))
	}

	fresh, err := b.runner.Apply(ctx, args)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ingestStatesLocked(fresh)
	return b.publishStatesLocked(false)
}

func buildLightArgs(zoneKey string, cur ZoneState, mem activeMemory, cmd LightCommandPayload) (args []string, noop bool, err error) {
	if cmd.State != nil && strings.EqualFold(strings.TrimSpace(*cmd.State), "OFF") {
		return []string{"-z", zoneKey, "-m", "off"}, false, nil
	}

	args = []string{"-z", zoneKey}

	switch {
	case cmd.Effect != nil:
		spec, ok := ResolveMode(*cmd.Effect)
		if !ok {
			return nil, false, fmt.Errorf("unsupported effect/mode %q", *cmd.Effect)
		}
		args = append(args, "-m", spec.CLI)
		// When explicitly selecting a palette-based mode without a new color, ensure palette stays active.
		if cmd.Color == nil && spec.PrefersPalette && spec.CLI != "off" {
			args = append(args, "--palette")
		}
	case !cur.IsOn():
		// Transitioning OFF -> ON: restore previous active mode (or default to steady).
		restoreMode := mem.ModeCLI
		restorePalette := mem.UsePalette
		if restoreMode == "" || restoreMode == "off" {
			restoreMode = "steady"
			restorePalette = true
		}
		args = append(args, "-m", restoreMode)
		if cmd.Color == nil && restorePalette {
			args = append(args, "--palette")
		}
	case cmd.Color != nil:
		// Zone is already ON and user picked a new color: keep the current mode
		// instead of letting jargb default to `steady`.
		if spec, ok := ResolveMode(cur.ModeName); ok && spec.CLI != "off" {
			args = append(args, "-m", spec.CLI)
		}
	}

	if cmd.Color != nil {
		hexColor := RGB{
			R: clampByte(cmd.Color.R),
			G: clampByte(cmd.Color.G),
			B: clampByte(cmd.Color.B),
		}.Hex()
		args = append(args, "-c", hexColor)
	}

	if cmd.Brightness != nil {
		pct := ClampPercent(*cmd.Brightness)
		args = append(args, "-b", fmt.Sprintf("%d", pct))
	}

	if len(args) == 2 {
		// e.g. {"state":"ON"} when zone is already ON with no attribute changes
		return nil, true, nil
	}
	return args, false, nil
}

// HandleSpeedCommand processes a speed select command (slow | medium | fast).
func (b *Bridge) HandleSpeedCommand(ctx context.Context, zoneKey string, payload []byte) error {
	speed := normalizeSpeed(string(payload))
	if speed == "" {
		return fmt.Errorf("invalid speed %q (expected slow, medium, or fast)", strings.TrimSpace(string(payload)))
	}
	args := []string{"-z", zoneKey, "-s", speed}
	if b.cfg.Verbose {
		log.Printf("zone=%s speed=%s -> jargb %s", zoneKey, speed, strings.Join(args, " "))
	}
	fresh, err := b.runner.Apply(ctx, args)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ingestStatesLocked(fresh)
	return b.publishStatesLocked(false)
}

// HandleDirectionCommand processes a direction select command (right | left).
func (b *Bridge) HandleDirectionCommand(ctx context.Context, zoneKey string, payload []byte) error {
	dir := normalizeDirection(string(payload))
	if dir == "" {
		return fmt.Errorf("invalid direction %q (expected right or left)", strings.TrimSpace(string(payload)))
	}
	args := []string{"-z", zoneKey, "--direction", dir}
	if b.cfg.Verbose {
		log.Printf("zone=%s direction=%s -> jargb %s", zoneKey, dir, strings.Join(args, " "))
	}
	fresh, err := b.runner.Apply(ctx, args)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ingestStatesLocked(fresh)
	return b.publishStatesLocked(false)
}

func (b *Bridge) publishJSON(topic string, retained bool, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.pub.Publish(topic, 1, retained, data)
}

// RunPollLoop periodically queries jargb to keep HA synced with external CLI changes.
func (b *Bridge) RunPollLoop(ctx context.Context) {
	if b.cfg.PollInterval <= 0 {
		return
	}
	ticker := time.NewTicker(b.cfg.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := b.Refresh(ctx, false); err != nil {
				log.Printf("Periodic state poll failed: %v", err)
			}
		}
	}
}

func normalizeSpeed(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "slow":
		return "slow"
	case "medium", "med":
		return "medium"
	case "fast":
		return "fast"
	default:
		return ""
	}
}

func normalizeDirection(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "right":
		return "right"
	case "left":
		return "left"
	default:
		return ""
	}
}
