package resourceguard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type Config struct {
	Enabled bool `json:"enabled"`

	CPUQuotaPercent int `json:"cpu_quota_percent"`

	MemoryHighMB int `json:"memory_high_mb"`

	MemoryMaxMB int `json:"memory_max_mb"`

	NiceLevel int `json:"nice_level"`

	GPUHotUtil int `json:"gpu_hot_util"`

	GPUHotDrawW int `json:"gpu_hot_draw_w"`

	CPUPsiHot float64 `json:"cpu_psi_hot"`

	MemPsiHot float64 `json:"mem_psi_hot"`

	UpdatedAt int64 `json:"updated_at"`
}

func Defaults() Config {
	return Config{
		Enabled:         true,
		CPUQuotaPercent: 600,
		MemoryHighMB:    0,
		MemoryMaxMB:     0,
		NiceLevel:       18,
		GPUHotUtil:      30,
		GPUHotDrawW:     90,
		CPUPsiHot:       40.0,
		MemPsiHot:       10.0,
	}
}

func rgPath() string { return config.Path("resource-guard.json") }

func Load() (Config, error) {
	cfg := Defaults()

	data, err := os.ReadFile(rgPath())
	if err == nil {
		_ = json.Unmarshal(data, &cfg)
	}

	applyEnvOverrides(&cfg)

	return cfg, nil
}

func applyEnvOverrides(cfg *Config) {
	if raw := strings.TrimSpace(os.Getenv("SSG_RG_ENABLED")); raw != "" {
		switch raw {
		case "1", "true":
			cfg.Enabled = true
		case "0", "false":
			cfg.Enabled = false
		}
	}
	if v, ok := envInt("SSG_RG_CPU_QUOTA"); ok {
		cfg.CPUQuotaPercent = v
	}
	if v, ok := envInt("SSG_RG_MEM_HIGH_MB"); ok {
		cfg.MemoryHighMB = v
	}
	if v, ok := envInt("SSG_RG_MEM_MAX_MB"); ok {
		cfg.MemoryMaxMB = v
	}
}

func envInt(name string) (int, bool) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, false
	}
	v, err := strconv.Atoi(raw)
	return v, err == nil
}

func Save(cfg Config) error {
	cfg.UpdatedAt = time.Now().UnixMilli()
	path := rgPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func Sanitize(cfg Config) (Config, []string) {
	var warnings []string
	warnings = sanitizeCPUQuota(&cfg, warnings)
	warnings = sanitizeMemory(&cfg, warnings)
	warnings = sanitizeNice(&cfg, warnings)
	warnings = sanitizeThresholds(&cfg, warnings)
	return cfg, warnings
}

func sanitizeCPUQuota(cfg *Config, warnings []string) []string {
	minCPU := 50
	maxCPU := 100 * runtime.NumCPU()
	if cfg.CPUQuotaPercent < minCPU {
		warnings = append(warnings, "cpu_quota_percent below minimum ("+strconv.Itoa(minCPU)+") — clamped")
		cfg.CPUQuotaPercent = minCPU
	}
	if cfg.CPUQuotaPercent > maxCPU {
		warnings = append(warnings, "cpu_quota_percent above maximum ("+strconv.Itoa(maxCPU)+") — clamped")
		cfg.CPUQuotaPercent = maxCPU
	}
	return warnings
}

func sanitizeMemory(cfg *Config, warnings []string) []string {
	if cfg.MemoryHighMB < 0 {
		warnings = append(warnings, "memory_high_mb below 0 — clamped to 0 (off)")
		cfg.MemoryHighMB = 0
	}
	if cfg.MemoryMaxMB < 0 {
		warnings = append(warnings, "memory_max_mb below 0 — clamped to 0 (off)")
		cfg.MemoryMaxMB = 0
	}
	if cfg.MemoryMaxMB > 0 && cfg.MemoryHighMB > 0 && cfg.MemoryMaxMB < cfg.MemoryHighMB {
		warnings = append(warnings, "memory_max_mb < memory_high_mb — memory_max_mb raised to match memory_high_mb")
		cfg.MemoryMaxMB = cfg.MemoryHighMB
	}
	return warnings
}

func sanitizeNice(cfg *Config, warnings []string) []string {
	if cfg.NiceLevel < 0 {
		warnings = append(warnings, "nice_level below 0 — clamped to 0")
		cfg.NiceLevel = 0
	}
	if cfg.NiceLevel > 19 {
		warnings = append(warnings, "nice_level above 19 — clamped to 19")
		cfg.NiceLevel = 19
	}
	return warnings
}

func sanitizeThresholds(cfg *Config, warnings []string) []string {
	if cfg.GPUHotUtil < 0 {
		warnings = append(warnings, "gpu_hot_util below 0 — clamped to 0")
		cfg.GPUHotUtil = 0
	}
	if cfg.GPUHotDrawW < 0 {
		warnings = append(warnings, "gpu_hot_draw_w below 0 — clamped to 0")
		cfg.GPUHotDrawW = 0
	}
	if cfg.CPUPsiHot < 0 {
		warnings = append(warnings, "cpu_psi_hot below 0 — clamped to 0")
		cfg.CPUPsiHot = 0
	}
	if cfg.MemPsiHot < 0 {
		warnings = append(warnings, "mem_psi_hot below 0 — clamped to 0")
		cfg.MemPsiHot = 0
	}
	return warnings
}
