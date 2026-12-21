package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type TelemetryState struct {
	InstallID  string `json:"install_id"`
	OptedIn    bool   `json:"opted_in"`
	PromptedAt int64  `json:"prompted_at"`
}

func TelemetryStatePath() string {
	return Path("telemetry.json")
}

func LoadTelemetryState() *TelemetryState {
	raw, err := os.ReadFile(TelemetryStatePath())
	if err != nil {
		return nil
	}
	var s TelemetryState
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	if !validateTelemetryState(s) {
		return nil
	}
	return &s
}

func validateTelemetryState(s TelemetryState) bool {
	return s.InstallID != ""
}

func SaveTelemetryState(s TelemetryState) error {
	path := TelemetryStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("telemetry: create state dir: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("telemetry: encode state: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("telemetry: write state: %w", err)
	}
	return nil
}

func NewTelemetryInstallID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("telemetry-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]),
		hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]))
}
