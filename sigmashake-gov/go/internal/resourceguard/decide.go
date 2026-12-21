package resourceguard

import "fmt"

const GPUCapArmedMaxW = 301

type Verdict struct {
	Action     string
	HotReasons []string
	CapLifted  bool
}

func Decide(p Pressure, cfg Config) Verdict {
	if !cfg.Enabled {
		return Verdict{
			Action:     "run",
			HotReasons: []string{"resource-guard disabled (enabled=false)"},
		}
	}

	var reasons []string
	capLifted := false

	if p.CPUSome10 >= cfg.CPUPsiHot {
		reasons = append(reasons,
			fmt.Sprintf("cpu psi some avg10 %.2f%% >= threshold %.2f%%", p.CPUSome10, cfg.CPUPsiHot))
	}
	if p.MemSome10 >= cfg.MemPsiHot {
		reasons = append(reasons,
			fmt.Sprintf("mem psi some avg10 %.2f%% >= threshold %.2f%%", p.MemSome10, cfg.MemPsiHot))
	}
	if p.GPUUtil >= cfg.GPUHotUtil {
		reasons = append(reasons,
			fmt.Sprintf("gpu util %d%% >= threshold %d%%", p.GPUUtil, cfg.GPUHotUtil))
	}
	if p.GPUDrawW >= cfg.GPUHotDrawW {
		reasons = append(reasons,
			fmt.Sprintf("gpu draw %dW >= threshold %dW", p.GPUDrawW, cfg.GPUHotDrawW))
	}
	if p.GPUCapW > GPUCapArmedMaxW {
		capLifted = true
		reasons = append(reasons,
			fmt.Sprintf("gpu power cap lifted: %dW > %dW (protective ceiling absent; co-spike risk elevated)", p.GPUCapW, GPUCapArmedMaxW))
	}

	if p.GPUCapUnreadable {
		reasons = append(reasons, "gpu power limit unreadable")
	}

	if len(reasons) > 0 {
		return Verdict{
			Action:     "queue",
			HotReasons: reasons,
			CapLifted:  capLifted,
		}
	}

	return Verdict{
		Action:    "run",
		CapLifted: capLifted,
	}
}
