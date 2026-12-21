package autopilotstate

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const HubUpdateIntervalMs int64 = 24 * 60 * 60 * 1000

const MinIntervalMs int64 = 60 * 1000

const InsightsIntervalMs int64 = 24 * 60 * 60 * 1000

type Config struct { //goperf:ignore GP001 wire key order
	Enabled             bool      `json:"enabled"`
	TrustTier           TrustTier `json:"trustTier"`
	HubUpdateIntervalMs int64     `json:"hubUpdateIntervalMs"`
	InsightsEnabled     bool      `json:"insightsEnabled"`
	InsightsIntervalMs  int64     `json:"insightsIntervalMs"`
}

var Defaults = Config{
	Enabled:             true,
	TrustTier:           TrustCertifiedSigned,
	HubUpdateIntervalMs: HubUpdateIntervalMs,
	InsightsEnabled:     true,
	InsightsIntervalMs:  InsightsIntervalMs,
}

func DefaultConfigPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	return filepath.Join(config.ProjectRoot(), ".sigmashake", "config.toml")
}

func parseTrustTier(raw string) (TrustTier, bool) {
	stripped := strings.Trim(raw, `"'`)
	switch TrustTier(stripped) {
	case TrustOff, TrustCertified, TrustCertifiedSigned, TrustOfficialOnly:
		return TrustTier(stripped), true
	default:
		return "", false
	}
}

func clampIntervalMs(n int64) int64 {
	if n < MinIntervalMs {
		return MinIntervalMs
	}
	return n
}

func ReadAutopilotConfig(configPath string) Config {
	cfg := Defaults

	raw, err := os.ReadFile(configPath)
	source := ""
	if err == nil {
		source = string(raw)
	}

	inAutopilotSection := false

	for _, rawLine := range strings.Split(source, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if strings.HasPrefix(line, "[") {
			inAutopilotSection = line == "[autopilot]"
			continue
		}

		if !inAutopilotSection {
			continue
		}

		key, val, ok := splitAutopilotAssignment(line)
		if !ok {
			continue
		}
		applyAutopilotKey(&cfg, key, val)
	}

	applyAutopilotEnv(&cfg)

	return cfg
}

func splitAutopilotAssignment(line string) (key, val string, ok bool) {
	eqIdx := strings.IndexByte(line, '=')
	if eqIdx == -1 {
		return "", "", false
	}

	key = strings.TrimSpace(line[:eqIdx])
	val = strings.TrimSpace(line[eqIdx+1:])
	if hashIdx := strings.IndexByte(val, '#'); hashIdx != -1 {
		val = val[:hashIdx]
	}
	val = strings.TrimSpace(val)
	return key, val, true
}

func applyAutopilotKey(cfg *Config, key, val string) {
	switch key {
	case "enabled":
		cfg.Enabled = val == "true"
	case "trust_tier":
		if parsed, ok := parseTrustTier(val); ok {
			cfg.TrustTier = parsed
		}
	case "hub_update_interval_ms":
		if n, ok := parseIntervalMs(val); ok {
			cfg.HubUpdateIntervalMs = n
		}
	case "insights":
		cfg.InsightsEnabled = val == "true"
	case "insights_interval_ms":
		if n, ok := parseIntervalMs(val); ok {
			cfg.InsightsIntervalMs = n
		}
	}
}

func parseIntervalMs(val string) (int64, bool) {
	n, convErr := strconv.ParseInt(val, 10, 64)
	if convErr != nil || n <= 0 {
		return 0, false
	}
	return clampIntervalMs(n), true
}

func applyAutopilotEnv(cfg *Config) {
	switch os.Getenv("SSG_AUTOPILOT") {
	case "1":
		cfg.Enabled = true
	case "0":
		cfg.Enabled = false
	}

	if envTrust, ok := os.LookupEnv("SSG_AUTOPILOT_TRUST"); ok {
		if parsed, ok := parseTrustTier(envTrust); ok {
			cfg.TrustTier = parsed
		}
	}
}
