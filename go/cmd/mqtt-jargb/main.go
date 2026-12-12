package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/wiless/jargb/go/pkg/mysticlight"
)

type pahoPublisher struct {
	client  mqtt.Client
	timeout time.Duration
}

func (p *pahoPublisher) Publish(topic string, qos byte, retained bool, payload []byte) error {
	tok := p.client.Publish(topic, qos, retained, payload)
	if !tok.WaitTimeout(p.timeout) {
		return fmt.Errorf("mqtt publish timeout on %s", topic)
	}
	return tok.Error()
}

func envStr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func defaultJargbConfigDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "jargb")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "jargb")
	}
	return ""
}

func resolveDeviceIdentity(hostname, overrideID, overrideName string, meta DeviceMetadata) (deviceID, deviceName string) {
	deviceID = strings.TrimSpace(overrideID)
	if deviceID == "" {
		if meta.Serial != "" {
			deviceID = "jargb_" + SanitizeID(meta.Serial)
		} else {
			deviceID = fmt.Sprintf("jargb_%s_%d", SanitizeID(hostname), meta.Index)
		}
	}

	deviceName = strings.TrimSpace(overrideName)
	if deviceName == "" {
		if meta.Name != "" {
			deviceName = fmt.Sprintf("%s (%s)", meta.Name, hostname)
		} else {
			deviceName = fmt.Sprintf("MSI Mystic Light (%s)", hostname)
		}
	}
	return deviceID, deviceName
}

func main() {
	log.SetFlags(log.LstdFlags)

	envPath, envExplicit := findEnvFileArg(os.Args[1:])
	if err := loadEnvFile(envPath, envExplicit); err != nil {
		log.Fatalf("Failed to load env file %q: %v", envPath, err)
	}

	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "host"
	}

	_ = flag.String("env-file", ".env", "Path to .env file to load before reading defaults (empty disables)")
	broker := flag.String("broker", envStr("MQTT_BROKER", "tcp://localhost:1883"), "MQTT broker URL (env: MQTT_BROKER)")
	username := flag.String("username", envStr("MQTT_USERNAME", ""), "MQTT username (env: MQTT_USERNAME)")
	password := flag.String("password", envStr("MQTT_PASSWORD", ""), "MQTT password (env: MQTT_PASSWORD)")
	clientID := flag.String("client-id", envStr("MQTT_CLIENT_ID", "mqtt-jargb-"+SanitizeID(hostname)), "MQTT client ID (env: MQTT_CLIENT_ID)")
	discoveryPrefix := flag.String("discovery-prefix", envStr("MQTT_DISCOVERY_PREFIX", "homeassistant"), "Home Assistant MQTT discovery prefix (env: MQTT_DISCOVERY_PREFIX)")
	baseTopic := flag.String("base-topic", envStr("MQTT_BASE_TOPIC", "jargb"), "Base MQTT topic prefix (env: MQTT_BASE_TOPIC)")
	jargbBin := flag.String("jargb-bin", envStr("JARGB_BIN", "jargb"), "Path to jargb binary (env: JARGB_BIN)")
	configDir := flag.String("config-dir", envStr("JARGB_CONFIG_DIR", defaultJargbConfigDir()), "Directory containing zones.conf aliases (env: JARGB_CONFIG_DIR)")
	deviceSel := flag.String("device", envStr("JARGB_DEVICE", ""), "Device selector passed to jargb -d (env: JARGB_DEVICE)")
	deviceID := flag.String("device-id", envStr("MQTT_DEVICE_ID", ""), "Override MQTT/HA device ID (env: MQTT_DEVICE_ID)")
	deviceName := flag.String("device-name", envStr("MQTT_DEVICE_NAME", ""), "Override HA device display name (env: MQTT_DEVICE_NAME)")
	includeAll := flag.Bool("include-all", envBool("JARGB_INCLUDE_ALL", true), "Expose the 'all' global-sync zone alongside physical headers (env: JARGB_INCLUDE_ALL)")
	pollInterval := flag.Duration("poll-interval", envDuration("JARGB_POLL_INTERVAL", 30*time.Second), "Interval to poll hardware state via jargb; 0 disables (env: JARGB_POLL_INTERVAL)")
	persist := flag.Bool("persist", envBool("JARGB_PERSIST", false), "Pass --persist to jargb to write motherboard flash (env: JARGB_PERSIST)")
	jargbTimeout := flag.Duration("jargb-timeout", envDuration("JARGB_TIMEOUT", 5*time.Second), "Timeout for each jargb command invocation (env: JARGB_TIMEOUT)")
	verbose := flag.Bool("verbose", envBool("VERBOSE", false), "Enable verbose command logging (env: VERBOSE)")
	saveEnv := flag.Bool("save", false, "Print resolved/default environment variables in .env format and exit")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("mqtt-jargb %s\n", appVersion)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	runner := &ExecRunner{
		Binary:  *jargbBin,
		Device:  *deviceSel,
		Persist: *persist,
		Timeout: *jargbTimeout,
		Verbose: *verbose,
		Logger:  log.Printf,
	}

	if *saveEnv {
		var meta DeviceMetadata
		if strings.TrimSpace(*deviceID) == "" || strings.TrimSpace(*deviceName) == "" {
			discovered, err := runner.Discover(ctx)
			if err != nil {
				log.Printf("Note: device discovery unavailable (%v); using fallback device ID/name defaults", err)
			} else {
				meta = discovered
			}
		}
		resolvedDeviceID, resolvedDeviceName := resolveDeviceIdentity(hostname, *deviceID, *deviceName, meta)
		resolvedDeviceSel := strings.TrimSpace(*deviceSel)
		if resolvedDeviceSel == "" {
			resolvedDeviceSel = strconv.Itoa(meta.Index)
		}
		entries := []envEntry{
			{Key: "MQTT_BROKER", Value: *broker},
			{Key: "MQTT_USERNAME", Value: *username},
			{Key: "MQTT_PASSWORD", Value: *password},
			{Key: "MQTT_CLIENT_ID", Value: *clientID},
			{Key: "MQTT_DISCOVERY_PREFIX", Value: *discoveryPrefix},
			{Key: "MQTT_BASE_TOPIC", Value: *baseTopic},
			{Key: "JARGB_BIN", Value: *jargbBin},
			{Key: "JARGB_DEVICE", Value: resolvedDeviceSel},
			{Key: "MQTT_DEVICE_ID", Value: resolvedDeviceID},
			{Key: "MQTT_DEVICE_NAME", Value: resolvedDeviceName},
			{Key: "JARGB_INCLUDE_ALL", Value: strconv.FormatBool(*includeAll)},
			{Key: "JARGB_POLL_INTERVAL", Value: pollInterval.String()},
			{Key: "JARGB_PERSIST", Value: strconv.FormatBool(*persist)},
			{Key: "JARGB_TIMEOUT", Value: jargbTimeout.String()},
			{Key: "VERBOSE", Value: strconv.FormatBool(*verbose)},
		}
		fmt.Print(formatEnvFile(entries))
		return
	}

	log.Printf("Discovering MSI Mystic Light device via %s ...", *jargbBin)
	meta, err := runner.Discover(ctx)
	if err != nil {
		log.Fatalf("Device discovery failed: %v", err)
	}

	resolvedDeviceID, resolvedDeviceName := resolveDeviceIdentity(hostname, *deviceID, *deviceName, meta)

	var zoneAliases map[string]string
	if loadedAliases, aliasErr := mysticlight.LoadZoneAliases(*configDir); aliasErr != nil {
		log.Printf("Warning: failed to load zone aliases from %s: %v", *configDir, aliasErr)
	} else if len(loadedAliases) > 0 {
		zoneAliases = loadedAliases.ToStringMap()
	}

	bridgeCfg := BridgeConfig{
		DiscoveryPrefix: *discoveryPrefix,
		BaseTopic:       *baseTopic,
		DeviceID:        resolvedDeviceID,
		DeviceName:      resolvedDeviceName,
		IncludeAll:      *includeAll,
		PollInterval:    *pollInterval,
		Verbose:         *verbose,
		ZoneAliases:     zoneAliases,
	}

	pub := &pahoPublisher{timeout: 10 * time.Second}
	bridge := NewBridge(bridgeCfg, runner, pub, meta)

	zoneKeys := make([]string, 0, len(bridge.Zones()))
	for _, z := range bridge.Zones() {
		zoneKeys = append(zoneKeys, z.Key)
	}
	log.Printf("Discovered %q (serial=%q, location=%q), device_id=%q, zones=%v",
		meta.Name, meta.Serial, meta.Location, resolvedDeviceID, zoneKeys)

	// Serialize incoming MQTT commands on a worker goroutine so Paho's router never blocks.
	type mqttMsg struct {
		topic   string
		payload []byte
	}
	msgCh := make(chan mqttMsg, 64)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-msgCh:
				bridge.HandleMessage(ctx, m.topic, m.payload)
			}
		}
	}()

	opts := mqtt.NewClientOptions().
		AddBroker(*broker).
		SetClientID(*clientID).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(5 * time.Second).
		SetKeepAlive(30 * time.Second).
		SetOrderMatters(false).
		SetWill(bridge.availabilityTopic(), "offline", 1, true)

	if *username != "" {
		opts.SetUsername(*username)
		opts.SetPassword(*password)
	}

	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		log.Printf("MQTT connection lost: %v", err)
	})

	opts.SetOnConnectHandler(func(c mqtt.Client) {
		log.Printf("Connected to MQTT broker %s", *broker)

		filters := make(map[string]byte)
		for _, topic := range bridge.Subscriptions() {
			filters[topic] = 1
		}
		tok := c.SubscribeMultiple(filters, func(_ mqtt.Client, m mqtt.Message) {
			payload := make([]byte, len(m.Payload()))
			copy(payload, m.Payload())
			select {
			case msgCh <- mqttMsg{topic: m.Topic(), payload: payload}:
			default:
				log.Printf("Dropping MQTT message on %s: command queue full", m.Topic())
			}
		})
		if !tok.WaitTimeout(10 * time.Second) {
			log.Printf("MQTT subscribe timeout")
			return
		}
		if err := tok.Error(); err != nil {
			log.Printf("MQTT subscribe error: %v", err)
			return
		}

		// Refresh live state on reconnect before announcing online, ignoring non-fatal errors.
		if err := bridge.Refresh(ctx, false); err != nil && *verbose {
			log.Printf("State refresh on connect failed: %v", err)
		}
		if err := bridge.PublishOnline(); err != nil {
			log.Printf("Error publishing HA discovery/state: %v", err)
			return
		}
		log.Printf("Published Home Assistant discovery & state for %d zones", len(bridge.Zones()))
	})

	client := mqtt.NewClient(opts)
	pub.client = client

	tok := client.Connect()
	if !tok.WaitTimeout(15 * time.Second) {
		log.Fatalf("Timed out connecting to MQTT broker %s", *broker)
	}
	if err := tok.Error(); err != nil {
		log.Fatalf("Failed to connect to MQTT broker %s: %v", *broker, err)
	}

	go bridge.RunPollLoop(ctx)

	<-ctx.Done()
	log.Printf("Shutting down mqtt-jargb...")
	if err := bridge.PublishOffline(); err != nil {
		log.Printf("Error publishing offline availability: %v", err)
	}
	client.Disconnect(500)
}
