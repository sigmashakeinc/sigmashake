package enforce

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

const (
	reniceNice = 10

	defaultVMName = "windows11-qemu"

	defaultVMShedWaitSeconds = 45

	defaultVMShedPollInterval = 2 * time.Second

	virshCallTimeout = 5 * time.Second

	vmShedKind = "acpi-shed-vm"
)

type Action struct {
	Kind   string `json:"kind"`
	PID    int    `json:"pid"`
	Value  int    `json:"value,omitempty"`
	Detail string `json:"detail"`
}

type VMShedConfig struct {
	Enabled bool `json:"enabled"`

	VMName string `json:"vm_name,omitempty"`

	WaitSeconds int `json:"wait_seconds,omitempty"`
}

type posture struct {
	On     bool         `json:"on"`
	DryRun bool         `json:"dry_run"`
	VMShed VMShedConfig `json:"vm_shed"`
}

type HealTarget struct {
	PID    int
	Comm   string
	RSSMB  int64
	CPUPct float64
}

type Enforcer struct {
	mu      sync.Mutex
	pos     posture
	dataDir string

	healedPIDs map[int]struct{}

	readIdentity func(pid int) (cgroup, comm string, err error)

	getNice func(pid int) (int, error)

	lastRefusal string

	postureMod fileStamp

	setpriority func(which, who, prio int) error

	virshRun func(ctx context.Context, args ...string) ([]byte, error)

	vmShed VMShedConfig

	vmShedUnsupported string

	vmShedLastFiredAt time.Time

	vmShedCooldown time.Duration

	vmShedPollInterval time.Duration
}

func New(dataDir string) *Enforcer {
	e := &Enforcer{
		dataDir:     dataDir,
		setpriority: defaultSetpriority,
		readIdentity: func(pid int) (string, string, error) {
			return procIdentity(defaultHealProcRoot, pid)
		},
		getNice: func(pid int) (int, error) {
			return procNice(defaultHealProcRoot, pid)
		},
		virshRun:           defaultVirshRun,
		healedPIDs:         make(map[int]struct{}),
		vmShedCooldown:     5 * time.Minute,
		vmShedPollInterval: defaultVMShedPollInterval,
		vmShedUnsupported:  vmShedUnsupportedReason(),
		pos:                posture{On: false, DryRun: true},
	}
	e.load()
	return e
}

func defaultVirshRun(ctx context.Context, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, virshCallTimeout)
	defer cancel()
	return exec.CommandContext(cctx, "virsh", args...).CombinedOutput()
}

func (e *Enforcer) Posture() (on bool, dryRun bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pos.On, e.pos.DryRun
}

func (e *Enforcer) SetPosture(on, dryRun bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pos = posture{On: on, DryRun: dryRun, VMShed: e.vmShed}
	return e.save()
}

func (e *Enforcer) Plan(s vmodel.Session) []Action {
	var actions []Action
	if len(s.PIDs) > 0 {
		actions = make([]Action, 0, len(s.PIDs))
	}
	for _, pid := range s.PIDs {
		actions = append(actions, Action{
			Kind:   "renice",
			PID:    pid,
			Value:  reniceNice,
			Detail: fmt.Sprintf("renice PID %d to +%d (session %s, risk %d)", pid, reniceNice, s.SessionID, s.Risk.Score),
		})
	}
	return actions
}

func (e *Enforcer) Apply(s vmodel.Session) ([]Action, error) {
	e.mu.Lock()
	pos := e.pos
	e.mu.Unlock()

	if !pos.On {
		return nil, nil
	}

	plan := e.Plan(s)

	if pos.DryRun {
		return plan, nil
	}

	var errs []error
	for _, a := range plan {
		if err := e.setpriority(prioProcess, a.PID, a.Value); err != nil {
			errs = append(errs, fmt.Errorf("renice PID %d: %w", a.PID, err))
		}
	}

	if len(errs) > 0 {
		return plan, fmt.Errorf("enforce: %d renice error(s): %v", len(errs), errs[0])
	}
	return plan, nil
}

func (e *Enforcer) HealHost(t HealTarget) ([]Action, error) {
	e.mu.Lock()
	pos := e.pos
	e.mu.Unlock()

	if !pos.On {
		return nil, nil
	}

	a := Action{
		Kind:  "renice",
		PID:   t.PID,
		Value: reniceNice,
		Detail: fmt.Sprintf("renice PID %d (%s, %d MiB) to +%d — reduces CPU co-spike risk (does NOT free memory, never kills)",
			t.PID, t.Comm, t.RSSMB, reniceNice),
	}

	if why := e.healRefusal(t); why != "" {
		e.mu.Lock()
		changed := why != e.lastRefusal
		e.lastRefusal = why
		e.mu.Unlock()
		if changed {
			log.Printf("enforce: HealHost refused: %s", why)
		}
		return nil, nil
	}

	if pos.DryRun {
		return []Action{a}, nil
	}

	if err := e.setpriority(prioProcess, t.PID, reniceNice); err != nil {
		return []Action{a}, fmt.Errorf("enforce: HealHost renice PID %d: %w", t.PID, err)
	}

	e.mu.Lock()
	e.healedPIDs[t.PID] = struct{}{}
	e.mu.Unlock()

	return []Action{a}, nil
}

func (e *Enforcer) RevertHost() ([]Action, error) {
	e.mu.Lock()
	restore := !e.pos.DryRun
	e.mu.Unlock()
	return e.revert(restore)
}

func (e *Enforcer) revert(restore bool) ([]Action, error) {
	e.mu.Lock()
	pids := make([]int, 0, len(e.healedPIDs))
	for pid := range e.healedPIDs {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	clear(e.healedPIDs)
	e.mu.Unlock()

	if len(pids) == 0 {
		return nil, nil
	}

	var actions []Action
	if len(pids) > 0 {
		actions = make([]Action, 0, len(pids))
	}
	var firstErr error
	for _, pid := range pids {
		a := Action{
			Kind:   "renice",
			PID:    pid,
			Value:  0,
			Detail: fmt.Sprintf("restore PID %d to nice=0 (RevertHost)", pid),
		}
		actions = append(actions, a)
		if restore {
			if err := e.setpriority(prioProcess, pid, 0); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("enforce: RevertHost restore PID %d: %w", pid, err)
			}
		}
	}
	return actions, firstErr
}

func (e *Enforcer) Healed() []int {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]int, 0, len(e.healedPIDs))
	for pid := range e.healedPIDs {
		out = append(out, pid)
	}
	sort.Ints(out)
	return out
}

func (e *Enforcer) SetVMShed(cfg VMShedConfig) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.vmShed = cfg
	e.pos.VMShed = cfg
	return e.save()
}

func (e *Enforcer) GetVMShedConfig() VMShedConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.vmShed
}

func (e *Enforcer) SetVMShedCooldown(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.vmShedCooldown = d
}

func (e *Enforcer) SetVMShedPollInterval(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.vmShedPollInterval = d
}

func vmShedDefaults(cfg VMShedConfig, pollInterval time.Duration) (string, int, time.Duration) {
	vmName := cfg.VMName
	if vmName == "" {
		vmName = defaultVMName
	}
	waitSeconds := cfg.WaitSeconds
	if waitSeconds <= 0 {
		waitSeconds = defaultVMShedWaitSeconds
	}
	if pollInterval <= 0 {
		pollInterval = defaultVMShedPollInterval
	}
	return vmName, waitSeconds, pollInterval
}

func (e *Enforcer) ShedVM() (Action, error) {
	e.mu.Lock()
	pos := e.pos
	vmShed := e.vmShed
	cooldown := e.vmShedCooldown
	lastFired := e.vmShedLastFiredAt
	pollInterval := e.vmShedPollInterval
	unsupported := e.vmShedUnsupported
	e.mu.Unlock()

	if !pos.On {
		return Action{Kind: vmShedKind, Detail: "posture off"}, nil
	}
	if !vmShed.Enabled {
		return Action{Kind: vmShedKind, Detail: "action disabled"}, nil
	}
	if unsupported != "" {
		return Action{Kind: vmShedKind, Detail: unsupported}, nil
	}

	vmName, waitSeconds, pollInterval := vmShedDefaults(vmShed, pollInterval)

	planned := Action{
		Kind: vmShedKind,
		Detail: fmt.Sprintf("ACPI graceful shutdown of libvirt domain %q (virsh shutdown; poll up to %ds; NO destroy/kill on timeout)",
			vmName, waitSeconds),
	}

	if pos.DryRun {
		log.Printf("acpi-shed-vm (dry-run): would `virsh shutdown %s` then poll domstate up to %ds (NO destroy/kill)", vmName, waitSeconds)
		return planned, nil
	}

	if !lastFired.IsZero() && time.Since(lastFired) < cooldown {
		log.Printf("acpi-shed-vm: in cooldown (fired %s ago, window %s) — skipping",
			time.Since(lastFired).Round(time.Second), cooldown)
		return Action{Kind: vmShedKind, Detail: "cooldown active"}, nil
	}

	ctx := context.Background()
	if out, err := e.virshRun(ctx, "shutdown", vmName); err != nil {
		log.Printf("acpi-shed-vm: `virsh shutdown %s` failed: %v (output: %s) — fail-soft; earlyoom remains backstop",
			vmName, err, strings.TrimSpace(string(out)))
		return Action{Kind: vmShedKind, Detail: fmt.Sprintf("virsh shutdown %s failed (fail-soft, no escalation)", vmName)}, nil
	}
	log.Printf("acpi-shed-vm: issued `virsh shutdown %s` (ACPI powerdown) — polling domstate up to %ds", vmName, waitSeconds)

	if e.pollDomainShutOff(ctx, vmName, time.Duration(waitSeconds)*time.Second, pollInterval) {
		log.Printf("acpi-shed-vm: domain %q reached \"shut off\" — graceful shed complete", vmName)
		e.mu.Lock()
		e.vmShedLastFiredAt = time.Now()
		e.mu.Unlock()
		return Action{Kind: vmShedKind, Detail: fmt.Sprintf("ACPI shutdown confirmed: domain %q is shut off", vmName)}, nil
	}

	log.Printf("acpi-shed-vm: ACPI shutdown not confirmed within %ds for domain %q — NOT escalating to destroy; earlyoom remains the OS-level backstop",
		waitSeconds, vmName)
	e.mu.Lock()
	e.vmShedLastFiredAt = time.Now()
	e.mu.Unlock()
	return Action{
		Kind: vmShedKind,
		Detail: fmt.Sprintf("ACPI shutdown not confirmed within %ds for %q — NOT escalating to destroy; earlyoom remains backstop",
			waitSeconds, vmName),
	}, nil
}

func (e *Enforcer) pollDomainShutOff(ctx context.Context, vmName string, wait, pollInterval time.Duration) bool {
	deadlineCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	if pollInterval > wait {
		pollInterval = wait
	}
	if pollInterval <= 0 {
		pollInterval = time.Millisecond
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		out, err := e.virshRun(deadlineCtx, "domstate", vmName)
		if err == nil && isShutOff(out) {
			return true
		}
		if err != nil {
			log.Printf("acpi-shed-vm: `virsh domstate %s` poll error: %v (continuing to poll; NO escalation)", vmName, err)
		}

		select {
		case <-deadlineCtx.Done():
			return false
		case <-ticker.C:
		}
	}
}

func isShutOff(out []byte) bool {
	return strings.TrimSpace(string(out)) == "shut off"
}

func (e *Enforcer) readPostureFile() (p posture, ok bool) {
	if _, err := os.Lstat(e.postureFile()); err != nil {
		return posture{}, false
	}
	if err := checkPostureFile(e.postureFile()); err != nil {
		log.Printf("enforce: posture file ignored, enforcement stays off: %v (run `sigmashake-vitals enforce --dry-run` or `--on` to write a new file)", err)
		return posture{}, false
	}
	data, err := os.ReadFile(e.postureFile())
	if err != nil {
		return posture{}, false
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return posture{}, false
	}
	return p, true
}

type fileStamp struct {
	mod  time.Time
	size int64
}

func (e *Enforcer) postureStamp() fileStamp {
	fi, err := os.Lstat(e.postureFile())
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{mod: fi.ModTime(), size: fi.Size()}
}

func (a fileStamp) equal(b fileStamp) bool { return a.mod.Equal(b.mod) && a.size == b.size }

func (e *Enforcer) load() {
	mod := e.postureStamp()
	if p, ok := e.readPostureFile(); ok {
		e.pos = p
		e.vmShed = p.VMShed
	}
	e.postureMod = mod
}

func defaultPosture() posture { return posture{On: false, DryRun: true} }

func (e *Enforcer) Reload() (bool, error) {
	mod := e.postureStamp()
	e.mu.Lock()
	unchanged := mod.equal(e.postureMod)
	e.mu.Unlock()
	if unchanged {
		return false, nil
	}

	next, ok := e.readPostureFile()
	if !ok {
		next = defaultPosture()
	}

	e.mu.Lock()
	wasArmed := e.pos.On && !e.pos.DryRun
	e.pos = next
	e.vmShed = next.VMShed
	e.postureMod = mod
	e.mu.Unlock()

	if wasArmed && !(next.On && !next.DryRun) {
		log.Printf("enforce: posture changed to on=%v dry_run=%v: restoring healed PIDs", next.On, next.DryRun)
		if _, err := e.revert(true); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (e *Enforcer) save() error {
	if err := os.MkdirAll(e.dataDir, 0o700); err != nil {
		return fmt.Errorf("enforce: mkdir: %w", err)
	}
	data, err := json.MarshalIndent(e.pos, "", "  ")
	if err != nil {
		return err
	}
	tmp := e.postureFile() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("enforce: write tmp: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("enforce: chmod tmp: %w", err)
	}
	if err := os.Rename(tmp, e.postureFile()); err != nil {
		return err
	}
	e.postureMod = e.postureStamp()
	return nil
}

func (e *Enforcer) postureFile() string {
	return filepath.Join(e.dataDir, "enforce.json")
}
