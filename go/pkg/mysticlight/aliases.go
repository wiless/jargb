package mysticlight

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ZonesConfigFilename is the JSON-formatted config file stored in the jargb
// config directory (e.g. ~/.config/jargb/zones.conf). Using the .conf extension
// ensures `jargb -lp` (*.json) never lists zone aliases as a lighting profile.
const ZonesConfigFilename = "zones.conf"

// ZoneAliases maps physical header [Zone] values (jargb1..jargb3, jaf) to
// user-defined friendly names / CLI aliases (e.g. "GPU Bar", "side-fans").
type ZoneAliases map[Zone]string

// IsPhysicalZone reports whether z is one of the 4 physical motherboard headers.
func IsPhysicalZone(z Zone) bool {
	return z == ZoneJARGB1 || z == ZoneJARGB2 || z == ZoneJARGB3 || z == ZoneJAF
}

// NormalizeAliasKey normalizes a zone alias for case-, space-, hyphen-, and
// underscore-insensitive matching (e.g. "GPU Bar" and "gpu-bar" -> "gpubar").
func NormalizeAliasKey(s string) string {
	return strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(s)))
}

// Set assigns or clears (when alias is empty) a user alias for a physical zone.
// It rejects collisions with built-in zone names or other zones' aliases.
func (a ZoneAliases) Set(zone Zone, alias string) error {
	if !IsPhysicalZone(zone) {
		return fmt.Errorf("aliases are only supported for physical headers (jargb1..jargb3, jaf); got %q", zone.String())
	}
	trimmed := strings.TrimSpace(alias)
	if trimmed == "" {
		delete(a, zone)
		return nil
	}
	norm := NormalizeAliasKey(trimmed)
	if norm == "" {
		return fmt.Errorf("alias %q must contain at least one non-separator character", alias)
	}
	if _, err := ParseZone(trimmed); err == nil {
		return fmt.Errorf("alias %q conflicts with built-in zone name", trimmed)
	}
	if _, err := ParseZone(norm); err == nil {
		return fmt.Errorf("alias %q conflicts with built-in zone name", trimmed)
	}
	for otherZone, otherAlias := range a {
		if otherZone == zone {
			continue
		}
		if NormalizeAliasKey(otherAlias) == norm {
			return fmt.Errorf("alias %q is already assigned to %s", trimmed, otherZone.String())
		}
	}
	a[zone] = trimmed
	return nil
}

// Resolve resolves either a built-in zone name or a configured user alias.
func (a ZoneAliases) Resolve(s string) (Zone, error) {
	return ParseZoneWithAliases(s, a)
}

// FormatSummary returns a compact comma-separated list like "jargb1=GPU Bar, jargb2=Side Fans".
func (a ZoneAliases) FormatSummary() string {
	var parts []string
	for _, idx := range ActiveZoneSlots {
		z := Zone(idx)
		if name := strings.TrimSpace(a[z]); name != "" {
			parts = append(parts, fmt.Sprintf("%s=%s", z.String(), name))
		}
	}
	return strings.Join(parts, ", ")
}

// ToStringMap returns a canonical string-keyed map (e.g. {"jargb1": "GPU Bar"}).
func (a ZoneAliases) ToStringMap() map[string]string {
	out := make(map[string]string)
	for _, idx := range ActiveZoneSlots {
		z := Zone(idx)
		if name := strings.TrimSpace(a[z]); name != "" {
			out[z.String()] = name
		}
	}
	return out
}

// ParseZoneWithAliases parses a built-in zone identifier or a user-configured
// zone alias from aliases.
func ParseZoneWithAliases(s string, aliases ZoneAliases) (Zone, error) {
	if z, err := ParseZone(s); err == nil {
		return z, nil
	}
	norm := NormalizeAliasKey(s)
	if norm != "" && len(aliases) > 0 {
		for _, idx := range ActiveZoneSlots {
			z := Zone(idx)
			if name := strings.TrimSpace(aliases[z]); name != "" && NormalizeAliasKey(name) == norm {
				return z, nil
			}
		}
	}
	if summary := aliases.FormatSummary(); summary != "" {
		return 0, fmt.Errorf("unknown zone %q (valid: all, 0..3, jargb1..jargb3, jaf; aliases: %s)", s, summary)
	}
	return 0, fmt.Errorf("unknown zone %q (valid: all, 0..3, jargb1..jargb3, jaf)", s)
}

// ZoneAliasesPath returns the path to zones.conf inside configDir.
func ZoneAliasesPath(configDir string) string {
	return filepath.Join(configDir, ZonesConfigFilename)
}

// LoadZoneAliases loads user zone aliases from <configDir>/zones.conf.
// If the file does not exist, an empty ZoneAliases map and nil error are returned.
func LoadZoneAliases(configDir string) (ZoneAliases, error) {
	out := make(ZoneAliases)
	if strings.TrimSpace(configDir) == "" {
		return out, nil
	}
	data, err := os.ReadFile(ZoneAliasesPath(configDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return out, err
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return out, fmt.Errorf("parse %s: %w", ZonesConfigFilename, err)
	}

	// Support optional {"aliases": {"jargb1": "GPU Bar"}} wrapper as well as flat format.
	entries := raw
	if nested, ok := raw["aliases"]; ok {
		var inner map[string]json.RawMessage
		if err := json.Unmarshal(nested, &inner); err == nil {
			entries = inner
		}
	}

	for k, v := range entries {
		z, err := ParseZone(k)
		if err != nil || !IsPhysicalZone(z) {
			continue
		}
		var alias string
		if err := json.Unmarshal(v, &alias); err != nil {
			continue
		}
		alias = strings.TrimSpace(alias)
		if alias != "" {
			_ = out.Set(z, alias)
		}
	}
	return out, nil
}

// SaveZoneAliases persists user zone aliases to <configDir>/zones.conf.
func SaveZoneAliases(configDir string, aliases ZoneAliases) error {
	if strings.TrimSpace(configDir) == "" {
		return errors.New("config directory cannot be empty")
	}
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(aliases.ToStringMap(), "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(ZoneAliasesPath(configDir), data, 0o644)
}
