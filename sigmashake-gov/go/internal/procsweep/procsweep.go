package procsweep

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type ProcInfo struct {
	PID     int
	PPID    int
	Cmdline string
	Cwd     string
}

type Logger interface {
	Info(msg string)
	Warn(msg string)
}

var (
	enumerate    = enumerateImpl
	getpid       = os.Getpid
	sendSignal   = sendSignalImpl
	processAlive = processAliveImpl
	sleep        = time.Sleep
	selfDevFn    = SelfIsDev
	ancestorsOf  = CollectAncestorPids
	cwdOf        = cwdOfImpl
)

const cwdLookupTimeout = 750 * time.Millisecond

func cwdOfImpl(pid int) string {
	if pid <= 0 {
		return ""
	}
	switch runtime.GOOS {
	case "linux":
		link, err := os.Readlink(filepath.Join(procRoot, strconv.Itoa(pid), "cwd"))
		if err != nil {
			return ""
		}
		return link
	case "windows":
		return ""
	}
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		lsof = "/usr/sbin/lsof"
	}
	ctx, cancel := context.WithTimeout(context.Background(), cwdLookupTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, lsof, "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn")
	winhide.Hide(cmd)
	cmd.WaitDelay = cwdLookupTimeout
	stdout, err := cmd.Output()
	if err != nil {
		return ""
	}
	return parseLsofCwd(string(stdout))
}

func parseLsofCwd(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if path, ok := strings.CutPrefix(line, "n"); ok {
			if strings.HasPrefix(path, "/") {
				return path
			}
			return ""
		}
	}
	return ""
}

func processCwd(p ProcInfo) string {
	if p.Cwd != "" {
		return p.Cwd
	}
	return cwdOf(p.PID)
}

func FindMatchingProcesses(predicate func(cmdline string) bool) []ProcInfo {
	return enumerate(predicate)
}

func enumerateImpl(predicate func(cmdline string) bool) []ProcInfo {
	switch runtime.GOOS {
	case "linux":
		return findLinux(predicate)
	case "windows":
		return findWindows(predicate)
	default:
		return findPosix(predicate)
	}
}

var pidDirRe = regexp.MustCompile(`^\d+$`)

func findLinux(predicate func(cmdline string) bool) []ProcInfo {
	out := []ProcInfo{}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return out
	}
	for _, ent := range entries {
		name := ent.Name()
		if !pidDirRe.MatchString(name) {
			continue
		}
		pid, _ := strconv.Atoi(name)
		raw, err := os.ReadFile("/proc/" + name + "/cmdline")
		if err != nil {
			continue
		}
		cmdline := strings.ReplaceAll(strings.TrimRight(string(raw), "\x00"), "\x00", " ")
		if cmdline == "" || !predicate(cmdline) {
			continue
		}
		ppid := 0
		if status, err := os.ReadFile("/proc/" + name + "/status"); err == nil {
			ppid = parsePPidStatus(string(status))
		}
		cwd := ""
		if link, err := os.Readlink("/proc/" + name + "/cwd"); err == nil {
			cwd = link
		}
		out = append(out, ProcInfo{PID: pid, PPID: ppid, Cmdline: cmdline, Cwd: cwd})
	}
	return out
}

var ppidStatusRe = regexp.MustCompile(`(?m)^PPid:\s+(\d+)`)

func parsePPidStatus(status string) int {
	if m := ppidStatusRe.FindStringSubmatch(status); m != nil {
		v, _ := strconv.Atoi(m[1])
		return v
	}
	return 0
}

var psLineRe = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(.+)$`)

func findPosix(predicate func(cmdline string) bool) []ProcInfo {
	out := []ProcInfo{}
	cmd := exec.Command("ps", "-A", "-o", "pid=,ppid=,command=")
	winhide.Hide(cmd)
	stdout, err := cmd.Output()
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(strings.NewReader(string(stdout)))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		m := psLineRe.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		pid, _ := strconv.Atoi(m[1])
		ppid, _ := strconv.Atoi(m[2])
		cmdline := m[3]
		if !predicate(cmdline) {
			continue
		}
		out = append(out, ProcInfo{PID: pid, PPID: ppid, Cmdline: cmdline})
	}
	return out
}

type winProcRow struct {
	ProcessID       int    `json:"ProcessId"`
	ParentProcessID int    `json:"ParentProcessId"`
	CommandLine     string `json:"CommandLine"`
}

func findWindows(predicate func(cmdline string) bool) []ProcInfo {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,CommandLine | ConvertTo-Json -Compress")
	winhide.Hide(cmd)
	stdout, err := cmd.Output()
	if err != nil {
		return []ProcInfo{}
	}
	return parseWinProcRows(string(stdout), predicate)
}

func parseWinProcRows(stdout string, predicate func(cmdline string) bool) []ProcInfo {
	out := []ProcInfo{}
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" {
		return out
	}
	var rows []winProcRow
	if strings.HasPrefix(trimmed, "[") {
		if json.Unmarshal([]byte(trimmed), &rows) != nil {
			return out
		}
	} else {
		var one winProcRow
		if json.Unmarshal([]byte(trimmed), &one) != nil {
			return out
		}
		rows = []winProcRow{one}
	}
	for _, r := range rows {
		if r.ProcessID == 0 || r.CommandLine == "" || !predicate(r.CommandLine) {
			continue
		}
		out = append(out, ProcInfo{PID: r.ProcessID, PPID: r.ParentProcessID, Cmdline: r.CommandLine})
	}
	return out
}

func CollectAncestorPids(pid int) map[int]bool {
	set := map[int]bool{pid: true}
	if runtime.GOOS == "linux" {
		walkAncestorsProc(pid, set)
		return set
	}
	all := enumerate(func(string) bool { return true })
	parent := make(map[int]int, len(all))
	for _, p := range all {
		parent[p.PID] = p.PPID
	}
	walkAncestorsMap(pid, set, parent)
	return set
}

func walkAncestorsProc(pid int, set map[int]bool) {
	cur := pid
	for depth := 0; depth < 64; depth++ {
		status, err := os.ReadFile("/proc/" + strconv.Itoa(cur) + "/status")
		if err != nil {
			break
		}
		ppid := parsePPidStatus(string(status))
		if ppid == 0 || set[ppid] {
			break
		}
		set[ppid] = true
		if ppid <= 1 {
			break
		}
		cur = ppid
	}
}

func walkAncestorsMap(pid int, set map[int]bool, parent map[int]int) {
	cur := pid
	for depth := 0; depth < 64; depth++ {
		ppid, ok := parent[cur]
		if !ok || ppid == 0 || set[ppid] {
			break
		}
		set[ppid] = true
		if ppid <= 1 {
			break
		}
		cur = ppid
	}
}

func SelfIsDev() bool {
	if os.Getenv("SSG_DEV") == "1" || os.Getenv("SSG_SOURCE_ENTRY") != "" {
		return true
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return exeLooksDev(exe)
}

func exeLooksDev(exe string) bool {
	lower := strings.ToLower(exe)
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(exe, "\\", "/")))
	if strings.HasSuffix(base, ".test") || base == "bun" || base == "bun.exe" {
		return true
	}
	if strings.Contains(lower, "/go-build") || strings.Contains(lower, `\go-build`) {
		return true
	}
	tmp := strings.ToLower(os.TempDir())
	return tmp != "" && strings.HasPrefix(lower, tmp)
}

func isDevClassCmdline(cmdline string) bool {
	if strings.Contains(cmdline, "cli.ts") || strings.Contains(cmdline, "CLI.TS") {
		return true
	}
	if strings.Contains(cmdline, "serve-dev") {
		return true
	}
	if strings.Contains(cmdline, "/go-build") || strings.Contains(cmdline, "\\go-build") {
		return true
	}
	if strings.Contains(cmdline, ".test ") || strings.HasSuffix(cmdline, ".test") {
		return true
	}
	if bunWordRe.MatchString(cmdline) && tsTokenRe.MatchString(cmdline) {
		return true
	}
	return false
}

var (
	bunWordRe = regexp.MustCompile(`\bbun\b`)
	tsTokenRe = regexp.MustCompile(`\.ts(\s|$|['"])`)
)

type TerminateOptions struct {
	Grace    time.Duration
	KillWait time.Duration
	Poll     time.Duration
}

func (o TerminateOptions) withDefaults() TerminateOptions {
	if o.Grace == 0 {
		o.Grace = 3 * time.Second
	}
	if o.KillWait == 0 {
		o.KillWait = 1 * time.Second
	}
	if o.Poll == 0 {
		o.Poll = 100 * time.Millisecond
	}
	return o
}

func TerminateProcesses(_ []int, _ TerminateOptions) int {
	return 0
}

func pollUntilGone(alive map[int]bool, window, poll time.Duration) {
	deadline := time.Now().Add(window)
	for len(alive) > 0 && time.Now().Before(deadline) {
		sleep(poll)
		for pid := range alive {
			if !processAlive(pid) {
				delete(alive, pid)
			}
		}
	}
}

func sendSignalImpl(pid int, sig syscall.Signal) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := p.Signal(sig); err != nil {
		if sig == syscall.SIGTERM || sig == syscall.SIGKILL {
			return p.Kill()
		}
		return err
	}
	return nil
}

func processAliveImpl(pid int) bool {
	if pid <= 1 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	if err == nil {
		return true
	}
	return err == syscall.EPERM
}
