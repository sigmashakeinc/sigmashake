package resourcelimit

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const memFloorMB = 64

const gcPercentWithLimit = 200

const gcPercentDefault = 100

var (
	applyMu         sync.Mutex
	afterApply      func()
	startupMemLimit = debug.SetMemoryLimit(-1)
)

func gcPercentFor(gogcEnv string, memoryLimit int64) (int, bool) {
	if strings.TrimSpace(gogcEnv) != "" {
		return 0, false
	}
	if memoryLimit != math.MaxInt64 {
		return gcPercentWithLimit, true
	}
	return gcPercentDefault, true
}

func paceGC() {
	if pct, ok := gcPercentFor(os.Getenv("GOGC"), debug.SetMemoryLimit(-1)); ok {
		debug.SetGCPercent(pct)
	}
}

func EnableGCPacing() {
	applyMu.Lock()
	afterApply = paceGC
	applyMu.Unlock()
}

type Config struct {
	MemoryLimitMB int   `json:"memoryLimitMB"`
	CPUPercent    int   `json:"cpuPercent"`
	UpdatedAt     int64 `json:"updatedAt"`
}

type Applied struct {
	MemoryLimitMB       int   `json:"memoryLimitMB"`
	MemoryLimitBytes    int64 `json:"memoryLimitBytes"`
	CPUPercent          int   `json:"cpuPercent"`
	EffectiveGOMAXPROCS int   `json:"effectiveGOMAXPROCS"`
	NumCPU              int   `json:"numCPU"`
	Soft                bool  `json:"soft"`
}

func Path() string { return config.Path("resource-limits.json") }

func Load() (Config, error) {
	var cfg Config

	data, err := os.ReadFile(Path())
	if err == nil {
		_ = json.Unmarshal(data, &cfg)
	}

	if raw := strings.TrimSpace(os.Getenv("SSG_MEMORY_LIMIT_MB")); raw != "" {
		if v, parseErr := strconv.Atoi(raw); parseErr == nil {
			cfg.MemoryLimitMB = v
		}
	}
	if raw := strings.TrimSpace(os.Getenv("SSG_CPU_PERCENT")); raw != "" {
		if v, parseErr := strconv.Atoi(raw); parseErr == nil {
			cfg.CPUPercent = v
		}
	}

	return cfg, nil
}

func Save(cfg Config) error {
	cfg.UpdatedAt = time.Now().UnixMilli()
	path := Path()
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

	if cfg.CPUPercent < 0 {
		warnings = append(warnings, "cpuPercent below 0 clamped to 0 (unlimited)")
		cfg.CPUPercent = 0
	}
	if cfg.CPUPercent > 100 {
		warnings = append(warnings, "cpuPercent above 100 clamped to 100")
		cfg.CPUPercent = 100
	}
	if cfg.MemoryLimitMB < 0 {
		warnings = append(warnings, "memoryLimitMB below 0 clamped to 0 (unlimited)")
		cfg.MemoryLimitMB = 0
	}
	if cfg.MemoryLimitMB > 0 && cfg.MemoryLimitMB < memFloorMB {
		warnings = append(warnings, "memoryLimitMB below floor ("+strconv.Itoa(memFloorMB)+" MB) — clamped to avoid bricking the daemon")
		cfg.MemoryLimitMB = memFloorMB
	}

	return cfg, warnings
}

func setMemoryLimit(bytes int64) {
	if debug.SetMemoryLimit(-1) != bytes {
		debug.SetMemoryLimit(bytes)
	}
}

func applyMemoryLimit(mb int) int64 {
	if mb > 0 {
		bytes := int64(mb) * 1024 * 1024
		setMemoryLimit(bytes)
		return bytes
	}
	if strings.TrimSpace(os.Getenv("GOMEMLIMIT")) != "" {
		setMemoryLimit(startupMemLimit)
	} else {
		setMemoryLimit(math.MaxInt64)
	}
	return 0
}

func applyGOMAXPROCS(cpuPercent, numCPU int) int {
	effective := numCPU
	if cpuPercent > 0 {
		effective = max1(roundInt(float64(numCPU) * float64(cpuPercent) / 100.0))
	}
	if runtime.GOMAXPROCS(0) != effective {
		runtime.GOMAXPROCS(effective)
	}
	return effective
}

func Apply(cfg Config) Applied {
	applyMu.Lock()
	defer applyMu.Unlock()

	numCPU := runtime.NumCPU()

	a := Applied{
		NumCPU: numCPU,
		Soft:   true,
	}

	if cfg.MemoryLimitMB > 0 {
		a.MemoryLimitMB = cfg.MemoryLimitMB
	}
	a.MemoryLimitBytes = applyMemoryLimit(cfg.MemoryLimitMB)
	a.EffectiveGOMAXPROCS = applyGOMAXPROCS(cfg.CPUPercent, numCPU)
	a.CPUPercent = cfg.CPUPercent

	if afterApply != nil {
		afterApply()
	}

	return a
}

func roundInt(f float64) int {
	return int(math.Round(f))
}

func max1(v int) int {
	if v < 1 {
		return 1
	}
	return v
}
