package daemon

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const ownedRecordName = "desktop-linux-owned.json"

var keptScrubNames = []string{"SSG_INSTALL_TOKEN", "SSG_AUTH_TOKEN"}

var (
	keepSessions atomic.Bool

	keptCmds sync.Map

	ownedMu sync.Mutex

	takenStopWait = 2 * time.Second

	signalTaken = func(pid int) error {
		p, err := os.FindProcess(pid)
		if err != nil {
			return err
		}
		return p.Signal(os.Interrupt)
	}
)

func SetKeepSessions(on bool) { keepSessions.Store(on) }

func KeepSessionsAvailable() bool { return goos == "linux" && !spawnInFlatpak() }

func KeepSessions() bool { return keepSessions.Load() && KeepSessionsAvailable() }

type ownedProc struct {
	Pid   int    `json:"pid"`
	Start uint64 `json:"start"`
	Boot  string `json:"boot"`
}

type ownedRecord struct {
	Serve  *ownedProc `json:"serve,omitempty"`
	Daemon *ownedProc `json:"daemon,omitempty"`
}

func (r *ownedRecord) slot(kind string) **ownedProc {
	if kind == "daemon" {
		return &r.Daemon
	}
	return &r.Serve
}

func ownedRecordPath() string { return filepath.Join(SigmashakeHome(), ownedRecordName) }

func loadOwned() ownedRecord {
	var r ownedRecord
	raw, err := os.ReadFile(ownedRecordPath())
	if err != nil || json.Unmarshal(raw, &r) != nil {
		return ownedRecord{}
	}
	return r
}

func saveOwned(r ownedRecord) error {
	if err := os.MkdirAll(SigmashakeHome(), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	dst := ownedRecordPath()
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func startTicks(pid int) (uint64, bool) {
	if pid <= 0 {
		return 0, false
	}
	raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	s := string(raw)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return 0, false
	}
	v, err := strconv.ParseUint(f[19], 10, 64)
	return v, err == nil && v != 0
}

func bootID() string {
	raw, err := os.ReadFile(filepath.Join(procRoot, "sys", "kernel", "random", "boot_id"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func snapshotProc(pid int) (ownedProc, bool) {
	start, ok := startTicks(pid)
	boot := bootID()
	if !ok || boot == "" {
		return ownedProc{}, false
	}
	return ownedProc{Pid: pid, Start: start, Boot: boot}, true
}

func (p *ownedProc) sameLive(kind string) bool { return p.whyNotLive(kind) == "" }

func (p *ownedProc) whyNotLive(kind string) string {
	if p == nil || p.Pid <= 0 || p.Start == 0 || p.Boot == "" {
		return "the record is empty or incomplete"
	}
	start, ok := startTicks(p.Pid)
	if !ok {
		return "the start time of the pid is not readable"
	}
	if start != p.Start {
		return "the start time of the pid is " + strconv.FormatUint(start, 10) + ", the record has " + strconv.FormatUint(p.Start, 10)
	}
	if bootID() != p.Boot {
		return "the boot id differs from the record"
	}
	if !processAlive(p.Pid, " "+kind) {
		return "the command line of the pid has no \"" + kind + "\" subcommand"
	}
	return ""
}

func (p *ownedProc) ended() bool {
	if p == nil || p.Pid <= 0 || p.Start == 0 || p.Boot == "" {
		return true
	}
	start, ok := startTicks(p.Pid)
	return !ok || start != p.Start || bootID() != p.Boot
}

func recordOwned(kind string, pid int) {
	proof, ok := snapshotProc(pid)
	if !ok {
		logLine("keep sessions: no record for ssg " + kind + " (the process proof is not readable)")
		return
	}
	ownedMu.Lock()
	defer ownedMu.Unlock()
	r := loadOwned()
	*r.slot(kind) = &proof
	if err := saveOwned(r); err != nil {
		logLine("keep sessions: record write failed: " + err.Error())
	}
}

func clearOwned(kind string, pid int) {
	ownedMu.Lock()
	defer ownedMu.Unlock()
	r := loadOwned()
	if e := *r.slot(kind); e == nil || e.Pid != pid {
		return
	}
	*r.slot(kind) = nil
	if err := saveOwned(r); err != nil {
		logLine("keep sessions: record write failed: " + err.Error())
	}
}

func scrubKeptEnv(env []string) []string {
	for _, name := range keptScrubNames {
		env = filterEnvKey(env, name)
	}
	return env
}

func prepareSpawn(cmd *exec.Cmd, label string) (kept bool, release func()) {
	release = func() {}
	if KeepSessions() {
		if f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0); err == nil {
			cmd.Stdout, cmd.Stderr = f, f
			release = func() { _ = f.Close() }
			kept = true
		} else {
			logLine("keep sessions: " + label + " starts bound to the app (" + err.Error() + ")")
		}
	}
	if kept {
		setSysProcAttrKept(cmd)
		return kept, release
	}
	cmd.Stdout = newLineLogger("[" + label + " stdout]")
	cmd.Stderr = newLineLogger("[" + label + " stderr]")
	setSysProcAttr(cmd)
	return kept, release
}

func afterSpawn(cmd *exec.Cmd, kind string, kept bool) {
	if !kept {
		return
	}
	keptCmds.Store(cmd, true)
	recordOwned(kind, cmd.Process.Pid)
}

func forgetKept(cmd *exec.Cmd) { keptCmds.Delete(cmd) }

func cmdKept(cmd *exec.Cmd) bool {
	_, ok := keptCmds.Load(cmd)
	return ok
}

func takeOverIfOurs(h *Handles) *Handles {
	if h == nil || !KeepSessionsAvailable() {
		return h
	}
	r := loadOwned()
	if r.Serve != nil {
		takeOverServe(h, r.Serve)
	}
	if r.Daemon != nil {
		takeOverDaemon(h, r.Daemon)
	}
	return h
}

func takeOverServe(h *Handles, p *ownedProc) {
	pid := strconv.Itoa(p.Pid)
	if h.liveServePID == p.Pid && p.sameLive("serve") {
		h.takenServe = p
		logLine("keep sessions: this app takes over ssg serve pid " + pid + " at the next launch (the record proves it)")
		return
	}
	why := p.whyNotLive("serve")
	if why == "" {
		logLine("keep sessions: the record names ssg serve pid " + pid + ", but the adopted serve is pid " + strconv.Itoa(h.liveServePID) + ": no takeover")
		return
	}
	if p.ended() {
		logLine("keep sessions: the record names ssg serve pid " + pid + ", but " + why + ": the record is cleared")
		clearOwned("serve", p.Pid)
		return
	}
	logLine("keep sessions: the record names ssg serve pid " + pid + ", but " + why + ": no takeover, the record stays")
}

func takeOverDaemon(h *Handles, p *ownedProc) {
	pid := strconv.Itoa(p.Pid)
	if p.sameLive("daemon") {
		h.takenDaemon = p
		logLine("keep sessions: this app takes over ssg daemon pid " + pid + " at the next launch (the record proves it)")
		return
	}
	why := p.whyNotLive("daemon")
	if p.ended() {
		logLine("keep sessions: the record names ssg daemon pid " + pid + ", but " + why + ": the record is cleared")
		clearOwned("daemon", p.Pid)
		return
	}
	logLine("keep sessions: the record names ssg daemon pid " + pid + ", but " + why + ": no takeover, the record stays")
}

func endOwned(cmd *exec.Cmd, kind string, keep bool) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	kept := cmdKept(cmd)
	if keep && kept {
		logLine("keep sessions: ssg " + kind + " pid " + strconv.Itoa(cmd.Process.Pid) + " stays running after the quit")
		return
	}
	_ = cmd.Process.Kill()
	if kept {
		clearOwned(kind, cmd.Process.Pid)
	}
}

func endTaken(p *ownedProc, kind string) {
	if p == nil {
		return
	}
	if why := p.whyNotLive(kind); why == "" {
		if err := signalTaken(p.Pid); err != nil {
			logLine("keep sessions: stop of ssg " + kind + " failed: " + err.Error())
			return
		}
		if !waitForPidExit(p.Pid, takenStopWait) {
			logLine("keep sessions: ssg " + kind + " pid " + strconv.Itoa(p.Pid) + " still runs after the stop signal, so its record stays")
			return
		}
	} else if !p.ended() {
		logLine("keep sessions: ssg " + kind + " pid " + strconv.Itoa(p.Pid) + " still runs, but " + why + ": no signal, so its record stays")
		return
	}
	clearOwned(kind, p.Pid)
}

func stopHandles(h *Handles, force bool) {
	if h == nil {
		return
	}
	keep := !force && KeepSessions()
	if !h.Adopted {
		endOwned(h.Server, "serve", keep)
		endOwned(h.Daemon, "daemon", keep)
	}
	if !keep {
		endTaken(h.takenServe, "serve")
		endTaken(h.takenDaemon, "daemon")
	}
}

func KeptChildRunning(h *Handles) bool {
	if h != nil && h.hasTaken() {
		return true
	}
	running := false
	keptCmds.Range(func(_, _ any) bool {
		running = true
		return false
	})
	return running
}

func (h *Handles) hasTaken() bool { return h.takenServe != nil || h.takenDaemon != nil }
