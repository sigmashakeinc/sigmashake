package daemon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var DefaultPorts = []int{5599, 5600, 5601, 5602, 5603}

var execCommandSeam = exec.Command

var waitForPortBudget = 60

var waitForPortInterval = 200 * time.Millisecond

var spawnCommandSeam = exec.Command

var goos = runtime.GOOS

type Handles struct {
	Daemon        *exec.Cmd
	Server        *exec.Cmd
	DashboardPort int
	portVoid      atomic.Bool
	Adopted       bool
	AdoptedPID    int

	liveServePID            int
	liveServeStart          uint64
	takenServe, takenDaemon *ownedProc
}

type WizardState struct {
	Profile         *string `json:"profile"`
	Agent           *string `json:"agent"`
	AuthCompleted   *bool   `json:"authCompleted"`
	SetupCompleted  bool    `json:"setupCompleted"`
	TermsAccepted   *bool   `json:"termsAccepted"`
	TermsVersion    *string `json:"termsVersion"`
	TermsAcceptedAt *string `json:"termsAcceptedAt"`
	DataHome        *string `json:"dataHome"`
}

func SigmashakeHome() string {
	if v := os.Getenv("SIGMASHAKE_HOME"); v != "" {
		return v
	}
	if v := os.Getenv("SIGMASHAKE_DIR"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".sigmashake")
}

var shellInjectedEnv struct {
	mu   sync.Mutex
	keys []string
}

func SetShellInjectedEnv(keys ...string) {
	shellInjectedEnv.mu.Lock()
	defer shellInjectedEnv.mu.Unlock()
	shellInjectedEnv.keys = append([]string(nil), keys...)
}

func shellInjectedEnvKeys() []string {
	shellInjectedEnv.mu.Lock()
	defer shellInjectedEnv.mu.Unlock()
	return append([]string(nil), shellInjectedEnv.keys...)
}

func SsgEnv() []string {
	env := filterEnvKey(os.Environ(), "SIGMASHAKE_HOME")
	for _, key := range shellInjectedEnvKeys() {
		env = filterEnvKey(env, key)
	}
	env = append(env,
		"SSG_DESKTOP=1",
		"SSG_DESKTOP_VARIANT=wails",
		"SIGMASHAKE_HOME="+SigmashakeHome(),
		"SSG_SUPERVISOR=desktop-linux",
	)
	return env
}

func serveEnv(env []string) []string {
	return append(filterEnvKey(env, "SSG_NO_BROWSER"), "SSG_NO_BROWSER=1")
}

func filterEnvKey(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func ResolveSsgBinary() (string, error) {
	exe := "ssg"
	if runtime.GOOS == "windows" {
		exe = "ssg.exe"
	}

	for _, tier := range []func(exe string) string{
		ssgFromEnv, ssgFromBundle, ssgFromHome, ssgFromWellKnownDirs, ssgFromPath,
	} {
		if p := tier(exe); p != "" {
			return p, nil
		}
	}

	return "", fmt.Errorf("ssg binary not found — install it first: " +
		"download a build from https://github.com/sigmashakeinc/sigmashake/releases " +
		"or run 'curl -fsSL https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.sh | sh'. " +
		"Then relaunch. You can also set $SSG_BIN or place the binary at ~/.sigmashake/bin/ssg. " +
		"Docs: https://docs.sigmashake.com/install-linux")
}

func firstExistingPath(paths ...string) string {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func ssgFromEnv(string) string {
	if v := os.Getenv("SSG_BIN"); v != "" {
		return firstExistingPath(v)
	}
	return ""
}

func ssgFromBundle(exe string) string {
	ex, _ := os.Executable()
	if ex == "" {
		return ""
	}
	return firstExistingPath(
		filepath.Join(filepath.Dir(ex), "binaries", exe),
		filepath.Join(filepath.Dir(ex), "..", "Resources", "app", "binaries", exe),
	)
}

func ssgFromHome(exe string) string {
	if isMASBuild() {
		return ""
	}
	return firstExistingPath(filepath.Join(SigmashakeHome(), "bin", exe))
}

func ssgFromWellKnownDirs(string) string {
	if isMASBuild() {
		return ""
	}
	return firstExistingPath(wellKnownSsgCandidates()...)
}

func ssgFromPath(string) string {
	if isMASBuild() {
		return ""
	}
	p, err := exec.LookPath("ssg")
	if err != nil {
		return ""
	}
	return p
}

var wellKnownSsgCandidatesHomeSeam string

func wellKnownSsgCandidates() []string {
	home := wellKnownSsgCandidatesHomeSeam
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return nil
	}
	const bin = "ssg"
	out := []string{
		filepath.Join(home, ".local", "share", "pnpm", "bin", bin),
		filepath.Join(home, ".local", "bin", bin),
		filepath.Join(home, ".npm-global", "bin", bin),
		filepath.Join(home, ".volta", "bin", bin),
		filepath.Join(home, ".cargo", "bin", bin),
		filepath.Join(home, ".bun", "bin", bin),
		"/usr/local/bin/" + bin,
		"/home/linuxbrew/.linuxbrew/bin/" + bin,
	}
	nvmRoot := filepath.Join(home, ".nvm", "versions", "node")
	if entries, err := os.ReadDir(nvmRoot); err == nil {
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].IsDir() {
				out = append(out, filepath.Join(nvmRoot, entries[i].Name(), "bin", bin))
			}
		}
	}
	return out
}

func BundledSsgVersion(ssgPath string) string {
	cmd := execCommandSeam(ssgPath, "--version")
	if cmd.Env == nil {
		cmd.Env = SsgEnv()
	} else {
		cmd.Env = append(cmd.Env,
			"SSG_DESKTOP=1",
			"SSG_DESKTOP_VARIANT=wails",
		)
	}
	raw, err := cmd.Output()
	if err != nil {
		return ""
	}
	return extractSemver(string(raw))
}

func isVersionByte(c byte) bool {
	switch {
	case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		return true
	}
	return c == '.' || c == '-' || c == '+'
}

func extractSemver(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		end := i
		for end < len(s) && isVersionByte(s[end]) {
			end++
		}
		if v := s[i:end]; strings.Count(v, ".") >= 2 {
			return v
		}
	}
	return ""
}

func probePort(port int, timeout time.Duration) bool {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode < 500
}

func probeServeVersion(port int, timeout time.Duration) (version string, pid int) {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/health", port), nil)
	if err != nil {
		return "", 0
	}
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		return "", 0
	}
	defer resp.Body.Close()
	var body struct {
		Version string `json:"version"`
		Pid     int    `json:"pid"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", 0
	}
	return body.Version, body.Pid
}

type ProtectionStatus struct {
	Status             string
	SsgVersion         string
	SsgLatestVersion   string
	ProtectedFileCount int
	DriftOpenCount     int
	DriftCriticalOpen  int
	LastEventAt        int64
	Present            bool
	Enabled            bool
	SsgUpdateAvailable bool
}

type configGuardEmbed struct {
	ProtectionEnabled  bool   `json:"protectionEnabled"`
	ProtectedFileCount int    `json:"protectedFileCount"`
	LastScanAt         int64  `json:"lastScanAt"`
	Status             string `json:"status"`
	DriftOpenCount     int    `json:"driftOpenCount"`
	DriftCriticalOpen  int    `json:"driftCriticalOpen"`
	LastEventAt        int64  `json:"lastEventAt"`
}

type MemoryProtectionStatus struct {
	Present            bool
	Enabled            bool
	Status             string
	ProtectedFileCount int
	DriftOpenCount     int
	DriftCriticalOpen  int
	LastEventAt        int64
}

func (m MemoryProtectionStatus) IsTamper() bool {
	if !m.Present || !m.Enabled {
		return false
	}
	return m.Status == "tamper" || m.DriftCriticalOpen > 0
}

func (m MemoryProtectionStatus) BadgeLabel() string {
	switch {
	case !m.Present:
		return "Memory Guard: status unknown"
	case !m.Enabled || m.Status == "disabled":
		return "Memory Guard: off"
	case m.Status == "tamper" || m.DriftCriticalOpen > 0:
		return "Memory Guard: tamper detected"
	case m.Status == "attention":
		if m.DriftOpenCount > 0 {
			return fmt.Sprintf("Memory Guard: %d change(s) to review", m.DriftOpenCount)
		}
		return "Memory Guard: changes to review"
	case m.Status == "stale":
		return "Memory Guard: re-checking..."
	case m.Status == "protected":
		return fmt.Sprintf("Memory Guard: protected (%d watched)", m.ProtectedFileCount)
	default:
		return "Memory Guard: status unknown"
	}
}

func (m MemoryProtectionStatus) Tooltip() string {
	switch {
	case !m.Present:
		return "Memory Guard: status unknown"
	case !m.Enabled || m.Status == "disabled":
		return "Memory Guard: off"
	case m.Status == "tamper" || m.DriftCriticalOpen > 0:
		return "Memory Guard: AI-agent memory tamper detected"
	case m.Status == "attention":
		return "Memory Guard: protected memory changed - review"
	case m.Status == "stale":
		return "Memory Guard: re-checking protected files"
	case m.Status == "protected":
		return "Memory Guard: protected"
	default:
		return "Memory Guard: status unknown"
	}
}

func (p ProtectionStatus) SsgUpdateLabel() string {
	if !p.SsgUpdateAvailable {
		return ""
	}
	if p.SsgLatestVersion != "" {
		return fmt.Sprintf("SSG update available - v%s", p.SsgLatestVersion)
	}
	return "SSG update available"
}

func (p ProtectionStatus) IsTamper() bool {
	if !p.Present || !p.Enabled {
		return false
	}
	return p.Status == "tamper" || p.DriftCriticalOpen > 0
}

func (p ProtectionStatus) BadgeLabel() string {
	switch {
	case !p.Present:
		return "Config Guard: status unknown"
	case !p.Enabled || p.Status == "disabled":
		return "Config Guard: off"
	case p.Status == "tamper" || p.DriftCriticalOpen > 0:
		return "Config Guard: tamper detected"
	case p.Status == "attention":
		if p.DriftOpenCount > 0 {
			return fmt.Sprintf("Config Guard: %d change(s) to review", p.DriftOpenCount)
		}
		return "Config Guard: changes to review"
	case p.Status == "stale":
		return "Config Guard: re-checking..."
	case p.Status == "protected":
		return fmt.Sprintf("Config Guard: protected (%d watched)", p.ProtectedFileCount)
	default:
		return "Config Guard: status unknown"
	}
}

func (p ProtectionStatus) Tooltip() string {
	switch {
	case !p.Present:
		return "Config Guard: status unknown"
	case !p.Enabled || p.Status == "disabled":
		return "Config Guard: off"
	case p.Status == "tamper" || p.DriftCriticalOpen > 0:
		return "Config Guard: AI-agent config tamper detected"
	case p.Status == "attention":
		return "Config Guard: protected config changed - review"
	case p.Status == "stale":
		return "Config Guard: re-checking protected files"
	case p.Status == "protected":
		return "Config Guard: protected"
	default:
		return "Config Guard: status unknown"
	}
}

func ProbeConfigGuardHealth(port int, timeout time.Duration) ProtectionStatus {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/health", port), nil)
	if err != nil {
		return ProtectionStatus{Present: false}
	}
	resp, err := client.Do(req)
	if err != nil {
		return ProtectionStatus{Present: false}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ProtectionStatus{Present: false}
	}
	var body struct {
		ConfigGuard     *configGuardEmbed `json:"configGuard"`
		Version         string            `json:"version"`
		UpdateAvailable bool              `json:"updateAvailable"`
		LatestVersion   string            `json:"latestVersion"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return ProtectionStatus{Present: false}
	}
	if body.ConfigGuard == nil {
		return ProtectionStatus{
			Present:            false,
			SsgVersion:         body.Version,
			SsgUpdateAvailable: body.UpdateAvailable,
			SsgLatestVersion:   body.LatestVersion,
		}
	}
	cg := body.ConfigGuard
	return ProtectionStatus{
		Present:            true,
		Enabled:            cg.ProtectionEnabled,
		Status:             cg.Status,
		ProtectedFileCount: cg.ProtectedFileCount,
		DriftOpenCount:     cg.DriftOpenCount,
		DriftCriticalOpen:  cg.DriftCriticalOpen,
		LastEventAt:        cg.LastEventAt,
		SsgVersion:         body.Version,
		SsgUpdateAvailable: body.UpdateAvailable,
		SsgLatestVersion:   body.LatestVersion,
	}
}

func ProbeProtectionHealth(port int, timeout time.Duration) (ProtectionStatus, MemoryProtectionStatus) {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/health", port), nil)
	if err != nil {
		return ProtectionStatus{Present: false}, MemoryProtectionStatus{Present: false}
	}
	resp, err := client.Do(req)
	if err != nil {
		return ProtectionStatus{Present: false}, MemoryProtectionStatus{Present: false}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ProtectionStatus{Present: false}, MemoryProtectionStatus{Present: false}
	}
	var body struct {
		ConfigGuard     *configGuardEmbed `json:"configGuard"`
		MemoryGuard     *configGuardEmbed `json:"memoryGuard"`
		Version         string            `json:"version"`
		UpdateAvailable bool              `json:"updateAvailable"`
		LatestVersion   string            `json:"latestVersion"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return ProtectionStatus{Present: false}, MemoryProtectionStatus{Present: false}
	}

	cfg := ProtectionStatus{
		Present:            false,
		SsgVersion:         body.Version,
		SsgUpdateAvailable: body.UpdateAvailable,
		SsgLatestVersion:   body.LatestVersion,
	}
	if cg := body.ConfigGuard; cg != nil {
		cfg.Present = true
		cfg.Enabled = cg.ProtectionEnabled
		cfg.Status = cg.Status
		cfg.ProtectedFileCount = cg.ProtectedFileCount
		cfg.DriftOpenCount = cg.DriftOpenCount
		cfg.DriftCriticalOpen = cg.DriftCriticalOpen
		cfg.LastEventAt = cg.LastEventAt
	}

	mem := MemoryProtectionStatus{Present: false}
	if mg := body.MemoryGuard; mg != nil {
		mem.Present = true
		mem.Enabled = mg.ProtectionEnabled
		mem.Status = mg.Status
		mem.ProtectedFileCount = mg.ProtectedFileCount
		mem.DriftOpenCount = mg.DriftOpenCount
		mem.DriftCriticalOpen = mg.DriftCriticalOpen
		mem.LastEventAt = mg.LastEventAt
	}

	return cfg, mem
}

func isPortBindable(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func firstDefaultPort() (int, bool) {
	if len(DefaultPorts) == 0 {
		return 0, false
	}
	return DefaultPorts[0], true
}

func findFreePort() (int, error) { return findFreePortExcluding(nil) }

func findFreePortExcluding(skip map[int]bool) (int, error) {
	for _, p := range DefaultPorts {
		if !skip[p] && isPortBindable(p) {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free port available in %v", DefaultPorts)
}

func waitForPort(port int) bool {
	for i := 0; i < waitForPortBudget; i++ {
		if probePort(port, 250*time.Millisecond) {
			return true
		}
		time.Sleep(waitForPortInterval)
	}
	return false
}

func IsAlive(h *Handles) bool {
	port := h.Port()
	if port == 0 {
		return false
	}
	if !probePort(port, 2*time.Second) {
		return false
	}
	if h.Server != nil && h.Server.Process != nil {
		if why := serveOwnsPortSeam(h.Server.Process.Pid, port); why != "" {
			logLine(fmt.Sprintf("serve child PID=%d does not own :%d (%s) — not alive", h.Server.Process.Pid, port, why))
			return false
		}
	}
	return true
}

var portListeningSeam = portListening

func portListening(port int) bool {
	inodes, err := listeningInodes(port)
	return err == nil && len(inodes) > 0
}

func ForeignOwnsPort(h *Handles) bool {
	port := h.Port()
	if port == 0 {
		return false
	}
	pid, ok := watchedServePid(h)
	if !ok {
		return false
	}
	if !portListeningSeam(port) {
		return false
	}
	if adoptedServeReplaced(h, pid) {
		logLine(fmt.Sprintf("a foreign process owns :%d: the adopted serve PID=%d is gone or its pid was reused", port, pid))
		return true
	}
	if why := serveOwnsPortSeam(pid, port); why != "" {
		logLine(fmt.Sprintf("a foreign process owns :%d, not the serve PID=%d (%s)", port, pid, why))
		return true
	}
	return false
}

func watchedServePid(h *Handles) (int, bool) {
	switch {
	case h.Server != nil && h.Server.Process != nil:
		return h.Server.Process.Pid, true
	case h.Adopted && h.liveServePID > 0:
		return h.liveServePID, true
	}
	return 0, false
}

func adoptedServeReplaced(h *Handles, pid int) bool {
	if h.Server != nil || h.liveServeStart == 0 {
		return false
	}
	now, ok := startTicks(pid)
	return !ok || now != h.liveServeStart
}

func (h *Handles) RecordAdoptedServe(pid int) {
	if h == nil || pid <= 0 {
		return
	}
	h.liveServePID = pid
	h.liveServeStart, _ = startTicks(pid)
}

type scanResult struct {
	adoptPort  int
	unitOwned  bool
	version    string
	pid        int
	stale      []int
	stalePorts map[int][]int
}

func scanPorts(ssgPath, bundledVersion string, bundledCommit int64) scanResult {
	var stale []int
	var ports map[int][]int
	for _, p := range DefaultPorts {
		if !probePort(p, 250*time.Millisecond) {
			continue
		}
		id := probeServeIdentity(p, 1500*time.Millisecond)
		if res, adopt := adoptDecision(p, id, bundledVersion, bundledCommit); adopt {
			if refuseAdopt("not adopted, not signalled, no token sent", res.pid, p, ssgPath) {
				continue
			}
			return res
		}
		if id.pid > 0 {
			stale, ports = noteStale(stale, ports, id.pid, p)
		}
	}
	return scanResult{adoptPort: -1, stale: stale, stalePorts: ports}
}

func noteStale(stale []int, ports map[int][]int, pid, p int) ([]int, map[int][]int) {
	if ports == nil {
		ports = map[int][]int{}
	}
	if _, seen := ports[pid]; !seen {
		stale = append(stale, pid)
	}
	ports[pid] = append(ports[pid], p)
	return stale, ports
}

func adoptDecision(p int, id serveIdentity, bundledVersion string, bundledCommit int64) (scanResult, bool) {
	if bundledVersion != "" && id.version == bundledVersion {
		return scanResult{adoptPort: p, version: id.version, pid: id.pid}, true
	}
	if id.pid <= 0 {
		return scanResult{}, false
	}
	if protected, _ := serveUnitProtected(id.pid); protected {
		return scanResult{adoptPort: p, unitOwned: true, version: id.version, pid: id.pid}, true
	}
	if downgradeGuardOff() {
		return scanResult{}, false
	}
	if allow, _ := Decide(id.commitUnix, bundledCommit); allow {
		return scanResult{}, false
	}
	logLine(fmt.Sprintf("downgrade refused: live ssg serve v%s (commit %d) on :%d is newer than bundled v%s (commit %d, 0 = unknown) — adopting it; set %s=1 to override",
		id.version, id.commitUnix, p, bundledVersion, bundledCommit, allowDowngradeEnv))
	return scanResult{adoptPort: p, version: id.version, pid: id.pid}, true
}

func scanDefaultPorts(bundledVersion string, bundledCommit int64) (adoptPort int, staleServePids []int) {
	r := scanPorts("", bundledVersion, bundledCommit)
	return r.adoptPort, r.stale
}

var reapStaleCohortSeam = reapStaleCohort

func reapStaleCohort(staleServePids []int, ports map[int][]int) {
	signalled, skipped := 0, 0
	for _, pid := range staleServePids {
		if protected, why := serveUnitProtected(pid); protected {
			skipped++
			logLine(fmt.Sprintf("not reaping serve pid %d: %s", pid, why))
			continue
		}
		pidfd, err := pidfdOpenSeam(pid)
		if err != nil {
			skipped++
			logLine(fmt.Sprintf("serve PID=%d: no pidfd (%v) — not signalled, failing closed, leaving it alone", pid, err))
			continue
		}
		port, why := proveStalePid(pid, ports[pid])
		if why != "" {
			skipped++
			logLine(fmt.Sprintf("serve on :%d names PID=%d, but %s — not signalled, leaving it alone", port, pid, why))
			pidfdCloseSeam(pidfd)
			continue
		}
		err = signalPidSeam(pid, pidfd)
		pidfdCloseSeam(pidfd)
		switch {
		case err == nil:
			signalled++
		case errors.Is(err, syscall.ESRCH):
			logLine(fmt.Sprintf("serve on :%d PID=%d ended before the signal", port, pid))
			signalled++
		default:
			skipped++
			logLine(fmt.Sprintf("serve on :%d PID=%d: the signal through the pidfd failed (%v)", port, pid, err))
		}
	}
	if skipped == 0 {
		_ = os.Remove(filepath.Join(SigmashakeHome(), "servd.pid"))
	}
	if signalled > 0 || skipped == 0 {
		time.Sleep(600 * time.Millisecond)
	}
}

func proveStalePid(pid int, ports []int) (port int, why string) {
	why = "the scan did not record the port of this serve"
	for _, p := range ports {
		port = p
		if why = serveReapRefusalSeam(pid, p); why == "" {
			return p, ""
		}
	}
	return port, why
}

var procRoot = "/proc"

func readCmdline(pid int) (cmdline string, ok bool) {
	if pid <= 0 {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return "", false
	}
	return strings.ReplaceAll(string(raw), "\x00", " "), true
}

func processAlive(pid int, cmdlineNeedle string) bool {
	cmdline, ok := readCmdline(pid)
	if !ok {
		return false
	}
	return strings.Contains(cmdline, cmdlineNeedle)
}

func procDirExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	_, err := os.Stat(filepath.Join(procRoot, strconv.Itoa(pid)))
	return err == nil
}

func ReapStaleDaemon() (status string, detail string) {
	return reapStalePidFile(filepath.Join(SigmashakeHome(), "evald.pid"), "daemon", "an ssg eval daemon")
}

func ReapStaleServe() (status string, detail string) {
	return reapStalePidFile(filepath.Join(SigmashakeHome(), "servd.pid"), "serve", "an ssg serve")
}

var reapStaleDaemonSeam = ReapStaleDaemon
var reapStaleServeSeam = ReapStaleServe

func removeIfUnchanged(pidPath, originalFirstLine string) (removed bool, err error) {
	raw, readErr := os.ReadFile(pidPath)
	if readErr != nil {
		return false, nil
	}
	current := strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
	if current != originalFirstLine {
		return false, nil
	}
	if rmErr := os.Remove(pidPath); rmErr != nil {
		return false, rmErr
	}
	return true, nil
}

func reapStalePidFile(pidPath, subcommandLabel, humanLabel string) (status, detail string) {
	raw, err := os.ReadFile(pidPath)
	if err != nil {
		return "absent", fmt.Sprintf("no pid file at %s — nothing to reap", pidPath)
	}
	pidStr := strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
	pid, convErr := strconv.Atoi(pidStr)
	if convErr != nil {
		pid = 0
	}

	switch {
	case !procDirExists(pid):
		return cleanStalePidFile(pidPath, pidStr, fmt.Sprintf("pid %q", pidStr), "is not a live process", "not a live process")

	case processAlive(pid, "ssg") && processAlive(pid, subcommandLabel):
		return "live", fmt.Sprintf("%s (pid %d) is alive and confirmed via cmdline", humanLabel, pid)
	}

	if _, readable := readCmdline(pid); readable {
		notOurs := "exists but is not " + humanLabel
		return cleanStalePidFile(pidPath, pidStr, fmt.Sprintf("pid %d", pid), notOurs, notOurs)
	}
	return "blocked", fmt.Sprintf(
		"pid %d at %s exists but its cmdline could not be read to confirm it is %s "+
			"(permission denied, or restricted /proc access) — leaving the pid file in place",
		pid, pidPath, humanLabel)
}

func cleanStalePidFile(pidPath, pidStr, who, isDesc, doneDesc string) (status, detail string) {
	switch removed, rmErr := removeIfUnchanged(pidPath, pidStr); {
	case rmErr != nil:
		return "stale-unremoved", fmt.Sprintf("%s at %s %s, but removing the stale pid file failed: %v — proceeding to spawn regardless", who, pidPath, isDesc, rmErr)
	case !removed:
		return "stale-unremoved", fmt.Sprintf("%s at %s appeared stale but the file changed before removal (likely an independently started ssg process) — left in place, proceeding to spawn regardless", who, pidPath)
	default:
		return "cleaned-stale", fmt.Sprintf("removed stale pid file %s (%s %s)", pidPath, who, doneDesc)
	}
}

func applySpawnEnv(cmd *exec.Cmd, env []string) {
	if cmd.Env == nil {
		cmd.Env = env
	} else {
		cmd.Env = append(cmd.Env, env...)
	}
}

func Start(ssgPath string, env []string) (h *Handles, err error) {
	defer func() { recordProvenServe(h, err) }()
	if h := adoptCanonicalServe(ssgPath); h != nil {
		return takeOverIfOurs(h), nil
	}

	logLine("daemon.Start: resolving bundled version")
	bundledVersion := BundledSsgVersion(ssgPath)

	scan := scanPorts(ssgPath, bundledVersion, BundledBuildInfo(ssgPath).CommitUnix)
	if h := adoptFromScan(scan, bundledVersion); h != nil {
		return takeOverIfOurs(h), nil
	}

	if len(scan.stale) > 0 {
		logLine(fmt.Sprintf("reaping %d stale ssg serve process(es)", len(scan.stale)))
		reapStaleCohortSeam(scan.stale, scan.stalePorts)
	}

	daemonStatus, err := preSpawnReap()
	if err != nil {
		return nil, err
	}

	daemonCmd, err := spawnDaemon(ssgPath, env, daemonStatus)
	if err != nil {
		return nil, err
	}

	serverCmd, port, err := spawnServeOnFreePort(ssgPath, env)
	if err != nil {
		killIfSet(daemonCmd)
		return nil, err
	}

	return spawnedHandles(daemonCmd, serverCmd, port), nil
}

var spawnServeSeam = spawnServe

func spawnServeOnFreePort(ssgPath string, env []string) (*exec.Cmd, int, error) {
	foreign := map[int]bool{}
	for {
		port, err := findFreePortExcluding(foreign)
		if err != nil {
			return nil, 0, fmt.Errorf("no free port for ssg serve in %v", DefaultPorts)
		}

		serverCmd, err := spawnServeSeam(ssgPath, port, env)
		if err != nil {
			return nil, 0, err
		}
		logLine(fmt.Sprintf("spawned ssg serve PID=%d on :%d", serverCmd.Process.Pid, port))

		if !waitForPort(port) {
			_ = serverCmd.Process.Kill()
			return nil, 0, servNotReadyError(port)
		}

		if why := serveOwnsPortSeam(serverCmd.Process.Pid, port); why != "" {
			logLine(fmt.Sprintf("port :%d answers, but our ssg serve PID=%d does not own it (%s) — a foreign process holds the port; stopping our child and trying the next free port",
				port, serverCmd.Process.Pid, why))
			_ = serverCmd.Process.Kill()
			foreign[port] = true
			continue
		}
		return serverCmd, port, nil
	}
}

func spawnedHandles(daemonCmd, serverCmd *exec.Cmd, port int) *Handles {
	h := &Handles{
		Daemon:        daemonCmd,
		Server:        serverCmd,
		DashboardPort: port,
		Adopted:       false,
	}
	if daemonCmd == nil {
		h = takeOverIfOurs(h)
	}
	return h
}

func adoptCanonicalServe(ssgPath string) *Handles {
	canonicalPort, ok := firstDefaultPort()
	if !ok || !probePort(canonicalPort, 250*time.Millisecond) {
		return nil
	}
	v, pid := probeServeVersion(canonicalPort, 1500*time.Millisecond)
	if pid <= 0 || v == "" {
		return nil
	}
	if refuseAdopt("not adopted, not signalled, no token sent", pid, canonicalPort, ssgPath) {
		return nil
	}
	logLine(fmt.Sprintf(
		"adopted live ssg serve (v%s, pid %d) on canonical port :%d — no spawn, no port fallback",
		v, pid, canonicalPort))
	h := &Handles{
		DashboardPort: canonicalPort,
		Adopted:       true,
		AdoptedPID:    pid,
	}
	h.RecordAdoptedServe(pid)
	return h
}

func adoptFromScan(scan scanResult, bundledVersion string) *Handles {
	if scan.adoptPort < 0 {
		return nil
	}
	if scan.unitOwned {
		logLine(fmt.Sprintf(
			"unit-owned ssg serve (v%s, pid %d, %s) holds :%d — bundled v%s differs; no reap, no spawn",
			scan.version, scan.pid, serveUnitName, scan.adoptPort, bundledVersion))
		h := &Handles{
			DashboardPort: scan.adoptPort,
			Adopted:       true,
			AdoptedPID:    scan.pid,
		}
		h.RecordAdoptedServe(scan.pid)
		return h
	}
	logLine(fmt.Sprintf("adopted existing ssg serve (v%s) on :%d", bundledVersion, scan.adoptPort))
	h := &Handles{
		DashboardPort: scan.adoptPort,
		Adopted:       true,
	}
	h.RecordAdoptedServe(scan.pid)
	return h
}

func preSpawnReap() (daemonStatus string, err error) {
	daemonStatus, daemonDetail := reapStaleDaemonSeam()
	logLine(fmt.Sprintf("reap daemon: %s — %s", daemonStatus, daemonDetail))
	if daemonStatus == "blocked" {
		return "", fmt.Errorf("a previous SigmaShake install left an ssg daemon running that this process cannot terminate.\n%s\nThen relaunch SigmaShake Desktop.", daemonDetail)
	}

	serveStatus, serveDetail := reapStaleServeSeam()
	logLine(fmt.Sprintf("reap serve: %s — %s", serveStatus, serveDetail))
	if serveStatus == "blocked" {
		return "", fmt.Errorf("a previous SigmaShake install left an ssg serve process running that this process cannot terminate.\n%s\nThen relaunch SigmaShake Desktop.", serveDetail)
	}
	return daemonStatus, nil
}

func spawnDaemon(ssgPath string, env []string, daemonStatus string) (*exec.Cmd, error) {
	if daemonStatus == "live" {
		logLine("daemon already live — skipping daemon spawn")
		return nil, nil
	}
	daemonCmd := spawnCommandSeam(ssgPath, "daemon")
	kept, release := prepareSpawn(daemonCmd, "daemon")
	defer release()
	if kept {
		env = scrubKeptEnv(env)
	}
	applySpawnEnv(daemonCmd, env)
	applySpawnDir(daemonCmd)
	daemonCmd.Stdin = nil
	if err := startOnOwnerThread(func() error { return daemonCmd.Start() }); err != nil {
		return nil, spawnFailure("ssg daemon", daemonCmd, err)
	}
	afterSpawn(daemonCmd, "daemon", kept)
	superviseChild(daemonCmd.Process.Pid)
	go func() {
		_ = daemonCmd.Wait()
		flushChildLogs(daemonCmd)
		forgetKept(daemonCmd)
		logLine("daemon exited")
	}()
	logLine(fmt.Sprintf("spawned ssg daemon PID=%d", daemonCmd.Process.Pid))
	return daemonCmd, nil
}

func killIfSet(cmd *exec.Cmd) {
	if cmd != nil {
		_ = cmd.Process.Kill()
	}
}

func servNotReadyError(port int) error {
	budget := time.Duration(waitForPortBudget) * waitForPortInterval
	logPath := LogPathForToday()
	return fmt.Errorf(
		"ssg serve did not become ready on 127.0.0.1:%d within %s.\n"+
			"Next steps:\n"+
			"  1. Inspect what's bound to the port:  ss -ltnp | grep ':%d '\n"+
			"  2. Check today's log:                 %s\n"+
			"  3. If step 1 shows a process, verify it's actually stuck/unrelated before "+
			"touching it — then stop THAT specific PID (never a blind port-based kill).\n"+
			"Then relaunch SigmaShake Desktop.",
		port, budget, port, logPath)
}

func EnsureStopped(h *Handles) {
	StopPluginChildren()
	stopHandles(h, false)
}

func LoadWizardState() (WizardState, error) {
	p := filepath.Join(SigmashakeHome(), "wizard.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return WizardState{}, nil
	}
	var ws WizardState
	if err := json.Unmarshal(raw, &ws); err != nil {
		return WizardState{}, err
	}
	return ws, nil
}

func SaveWizardState(ws WizardState) error {
	dir := SigmashakeHome()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ws, "", "  ")
	if err != nil {
		return err
	}
	dst := filepath.Join(dir, "wizard.json")
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return os.WriteFile(dst, data, 0o600)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return os.WriteFile(dst, data, 0o600)
	}
	return nil
}

func MarkWizardComplete() error {
	ws, _ := LoadWizardState()
	ws.SetupCompleted = true
	return SaveWizardState(ws)
}

func ReadDashboardToken() string {
	p := filepath.Join(SigmashakeHome(), "dashboard.token")
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(raw))
	var obj struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(s), &obj); err == nil && obj.Token != "" {
		return obj.Token
	}
	return s
}

func PostDaemon(port int, token, path string, body io.Reader) error {
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", port, path), body)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("X-SigmaShake-Token", token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func DefaultProjectDir() string {
	home, _ := os.UserHomeDir()
	cwd, err := os.Getwd()
	if err != nil {
		return home
	}
	systemFragments := []string{"/appdata/", "/library/", "/.cache/", "/.local/", "/onedrive/"}
	cwdLower := strings.ToLower(filepath.ToSlash(cwd))
	for _, f := range systemFragments {
		if strings.Contains(cwdLower, f) {
			return home
		}
	}
	if !strings.HasPrefix(cwd, home) {
		return home
	}
	return cwd
}

func OpenExternal(target string) error {
	var cmd *exec.Cmd
	switch goos {
	case "darwin":
		cmd = execCommandSeam("open", target)
	case "windows":
		cmd = execCommandSeam("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = execCommandSeam("xdg-open", target)
	}
	return cmd.Start()
}

func (h *Handles) GetDashboardPort() int { return h.Port() }

func (h *Handles) Port() int {
	if h == nil || h.portVoid.Load() {
		return 0
	}
	return h.DashboardPort
}

func (h *Handles) InvalidatePort() {
	if h != nil {
		h.portVoid.Store(true)
	}
}

func LogLinePublic(text string) { logLine(text) }

func newLineLogger(label string) io.Writer {
	return &lineLogger{label: label}
}

const lineKeepMax = logLineMax + 1

type lineLogger struct {
	label string
	emit  func(string)
	mu    sync.Mutex
	buf   []byte
	over  bool
}

func (l *lineLogger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rest := p
	for len(rest) > 0 {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			l.add(rest)
			break
		}
		l.add(rest[:i])
		l.emitLocked()
		rest = rest[i+1:]
	}
	return len(p), nil
}

func (l *lineLogger) add(seg []byte) {
	if room := lineKeepMax - len(l.buf); len(seg) > room {
		seg = seg[:room]
		l.over = true
	}
	l.buf = append(l.buf, seg...)
}

func (l *lineLogger) emitLocked() {
	b := l.buf
	if !l.over && len(b) > 0 && b[len(b)-1] == '\r' {
		b = b[:len(b)-1]
	}
	if len(b) > 0 {
		line := l.label + " " + string(b)
		if l.emit != nil {
			l.emit(line)
		} else {
			logLine(line)
		}
	}
	l.buf = l.buf[:0]
	l.over = false
}

func (l *lineLogger) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buf) > 0 {
		l.emitLocked()
	}
}

func flushChildLogs(cmd *exec.Cmd) {
	for _, w := range []io.Writer{cmd.Stdout, cmd.Stderr} {
		if l, ok := w.(*lineLogger); ok {
			l.Flush()
		}
	}
}

func isMASBuild() bool { return false }

const tcpListenState = "0A"

func hexWords(b []byte) string {
	var sb strings.Builder
	for i := 0; i+4 <= len(b); i += 4 {
		fmt.Fprintf(&sb, "%08X", binary.NativeEndian.Uint32(b[i:i+4]))
	}
	return sb.String()
}

var loopbackListenAddrs = func() map[string]bool {
	v6 := func(tail ...byte) string {
		b := make([]byte, 16)
		copy(b[16-len(tail):], tail)
		return hexWords(b)
	}
	m := map[string]bool{}
	m[hexWords([]byte{127, 0, 0, 1})] = true
	m[hexWords([]byte{0, 0, 0, 0})] = true
	m[v6()] = true
	m[v6(0xff, 0xff, 127, 0, 0, 1)] = true
	return m
}()

var serveReapRefusalSeam = serveReapRefusal

func refuseServe(action string, pid, port int) bool {
	why := serveReapRefusalSeam(pid, port)
	if why == "" {
		return false
	}
	logLine(fmt.Sprintf("serve on :%d names PID=%d, but %s — %s", port, pid, why, action))
	auditServeRefusal(pid, port, why)
	return true
}

func auditServeRefusal(pid, port int, why string) {
	LogSecurityEvent("serve_ownership_refused", "high", map[string]string{
		"port": strconv.Itoa(port), "pid": strconv.Itoa(pid), "reason": why,
	})
}

var serveOwnsPortSeam = serveOwnsPort

var exeRefusalSeam = exeRefusal

func refuseAdopt(action string, pid, port int, ssgPath string) bool {
	if refuseServe(action, pid, port) {
		return true
	}
	if ssgPath == "" {
		return false
	}
	if protected, _ := serveUnitProtected(pid); protected {
		return false
	}
	if why := exeRefusalSeam(pid, ssgPath); why != "" {
		logLine(fmt.Sprintf("serve on :%d names PID=%d, but %s — %s", port, pid, why, action))
		auditServeRefusal(pid, port, why)
		return true
	}
	return false
}

func exeRefusal(pid int, ssgPath string) string {
	want, err := os.Stat(ssgPath)
	if err != nil {
		return "the ssg file of this app is not readable"
	}
	got, err := os.Stat(filepath.Join(procRoot, strconv.Itoa(pid), "exe"))
	if err != nil {
		return "the executable of this pid is not readable"
	}
	if !os.SameFile(want, got) {
		return "the executable of this pid is not the ssg file that this app runs"
	}
	return ""
}

func serveOwnsPort(pid, port int) string {
	if pid <= 1 {
		return "this pid is not a serve process"
	}
	inodes, err := listeningInodes(port)
	if err != nil {
		return fmt.Sprintf("the listening sockets of :%d are not readable (%v)", port, err)
	}
	holds, err := holdsListenSocket(pid, inodes)
	if err != nil {
		return fmt.Sprintf("the file descriptors of this pid are not readable (%v)", err)
	}
	if !holds {
		return "this pid does not hold the listening socket on the port"
	}
	return ""
}

func listeningInodes(port int) (map[string]struct{}, error) {
	inodes := map[string]struct{}{}
	for _, name := range []string{"tcp", "tcp6"} {
		raw, err := os.ReadFile(filepath.Join(procRoot, "net", name))
		if err != nil {
			if name == "tcp6" && os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, inode := range parseListenInodes(string(raw), port) {
			inodes[inode] = struct{}{}
		}
	}
	return inodes, nil
}

func parseListenInodes(text string, port int) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[3] != tcpListenState {
			continue
		}
		i := strings.LastIndex(f[1], ":")
		if i < 0 {
			continue
		}
		p, err := strconv.ParseUint(f[1][i+1:], 16, 16)
		if err != nil || int(p) != port {
			continue
		}
		if !loopbackListenAddrs[strings.ToUpper(f[1][:i])] {
			continue
		}
		if f[9] == "0" {
			continue
		}
		out = append(out, f[9])
	}
	return out
}

func holdsListenSocket(pid int, inodes map[string]struct{}) (bool, error) {
	fdDir := filepath.Join(procRoot, strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(fdDir, e.Name()))
		if err != nil {
			continue
		}
		if !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
			continue
		}
		if _, ok := inodes[target[len("socket:["):len(target)-1]]; ok {
			return true, nil
		}
	}
	return false, nil
}

func isSsgServeArgv(raw []byte) bool {
	args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	if len(args) < 2 {
		return false
	}
	base := filepath.Base(args[0])
	if base != "ssg" && !strings.HasPrefix(base, "ssg-") {
		return false
	}
	for _, a := range args[1:] {
		if a == "serve" {
			return true
		}
	}
	return false
}

func recordedServeStart(pid int) (uint64, bool) {
	r := loadOwned().Serve
	if r == nil || r.Pid != pid || r.Start == 0 || r.Boot == "" || r.Boot != bootID() {
		return 0, false
	}
	return r.Start, true
}

func serveReapRefusal(pid, port int) string {
	return serveReapRefusalMid(pid, port, nil)
}

func serveReapRefusalMid(pid, port int, mid func()) string {
	if pid <= 1 || pid == os.Getpid() {
		return "this pid is not a serve of another process"
	}
	before, ok := startTicks(pid)
	if !ok {
		return "the start time of this pid is not readable"
	}
	if rec, has := recordedServeStart(pid); has && rec != before {
		return "the start time of this pid differs from the recorded start time"
	}
	if why := serveListenerRefusal(pid, port); why != "" {
		return why
	}
	if mid != nil {
		mid()
	}
	if after, ok := startTicks(pid); !ok || after != before {
		return "this pid changed during the proof (pid reuse)"
	}
	return ""
}

func serveListenerRefusal(pid, port int) string {
	inodes, err := listeningInodes(port)
	if err != nil {
		return fmt.Sprintf("the listening sockets of :%d are not readable (%v)", port, err)
	}
	if len(inodes) == 0 {
		return fmt.Sprintf("no process listens on :%d", port)
	}
	holds, err := holdsListenSocket(pid, inodes)
	if err != nil {
		return fmt.Sprintf("the file descriptors of this pid are not readable (%v)", err)
	}
	if !holds {
		return "this pid does not hold the listening socket on the port"
	}
	raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cmdline"))
	if err != nil || !isSsgServeArgv(raw) {
		return "the command line of this pid is not readable or is not an ssg serve"
	}
	return ""
}
