package enforce

import (
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/forkattr"
)

const (
	defaultForkBreakerGrace = 5 * time.Second

	defaultForkBreakerCooldown = 5 * time.Minute

	defaultCgroupRoot = "/sys/fs/cgroup"

	defaultProcRoot = "/proc"

	forkBreakerEnvDisable = "SIGMASHAKE_VITALS_FORK_BREAKER"
	forkBreakerEnvDryRun  = "SIGMASHAKE_VITALS_FORK_BREAKER_DRYRUN"
	forkBreakerEnvSigkill = "SIGMASHAKE_VITALS_FORK_BREAKER_SIGKILL"
)

type ForkBreakResult struct {
	Target        string
	Share         float64
	Count         int
	Total         int
	Comm          string
	DryRun        bool
	Skipped       bool
	Acted         bool
	PIDsSignalled []int
	PIDsKilled    []int
	Reason        string
}

type ForkBreaker struct {
	mu sync.Mutex

	cgroupRoot string
	procRoot   string

	enabled bool
	dryRun  bool
	sigkill bool

	unsupported string

	grace    time.Duration
	cooldown time.Duration

	lastFiredAt time.Time

	kill     func(pid int, sig syscall.Signal) error
	sleep    func(d time.Duration)
	readComm func(pid int) string
	readPPid func(pid int) int
}

func NewForkBreaker() *ForkBreaker {
	fb := NewForkBreakerWithRoots(defaultCgroupRoot, defaultProcRoot)
	if reason := forkBreakerUnsupportedReason(); reason != "" {
		fb.unsupported = reason
		fb.enabled = false
	}
	return fb
}

func (fb *ForkBreaker) Unsupported() string {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	return fb.unsupported
}

func NewForkBreakerWithRoots(cgroupRoot, procRoot string) *ForkBreaker {
	fb := &ForkBreaker{
		cgroupRoot: cgroupRoot,
		procRoot:   procRoot,
		enabled:    true,
		dryRun:     false,
		sigkill:    true,
		grace:      defaultForkBreakerGrace,
		cooldown:   defaultForkBreakerCooldown,
		kill:       defaultKill,
		sleep:      time.Sleep,
	}
	fb.readComm = fb.defaultReadComm
	fb.readPPid = fb.defaultReadPPid
	fb.applyEnv()
	return fb
}

func (fb *ForkBreaker) applyEnv() {
	if v, ok := os.LookupEnv(forkBreakerEnvDisable); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "off", "0", "false":
			fb.enabled = false
		}
	}
	if v, ok := os.LookupEnv(forkBreakerEnvDryRun); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "on", "true":
			fb.dryRun = true
		}
	}
	if v, ok := os.LookupEnv(forkBreakerEnvSigkill); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "off", "0", "false":
			fb.sigkill = false
		}
	}
}

func (fb *ForkBreaker) SetSigkill(on bool) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.sigkill = on
}

func (fb *ForkBreaker) Sigkill() bool {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	return fb.sigkill
}

func (fb *ForkBreaker) SetEnabled(on bool) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.enabled = on
}

func (fb *ForkBreaker) SetDryRun(dryRun bool) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.dryRun = dryRun
}

func (fb *ForkBreaker) Enabled() bool {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	return fb.enabled
}

func (fb *ForkBreaker) DryRun() bool {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	return fb.dryRun
}

func (fb *ForkBreaker) SetGrace(d time.Duration) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.grace = d
}

func (fb *ForkBreaker) SetCooldown(d time.Duration) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.cooldown = d
}

func (fb *ForkBreaker) SetSleep(sleep func(time.Duration)) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.sleep = sleep
}

func (fb *ForkBreaker) SetKill(kill func(pid int, sig syscall.Signal) error) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.kill = kill
}

func (fb *ForkBreaker) SetReadComm(readComm func(pid int) string) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.readComm = readComm
}

func (fb *ForkBreaker) SetReadPPid(readPPid func(pid int) int) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	fb.readPPid = readPPid
}

func (fb *ForkBreaker) defaultReadPPid(pid int) int {
	data, err := os.ReadFile(filepath.Join(fb.procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return -1
	}
	s := string(data)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return -1
	}
	fields := strings.Fields(s[i+1:])
	if len(fields) < 2 {
		return -1
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return -1
	}
	return ppid
}

func (fb *ForkBreaker) defaultReadComm(pid int) string {
	data, err := os.ReadFile(filepath.Join(fb.procRoot, strconv.Itoa(pid), "comm"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (fb *ForkBreaker) Act(dec forkattr.Decision) ForkBreakResult {
	fb.mu.Lock()
	enabled := fb.enabled
	unsupported := fb.unsupported
	dryRun := fb.dryRun
	sigkill := fb.sigkill
	cgroupRoot := fb.cgroupRoot
	grace := fb.grace
	cooldown := fb.cooldown
	lastFiredAt := fb.lastFiredAt
	kill := fb.kill
	sleep := fb.sleep
	readComm := fb.readComm
	readPPid := fb.readPPid
	fb.mu.Unlock()

	base := ForkBreakResult{
		Target: dec.Cgroup,
		Share:  dec.Share,
		Count:  dec.Count,
		Total:  dec.Total,
		Comm:   dec.Comm,
	}

	if reason, skip := forkBreakSkipReason(dec, unsupported, enabled); skip {
		base.Skipped = true
		base.Reason = reason
		return base
	}

	if dryRun {
		return planForkBreak(base, dec, grace, sigkill)
	}

	if !lastFiredAt.IsZero() && time.Since(lastFiredAt) < cooldown {
		base.Skipped = true
		base.Reason = fmt.Sprintf("cooldown active (last fired %s ago, window %s)",
			time.Since(lastFiredAt).Round(time.Second), cooldown)
		return base
	}

	target := dec.Cgroup
	targetDir := filepath.Join(cgroupRoot, target)

	if err := writeCgroupFile(targetDir, "cgroup.freeze", "1"); err != nil {
		log.Printf("daemon: fork-storm breaker: freeze %s failed (continuing): %v", target, err)
	}

	freshPIDs := readCgroupProcs(targetDir)
	if len(freshPIDs) == 0 {
		_ = writeCgroupFile(targetDir, "cgroup.freeze", "0")
		base.Reason = fmt.Sprintf("cgroup %s had no live PIDs at signal time (already exited)", target)
		return base
	}

	termed, termComms := termUnprotected(target, freshPIDs, readComm, readPPid, kill)
	base.PIDsSignalled = termed

	if err := writeCgroupFile(targetDir, "cgroup.freeze", "0"); err != nil {
		log.Printf("daemon: fork-storm breaker: thaw %s failed (continuing): %v", target, err)
	}

	if len(termed) == 0 {
		base.Reason = fmt.Sprintf("cgroup %s: every live pid was protected — nothing signalled", target)
		fb.markFired()
		return base
	}

	sleep(grace)

	if !sigkill {
		survivors := readCgroupProcs(targetDir)
		log.Printf("daemon: fork-storm breaker: SIGKILL disabled via %s — %d pid(s) in %s may have survived SIGTERM", forkBreakerEnvSigkill, len(survivors), target)
		base.Acted = true
		base.Reason = fmt.Sprintf("signalled cgroup %s: %d SIGTERM, no SIGKILL (disabled via %s) (%.0f%% of sampled fork activity)",
			target, len(termed), forkBreakerEnvSigkill, dec.Share*100)
		fb.markFired()
		return base
	}
	killed := killSurvivors(target, termed, readCgroupProcs(targetDir), termComms, readComm, kill)
	base.PIDsKilled = killed

	base.Acted = true
	base.Reason = fmt.Sprintf("terminated cgroup %s: %d SIGTERM, %d SIGKILL after %s grace (%.0f%% of sampled fork activity)",
		target, len(termed), len(killed), grace, dec.Share*100)

	fb.markFired()

	return base
}

func (fb *ForkBreaker) markFired() {
	fb.mu.Lock()
	fb.lastFiredAt = time.Now()
	fb.mu.Unlock()
}

func forkBreakSkipReason(dec forkattr.Decision, unsupported string, enabled bool) (string, bool) {
	if unsupported != "" {
		return unsupported, true
	}
	if !enabled {
		return fmt.Sprintf("fork-storm breaker disabled via %s", forkBreakerEnvDisable), true
	}
	if !dec.Act {
		return dec.Reason, true
	}
	clean := path.Clean("/" + dec.Cgroup)
	if dec.Cgroup == "" || clean == "/" || clean == "." {
		return "refusing to act on empty/root cgroup path", true
	}
	if len(dec.PIDs) == 0 {
		return "decision had no candidate PIDs", true
	}
	return "", false
}

func planForkBreak(base ForkBreakResult, dec forkattr.Decision, grace time.Duration, sigkill bool) ForkBreakResult {
	base.DryRun = true
	base.PIDsSignalled = append([]int(nil), dec.PIDs...)
	if sigkill {
		base.Reason = fmt.Sprintf(
			"dry-run: would freeze %s, SIGTERM %d pid(s), thaw, then SIGKILL any survivor after %s grace (%s)",
			dec.Cgroup, len(dec.PIDs), grace, dec.Reason,
		)
	} else {
		base.Reason = fmt.Sprintf(
			"dry-run: would freeze %s, SIGTERM %d pid(s), thaw, and send no SIGKILL (disabled via %s) (%s)",
			dec.Cgroup, len(dec.PIDs), forkBreakerEnvSigkill, dec.Reason,
		)
	}
	log.Printf("daemon: fork-storm breaker (dry-run): %s", base.Reason)
	return base
}

const serveMainComm = "ssg-go"

var paneShellComms = map[string]bool{
	"zsh": true, "bash": true, "sh": true, "fish": true,
	"dash": true, "ksh": true, "mksh": true, "tcsh": true, "csh": true,
	"nu": true, "pwsh": true,
}

func protectServeTree(pids []int, comms map[int]string, readPPid func(pid int) int) map[int]string {
	inGroup := make(map[int]bool, len(pids))
	for _, pid := range pids {
		inGroup[pid] = true
	}
	out := map[int]string{}
	mains := map[int]bool{}
	for _, pid := range pids {
		if !strings.EqualFold(comms[pid], serveMainComm) {
			continue
		}
		if pp := readPPid(pid); pp < 0 || !inGroup[pp] {
			mains[pid] = true
			out[pid] = "ssg serve main process (comm=ssg-go, parent outside the cgroup) — hosts every terminal session"
		}
	}
	for _, pid := range pids {
		if !paneShellComms[strings.ToLower(comms[pid])] {
			continue
		}
		pp := readPPid(pid)
		if pp < 0 {
			out[pid] = fmt.Sprintf("shell (comm=%s) with an unreadable parent — may be a pane leader, fail toward protected", comms[pid])
		} else if mains[pp] {
			out[pid] = fmt.Sprintf("terminal pane leader (comm=%s, child of the ssg serve main process)", comms[pid])
		}
	}
	return out
}

func termUnprotected(target string, pids []int, readComm func(pid int) string, readPPid func(pid int) int, kill func(pid int, sig syscall.Signal) error) ([]int, map[int]string) {
	comms := make(map[int]string, len(pids))
	for _, pid := range pids {
		comms[pid] = readComm(pid)
	}
	tree := protectServeTree(pids, comms, readPPid)
	var termed []int
	for _, pid := range pids {
		comm := comms[pid]
		if why, ok := tree[pid]; ok {
			log.Printf("daemon: fork-storm breaker: skipping pid %d (comm=%q) in %s — %s", pid, comm, target, why)
			continue
		}
		if protected, why := forkattr.IsProtected(target, comm, pid); protected {
			log.Printf("daemon: fork-storm breaker: skipping pid %d (comm=%q) in %s — %s", pid, comm, target, why)
			continue
		}
		if err := kill(pid, syscall.SIGTERM); err != nil {
			log.Printf("daemon: fork-storm breaker: SIGTERM pid %d failed (continuing): %v", pid, err)
			continue
		}
		termed = append(termed, pid)
	}
	return termed, comms
}

func killSurvivors(target string, termed, survivors []int, termComms map[int]string, readComm func(pid int) string, kill func(pid int, sig syscall.Signal) error) []int {
	survivorSet := make(map[int]struct{}, len(survivors))
	for _, pid := range survivors {
		survivorSet[pid] = struct{}{}
	}
	var killed []int
	for _, pid := range termed {
		if _, alive := survivorSet[pid]; !alive {
			continue
		}
		now := readComm(pid)
		if now == "" || now != termComms[pid] {
			log.Printf("daemon: fork-storm breaker: no SIGKILL for pid %d in %s — comm changed from %q to %q (pid reuse), skipped", pid, target, termComms[pid], now)
			continue
		}
		if protected, why := forkattr.IsProtected(target, now, pid); protected {
			log.Printf("daemon: fork-storm breaker: no SIGKILL for pid %d (comm=%q) in %s — %s", pid, now, target, why)
			continue
		}
		if err := kill(pid, syscall.SIGKILL); err != nil {
			log.Printf("daemon: fork-storm breaker: SIGKILL pid %d failed: %v", pid, err)
			continue
		}
		killed = append(killed, pid)
	}
	return killed
}

func writeCgroupFile(dir, name, content string) error {
	return os.WriteFile(filepath.Join(dir, name), []byte(content), 0644)
}

func readCgroupProcs(dir string) []int {
	data, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return nil
	}
	var pids []int
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pid, err := strconv.Atoi(line)
		if err != nil {
			continue
		}
		pids = append(pids, pid)
	}
	return pids
}
