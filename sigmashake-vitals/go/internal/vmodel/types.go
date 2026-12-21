package vmodel

import "time"

type Band string

const (
	BandOK       Band = "ok"
	BandWatch    Band = "watch"
	BandRisk     Band = "risk"
	BandCritical Band = "critical"
)

type ForkBand string

const (
	ForkOK    ForkBand = "ok"
	ForkWatch ForkBand = "watch"
	ForkStorm ForkBand = "storm"
)

type Confidence string

const (
	ConfHigh Confidence = "high"
	ConfLow  Confidence = "low"
	ConfNone Confidence = "none"
)

type CPU struct {
	TotalPct float64   `json:"total_pct"`
	PerCore  []float64 `json:"per_core"`
	Stale    bool      `json:"stale,omitempty"`
	AgeS     float64   `json:"age_s,omitempty"`
}

type Mem struct {
	TotalMB       int64   `json:"total_mb"`
	AvailMB       int64   `json:"avail_mb"`
	UsedMB        int64   `json:"used_mb"`
	UsedPct       float64 `json:"used_pct"`
	SwapTotalMB   int64   `json:"swap_total_mb"`
	SwapUsedMB    int64   `json:"swap_used_mb"`
	SwapUsedPct   float64 `json:"swap_used_pct"`
	SwapInPPS     float64 `json:"swap_in_pps"`
	SwapOutPPS    float64 `json:"swap_out_pps"`
	SwapRateKnown bool    `json:"swap_rate_known"`
}

type PSI struct {
	CPUSome10 float64 `json:"cpu_some10"`
	MemSome10 float64 `json:"mem_some10"`
	MemFull10 float64 `json:"mem_full10"`
	IOSome10  float64 `json:"io_some10"`
}

type VMInfo struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	MaxMemMiB int64  `json:"max_mem_mib"`
	Autostart bool   `json:"autostart"`
	Source    string `json:"source"`
	Err       string `json:"err,omitempty"`
}

type GPU struct {
	Index            int     `json:"index"`
	Name             string  `json:"name"`
	UUID             string  `json:"uuid,omitempty"`
	PCIBusID         string  `json:"pci_bus_id,omitempty"`
	DriverVersion    string  `json:"driver_version,omitempty"`
	PState           string  `json:"p_state,omitempty"`
	UtilPct          float64 `json:"util_pct"`
	MemUtilPct       float64 `json:"mem_util_pct"`
	MemTotalMB       int64   `json:"mem_total_mb"`
	MemUsedMB        int64   `json:"mem_used_mb"`
	MemFreeMB        int64   `json:"mem_free_mb"`
	MemUsedPct       float64 `json:"mem_used_pct"`
	PowerWatts       float64 `json:"power_watts"`
	PowerLimitWatts  float64 `json:"power_limit_watts"`
	TempC            float64 `json:"temp_c"`
	FanPct           float64 `json:"fan_pct"`
	ClockGraphicsMHz int64   `json:"clock_graphics_mhz"`
	ClockMemoryMHz   int64   `json:"clock_memory_mhz"`
	ClockSMMHz       int64   `json:"clock_sm_mhz"`
	EncoderUtilPct   float64 `json:"encoder_util_pct"`
	DecoderUtilPct   float64 `json:"decoder_util_pct"`
	PCIeLinkGen      int64   `json:"pcie_link_gen"`
	PCIeLinkWidth    int64   `json:"pcie_link_width"`
}

type GPUSet struct {
	Source    string    `json:"source"`
	GPUs      []GPU     `json:"gpus,omitempty"`
	SampledAt time.Time `json:"sampled_at"`
	Stale     bool      `json:"stale,omitempty"`
	Err       string    `json:"err,omitempty"`
}

type Host struct {
	CPU       CPU       `json:"cpu"`
	Mem       Mem       `json:"mem"`
	PSI       PSI       `json:"psi"`
	Load1     float64   `json:"load1"`
	Load5     float64   `json:"load5"`
	Load15    float64   `json:"load15"`
	NumCPU    int       `json:"num_cpu"`
	SampledAt time.Time `json:"sampled_at"`

	ForkRate float64  `json:"fork_rate"`
	ForkBand ForkBand `json:"fork_band"`

	VM *VMInfo `json:"vm,omitempty"`

	GPU *GPUSet `json:"gpu,omitempty"`

	OS          string        `json:"os"`
	Unsupported []Unsupported `json:"unsupported,omitempty"`
}

type Proc struct {
	PID     int     `json:"pid"`
	PPID    int     `json:"ppid"`
	Comm    string  `json:"comm"`
	Cmdline string  `json:"cmdline"`
	Cwd     string  `json:"cwd"`
	CPUPct  float64 `json:"cpu_pct"`
	RSSMB   int64   `json:"rss_mb"`

	CPUKnown bool `json:"cpu_known"`
}

type RiskFactor struct {
	Key       string  `json:"key"`
	Label     string  `json:"label"`
	Fired     bool    `json:"fired"`
	Points    float64 `json:"points"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
	Unit      string  `json:"unit"`
	Formula   string  `json:"formula"`
}

type RiskScore struct {
	Score   int      `json:"score"`
	Band    Band     `json:"band"`
	Reasons []string `json:"reasons"`

	Raw     float64      `json:"raw"`
	Cap     string       `json:"cap,omitempty"`
	Factors []RiskFactor `json:"factors,omitempty"`
}

type Session struct {
	//goperf:ignore GP001 the json wire key order is fixed
	SessionID    string     `json:"session_id"`
	ProjectSlug  string     `json:"project_slug"`
	Cwd          string     `json:"cwd"`
	LastActivity time.Time  `json:"last_activity"`
	Matched      bool       `json:"matched"`
	Confidence   Confidence `json:"confidence"`
	PIDs         []int      `json:"pids"`
	ProcCount    int        `json:"proc_count"`
	CPUPct       float64    `json:"cpu_pct"`
	RSSMB        int64      `json:"rss_mb"`
	Risk         RiskScore  `json:"risk"`

	CPUUnknown bool `json:"cpu_unknown,omitempty"`

	TopProcs []Proc `json:"top_procs,omitempty"`
}

type GateSlot struct {
	N           int    `json:"n"`
	Busy        bool   `json:"busy"`
	PID         int    `json:"pid"`
	Label       string `json:"label"`
	Cwd         string `json:"cwd"`
	HeldSeconds int    `json:"held_seconds"`
}

type Gate struct {
	//goperf:ignore GP001 the json wire key order is fixed
	Name           string     `json:"name"`
	Slots          int        `json:"slots"`
	Ceiling        int        `json:"ceiling"`
	EffectiveSlots int        `json:"effective_slots"`
	InUse          int        `json:"in_use"`
	Widen          bool       `json:"widen"`
	Reason         string     `json:"reason"`
	ReasonCode     string     `json:"reason_code,omitempty"`
	Slot           []GateSlot `json:"slot"`
	Healthy        bool       `json:"healthy"`
	Stale          bool       `json:"stale"`
}

type Consumer struct {
	PID     int     `json:"pid"`
	Comm    string  `json:"comm"`
	RSSMB   int64   `json:"rss_mb"`
	CPUPct  float64 `json:"cpu_pct"`
	Session bool    `json:"session"`

	CPUKnown bool `json:"cpu_known"`
}

type Alert struct {
	Level     Band       `json:"level"`
	Title     string     `json:"title"`
	Detail    string     `json:"detail"`
	SessionID string     `json:"session_id,omitempty"`
	Actions   []string   `json:"actions,omitempty"`
	Consumers []Consumer `json:"consumers,omitempty"`
}

type Snapshot struct {
	Host        Host      `json:"host"`
	Sessions    []Session `json:"sessions"`
	Gates       []Gate    `json:"gates"`
	Alerts      []Alert   `json:"alerts"`
	GeneratedAt time.Time `json:"generated_at"`

	GatePresent bool   `json:"gate_present"`
	GateNote    string `json:"gate_note,omitempty"`
}

type Health struct {
	//goperf:ignore GP001 the json wire key order is fixed
	Status      string    `json:"status"`
	Reason      string    `json:"reason,omitempty"`
	Uptime      float64   `json:"uptime_seconds"`
	LastTick    time.Time `json:"last_tick"`
	TicksOK     int64     `json:"ticks_ok"`
	TicksErr    int64     `json:"ticks_err"`
	SelfRSSMB   int64     `json:"self_rss_mb"`
	SelfCPUPct  float64   `json:"self_cpu_pct"`
	GateHealthy bool      `json:"gate_healthy"`
	EnforceOn   bool      `json:"enforce_on"`
	Version     string    `json:"version"`

	OS          string `json:"os"`
	GatePresent bool   `json:"gate_present"`

	ProcCwdReadable bool `json:"proc_cwd_readable"`

	BuildStale bool `json:"build_stale"`

	SourceTreePresent bool `json:"source_tree_present"`

	BinaryMTime time.Time `json:"binary_mtime,omitempty"`

	NewestSourceMTime *time.Time `json:"newest_source_mtime,omitempty"`
}
