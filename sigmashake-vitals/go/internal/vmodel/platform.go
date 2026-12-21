package vmodel

const (
	MetricCPUPerCore  = "cpu.per_core"
	MetricSwap        = "mem.swap"
	MetricSwapRate    = "mem.swap_rate"
	MetricPSI         = "psi"
	MetricLoad        = "load"
	MetricForkRate    = "fork_rate"
	MetricProcCwd     = "proc.cwd"
	MetricProcCmdline = "proc.cmdline"
	MetricCgroup      = "cgroup"
	MetricVM          = "vm"
	MetricGPUMemTotal = "gpu.mem_total"
	MetricGPUPower    = "gpu.power"
	MetricGPUTemp     = "gpu.temp"
	MetricGPUMedia    = "gpu.media"
	MetricGPUMemUsed  = "gpu.mem_used"
)

type Unsupported struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

var allMetricKeys = []string{
	MetricCPUPerCore,
	MetricSwap,
	MetricSwapRate,
	MetricPSI,
	MetricLoad,
	MetricForkRate,
	MetricProcCwd,
	MetricProcCmdline,
	MetricCgroup,
	MetricVM,
	MetricGPUMemTotal,
	MetricGPUPower,
	MetricGPUTemp,
	MetricGPUMedia,
	MetricGPUMemUsed,
}

const (
	reasonPSI    = "PSI (/proc/pressure) exists only on Linux."
	reasonCgroup = "Cgroups exist only on Linux."
	reasonVM     = "The Windows-VM probe uses the Linux Docker socket and virsh."
)

var darwinUnsupported = map[string]string{
	MetricCPUPerCore:  "macOS gives per-core counters only through Mach calls. These calls need cgo.",
	MetricPSI:         reasonPSI,
	MetricForkRate:    "macOS has no process-creation counter that the Go standard library can read.",
	MetricProcCwd:     "macOS gives the cwd of another process only through libproc or lsof.",
	MetricCgroup:      reasonCgroup,
	MetricVM:          reasonVM,
	MetricGPUMemTotal: "Apple GPUs share system RAM. ioreg gives the memory in use, not a total.",
	MetricGPUPower:    "macOS gives GPU power only through powermetrics, which needs root.",
	MetricGPUTemp:     "macOS gives GPU temperature only through SMC or powermetrics, not ioreg.",
	MetricGPUMedia:    "ioreg gives no fan speed and no encoder or decoder use for the GPU.",
}

var windowsUnsupported = map[string]string{
	MetricCPUPerCore:  "Windows gives per-core counters only through the PDH API. The sampler reads total CPU time only.",
	MetricSwapRate:    "The sampler reads the page-file size only. It does not read the page-in and page-out rates.",
	MetricPSI:         reasonPSI,
	MetricLoad:        "Windows has no load average.",
	MetricForkRate:    "Windows has no process-creation counter that the Go standard library can read.",
	MetricProcCwd:     "Windows gives the cwd of another process only through its PEB. The scanner does not read the PEB.",
	MetricProcCmdline: "Windows gives the command line of another process only through its PEB. The scanner does not read the PEB.",
	MetricCgroup:      reasonCgroup,
	MetricVM:          reasonVM,
}

func PlatformUnsupported(goos string) []Unsupported {
	var table map[string]string
	switch goos {
	case "linux":
		return nil
	case "darwin":
		table = darwinUnsupported
	case "windows":
		table = windowsUnsupported
	}
	var out []Unsupported
	for _, key := range allMetricKeys {
		if table == nil {
			out = append(out, Unsupported{Key: key, Reason: "not supported on " + goos})
			continue
		}
		if reason, ok := table[key]; ok {
			out = append(out, Unsupported{Key: key, Reason: reason})
		}
	}
	return out
}

func (h Host) Supports(key string) bool {
	for _, u := range h.Unsupported {
		if u.Key == key {
			return false
		}
	}
	return true
}
