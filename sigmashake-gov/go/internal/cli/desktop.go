package cli

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

const (
	desktopLinuxTarballURL = "https://github.com/sigmashakeinc/sigmashake/releases"
	desktopGenericURL      = "https://sigmashake.com"
	desktopDashWait        = 2500 * time.Millisecond
)

type desktopInstall struct {
	Kind     string
	Path     string
	ExecPath string
}

type desktopSsgBin struct {
	Path    string
	Version string
}

type desktopDaemonInfo struct {
	Alive   bool
	Version string
	ExePath string
	PID     int
	NotOurs string
}

var (
	desktopGOOS = func() string { return runtime.GOOS }

	desktopHome = func() string { return config.Home() }

	desktopVersionOf = func(bin string) string {
		return probeSsgVersion(bin)
	}

	desktopStopDaemonFn = func() error { return daemonStop() }

	desktopStartDaemonFn = desktopStartDaemonReal

	desktopOpenBrowserFn = serveOpenBrowser

	desktopProbeDashPortFn = desktopProbeDashboardPort

	desktopLaunchFn = desktopLaunchReal

	desktopReadDaemonFn = desktopReadDaemonReal

	desktopLookFlatpak = func() bool {
		_, err := lookPath("flatpak")
		return err == nil
	}

	desktopStat = func(path string) (os.FileInfo, error) { return os.Stat(path) }

	desktopReadFile = os.ReadFile

	desktopCommandOutput = func(name string, args ...string) (string, int) {
		return probeCmdOutput(name, args...)
	}
)

func newDesktopCmd() *cobra.Command {
	var noTerminal bool
	cmd := &cobra.Command{
		Use:   "desktop",
		Short: "Launch the native SigmaShake Desktop app",
		Long: `Launch the installed native Desktop application.

Prefers a shipped stamped ssg binary over monorepo / 0.0.0-dev builds. If a
shipped binary exists and the live daemon is unstamped (or was started from a
monorepo path), stops that daemon and starts it with the shipped binary.

By default opens the governed terminal at /terminal once the dashboard is
reachable. Pass --no-terminal to skip.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runDesktop(noTerminal)
		},
	}
	cmd.Flags().BoolVar(&noTerminal, "no-terminal", false, "skip opening /terminal after launch")
	return cmd
}

func runDesktop(noTerminal bool) error {
	inst, err := desktopDiscoverInstall()
	if err != nil || inst == nil {
		url := desktopInstallHint()
		fmt.Fprintf(os.Stderr, "Desktop is not installed.\nInstall: %s\n", url)
		return fmt.Errorf("desktop not installed — %s", url)
	}

	shipped := desktopFindShippedSsg()
	var ssgPath, ssgVer string
	if shipped != nil {
		ssgPath, ssgVer = shipped.Path, shipped.Version
	}

	if err := desktopSyncDaemon(shipped); err != nil {
		return err
	}

	if err := desktopLaunchFn(inst, ssgPath); err != nil {
		return err
	}
	desktopPrintLaunched(inst, ssgPath, ssgVer)

	if noTerminal {
		return nil
	}
	desktopOpenTerminal()
	return nil
}

func desktopSyncDaemon(shipped *desktopSsgBin) error {
	info := desktopReadDaemonFn()
	if info.NotOurs != "" {
		fmt.Fprintf(os.Stderr, "daemon: not shown to be the daemon of this user, so it is left as it is (%s)\n", info.NotOurs)
		return nil
	}
	if !info.Alive {
		fmt.Println("daemon: not running")
		return nil
	}
	if !desktopNeedsDaemonRestart(info) {
		fmt.Printf("daemon: already stamped (%s)\n", nonempty(info.Version, "unknown"))
		return nil
	}
	if shipped == nil {
		fmt.Fprintln(os.Stderr, "warning: live daemon is unstamped/monorepo but no shipped ssg binary was found; not restarting")
		return nil
	}
	old := fmt.Sprintf("%s (%s)", nonempty(info.Version, "unknown"), nonempty(info.ExePath, "unknown-path"))
	if err := desktopRestartDaemon(shipped); err != nil {
		return err
	}
	daemonAction := fmt.Sprintf("restarted %s → %s (%s)", old, shipped.Version, shipped.Path)
	fmt.Printf("daemon: %s\n", daemonAction)
	return nil
}

func desktopPrintLaunched(inst *desktopInstall, ssgPath, ssgVer string) {
	launchShown := inst.Path
	if inst.ExecPath != "" {
		launchShown = inst.ExecPath
	}
	fmt.Printf("launched: %s\n", launchShown)
	if ssgPath != "" {
		fmt.Printf("ssg: %s (%s)\n", ssgPath, nonempty(ssgVer, "unknown"))
	} else {
		fmt.Println("ssg: no shipped binary found")
	}
}

func desktopOpenTerminal() {
	port, ok := desktopWaitDashboard(desktopDashWait)
	if !ok {
		fmt.Println("Desktop launched; open /terminal when the dashboard is up")
		return
	}
	logURL := fmt.Sprintf("http://127.0.0.1:%d/terminal", port)
	openURL := desktopTerminalOpenURL(port)
	res := desktopOpenBrowserFn(openURL)
	if res.opened {
		fmt.Printf("terminal: %s\n", logURL)
	} else {
		fmt.Printf("terminal: %s (browser not opened: %s)\n", logURL, res.reason)
	}
}

func desktopTerminalOpenURL(port int) string {
	return dashSignInFor(port, "/terminal").URL
}

func desktopInstallHint() string {
	if desktopGOOS() == "linux" {
		return desktopLinuxTarballURL
	}
	return desktopGenericURL
}

func desktopDiscoverInstall() (*desktopInstall, error) {
	switch desktopGOOS() {
	case "darwin":
		return desktopDiscoverDarwin()
	case "windows":
		return desktopDiscoverWindows()
	default:
		return desktopDiscoverLinux()
	}
}

func desktopDiscoverLinux() (*desktopInstall, error) {
	home := desktopHome()
	if inst := desktopLinuxFromDesktopFiles(desktopLinuxDesktopFilePaths(home)); inst != nil {
		return inst, nil
	}
	if inst := desktopLinuxFromBinaries(desktopLinuxBinaryPaths(home)); inst != nil {
		return inst, nil
	}
	if inst := desktopLinuxFromFlatpak(); inst != nil {
		return inst, nil
	}
	return nil, fmt.Errorf("not installed")
}

func desktopLinuxDesktopFilePaths(home string) []string {
	desktopFiles := []string{}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		desktopFiles = append(desktopFiles, filepath.Join(xdg, "applications", "sigmashake-desktop.desktop"))
	}
	if home != "" {
		desktopFiles = append(desktopFiles, filepath.Join(home, ".local", "share", "applications", "sigmashake-desktop.desktop"))
	}
	desktopFiles = append(desktopFiles, "/usr/share/applications/sigmashake-desktop.desktop")
	if xdgDirs := os.Getenv("XDG_DATA_DIRS"); xdgDirs != "" {
		for _, d := range filepath.SplitList(xdgDirs) {
			if d == "" {
				continue
			}
			desktopFiles = append(desktopFiles, filepath.Join(d, "applications", "sigmashake-desktop.desktop"))
		}
	}
	return desktopFiles
}

func desktopLinuxFromDesktopFiles(desktopFiles []string) *desktopInstall {
	for _, df := range desktopFiles {
		data, err := desktopReadFile(df)
		if err != nil {
			continue
		}
		execPath := desktopParseDesktopExec(string(data))
		if execPath == "" || desktopIsWorkspaceBuild(execPath) {
			continue
		}
		if _, err := desktopStat(execPath); err != nil {
			continue
		}
		return &desktopInstall{Kind: "desktop-file", Path: df, ExecPath: execPath}
	}
	return nil
}

func desktopLinuxBinaryPaths(home string) []string {
	bins := []string{}
	if home != "" {
		bins = append(bins,
			filepath.Join(home, ".local", "share", "SigmaShakeDesktop", "bin", "launcher"),
			filepath.Join(home, ".local", "share", "sigmashake-desktop", "bin", "launcher"),
		)
	}
	return append(bins,
		"/usr/bin/sigmashake-desktop",
		"/usr/lib/sigmashake-desktop/SigmaShakeDesktop",
	)
}

func desktopLinuxFromBinaries(bins []string) *desktopInstall {
	for _, b := range bins {
		if desktopIsWorkspaceBuild(b) {
			continue
		}
		if fi, err := desktopStat(b); err == nil && !fi.IsDir() {
			return &desktopInstall{Kind: "binary", Path: b, ExecPath: b}
		}
	}
	return nil
}

func desktopLinuxFromFlatpak() *desktopInstall {
	if !desktopLookFlatpak() {
		return nil
	}
	out, code := desktopCommandOutput("flatpak", "info", "com.sigmashake.Desktop")
	if code == 0 && strings.TrimSpace(out) != "" {
		return &desktopInstall{Kind: "flatpak", Path: "com.sigmashake.Desktop", ExecPath: "com.sigmashake.Desktop"}
	}
	return nil
}

func desktopDiscoverDarwin() (*desktopInstall, error) {
	home := desktopHome()
	apps := []string{
		"/Applications/SigmaShake.app",
		"/Applications/SigmaShake Desktop.app",
	}
	if home != "" {
		apps = append(apps,
			filepath.Join(home, "Applications", "SigmaShake.app"),
			filepath.Join(home, "Applications", "SigmaShake Desktop.app"),
		)
	}
	for _, app := range apps {
		if desktopIsWorkspaceBuild(app) {
			continue
		}
		if fi, err := desktopStat(app); err == nil && fi.IsDir() {
			return &desktopInstall{Kind: "app", Path: app, ExecPath: app}, nil
		}
	}
	return nil, fmt.Errorf("not installed")
}

func desktopDiscoverWindows() (*desktopInstall, error) {
	var candidates []string
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates,
			filepath.Join(local, "Programs", "SigmaShake Desktop", "SigmaShake Desktop.exe"),
			filepath.Join(local, "Programs", "SigmaShakeDesktop", "SigmaShake Desktop.exe"),
			filepath.Join(local, "SigmaShake Desktop", "SigmaShake Desktop.exe"),
		)
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		candidates = append(candidates,
			filepath.Join(pf, "SigmaShake Desktop", "SigmaShake Desktop.exe"),
			filepath.Join(pf, "SigmaShake", "SigmaShake Desktop.exe"),
		)
	}
	for _, c := range candidates {
		if desktopIsWorkspaceBuild(c) {
			continue
		}
		if fi, err := desktopStat(c); err == nil && !fi.IsDir() {
			return &desktopInstall{Kind: "binary", Path: c, ExecPath: c}, nil
		}
	}
	return nil, fmt.Errorf("not installed")
}

func desktopParseDesktopExec(content string) string {
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "Exec=") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, "Exec="))
		if rest == "" {
			continue
		}
		if t := desktopFirstExecToken(rest); t != "" {
			return t
		}
	}
	return ""
}

func desktopFirstExecToken(rest string) string {
	for _, t := range desktopSplitExec(rest) {
		if desktopSkipExecToken(t) {
			continue
		}
		return t
	}
	return ""
}

func desktopSkipExecToken(t string) bool {
	if strings.HasPrefix(t, "%") {
		return true
	}
	if strings.Contains(t, "=") && !strings.HasPrefix(t, "/") && !strings.HasPrefix(t, ".") {
		return true
	}
	return t == "env"
}

func desktopSplitExec(s string) []string {
	var out []string
	var b strings.Builder
	inQuote := byte(0)
	flush := func() {
		if b.Len() == 0 {
			return
		}
		out = append(out, b.String())
		b.Reset()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
			} else {
				b.WriteByte(c)
			}
			continue
		}
		switch c {
		case '\'', '"':
			inQuote = c
		case ' ', '\t':
			flush()
		default:
			b.WriteByte(c)
		}
	}
	flush()
	return out
}

func desktopIsWorkspaceBuild(path string) bool {
	n := strings.ToLower(filepath.ToSlash(path))
	if strings.Contains(n, "/sigmashake-desktop-") && strings.Contains(n, "/build/") {
		return true
	}
	if strings.Contains(n, "/sigmashake-desktop-linux/build/") ||
		strings.Contains(n, "/sigmashake-desktop-mac/build/") ||
		strings.Contains(n, "/sigmashake-electrobun/build/") {
		return true
	}
	return false
}

func desktopIsMonorepoPath(path string) bool {
	n := filepath.ToSlash(path)
	if strings.Contains(n, "/sigmashake-mono/") {
		return true
	}
	if strings.Contains(n, "/sigmashake-gov/") || strings.HasSuffix(n, "/sigmashake-gov/ssg") || strings.HasSuffix(n, "/sigmashake-gov/ssg.exe") {
		return true
	}
	return desktopIsWorkspaceBuild(path)
}

func desktopIsDevVersion(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return true
	}
	if v == "0.0.0-dev" {
		return true
	}
	return strings.Contains(v, "-dev")
}

func desktopIsStamped(v string) bool {
	return !desktopIsDevVersion(v)
}

func desktopFindShippedSsg() *desktopSsgBin {
	cands := desktopCollectSsgCandidates()
	for i := range cands {
		c := &cands[i]
		if desktopIsStamped(c.Version) && !desktopIsMonorepoPath(c.Path) {
			return c
		}
	}
	return nil
}

func desktopCollectSsgCandidates() []desktopSsgBin {
	home := desktopHome()
	exeName := "ssg"
	if desktopGOOS() == "windows" {
		exeName = "ssg.exe"
	}
	list := &desktopPathList{seen: map[string]bool{}}

	if marker, err := desktopReadFile(config.Path("ssg-bin-path")); err == nil {
		list.add(strings.TrimSpace(string(marker)))
	}

	desktopAddHomeSsgPaths(list, home, exeName)
	list.add("/usr/bin/" + exeName)
	list.add("/usr/local/bin/" + exeName)
	list.add("/home/linuxbrew/.linuxbrew/bin/" + exeName)
	desktopAddPlatformSsgPaths(list, home, exeName)

	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		list.add(filepath.Join(dir, exeName))
	}
	return desktopProbeSsgPaths(list.paths)
}

type desktopPathList struct {
	seen  map[string]bool
	paths []string
}

func (l *desktopPathList) add(p string) {
	if p == "" {
		return
	}
	p = filepath.Clean(p)
	if l.seen[p] {
		return
	}
	l.seen[p] = true
	l.paths = append(l.paths, p)
}

func desktopAddHomeSsgPaths(list *desktopPathList, home, exeName string) {
	if home == "" {
		return
	}
	list.add(filepath.Join(home, ".local", "bin", exeName))
	list.add(filepath.Join(home, ".sigmashake", "bin", exeName))
	list.add(filepath.Join(home, ".bun", "bin", exeName))
	list.add(filepath.Join(home, ".cargo", "bin", exeName))
	list.add(filepath.Join(home, ".local", "share", "pnpm", "bin", exeName))
	list.add(filepath.Join(home, ".npm-global", "bin", exeName))
	list.add(filepath.Join(home, ".volta", "bin", exeName))
}

func desktopAddPlatformSsgPaths(list *desktopPathList, home, exeName string) {
	switch desktopGOOS() {
	case "darwin":
		list.add("/opt/homebrew/bin/" + exeName)
		list.add("/usr/local/bin/" + exeName)
		if home != "" {
			list.add(filepath.Join(home, "Applications", "SigmaShake Desktop.app", "Contents", "Resources", "binaries", exeName))
		}
		list.add("/Applications/SigmaShake Desktop.app/Contents/Resources/binaries/" + exeName)
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			list.add(filepath.Join(local, "SigmaShake Desktop", exeName))
			list.add(filepath.Join(local, "sigmashake-desktop", exeName))
		}
	}
}

func desktopProbeSsgPaths(paths []string) []desktopSsgBin {
	var out []desktopSsgBin
	for _, p := range paths {
		fi, err := desktopStat(p)
		if err != nil || fi.IsDir() {
			continue
		}
		ver := desktopVersionOf(p)
		out = append(out, desktopSsgBin{Path: p, Version: ver})
	}
	return out
}

func desktopNeedsDaemonRestart(info desktopDaemonInfo) bool {
	if !info.Alive {
		return false
	}
	if desktopIsDevVersion(info.Version) {
		return true
	}
	if info.ExePath != "" && desktopIsMonorepoPath(info.ExePath) {
		return true
	}
	return false
}

func desktopRestartDaemon(shipped *desktopSsgBin) error {
	if err := desktopStopDaemonFn(); err != nil {
		return fmt.Errorf("failed to stop unstamped/monorepo daemon: %w\nnext: %s daemon --stop && %s daemon", err, shipped.Path, shipped.Path)
	}
	if err := desktopStartDaemonFn(shipped.Path); err != nil {
		return fmt.Errorf("stopped old daemon but failed to start shipped daemon: %w\nnext: %s daemon", err, shipped.Path)
	}
	return nil
}

func desktopStartDaemonReal(bin string) error {
	cmd := exec.Command(bin, "daemon", "--ns="+config.WorkspaceHash())
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "SSG_BIN="+bin)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	serveDetach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("spawn %s daemon: %w", bin, err)
	}
	_ = cmd.Process.Release()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if ver := serveProbeDaemonSocket(200 * time.Millisecond); ver != "" {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("shipped daemon did not become ready within 8s (bin=%s); check %s", bin, config.DaemonLogPath())
}

func desktopReadDaemonReal() desktopDaemonInfo {
	info := desktopDaemonInfo{}
	ver, _, notOurs := serveProbeDaemonMetricsDial(serveResolveDaemonSocket(), 800*time.Millisecond)
	if ver != "" {
		info.Alive = true
		info.Version = ver
	}
	info.NotOurs = notOurs
	data, ok := desktopReadDaemonPidData()
	if !ok {
		return info
	}
	desktopApplyPidLines(&info, strings.Split(strings.TrimSpace(string(data)), "\n"))
	return info
}

func desktopReadDaemonPidData() ([]byte, bool) {
	pidPath := config.DaemonPIDPath()
	data, err := desktopReadFile(pidPath)
	if err != nil {
		ns := probeDesktopHomeNamespace()
		data, err = desktopReadFile(probeDesktopNamespacedPIDPath(ns))
		if err != nil {
			return nil, false
		}
	}
	return data, true
}

func desktopApplyPidLines(info *desktopDaemonInfo, lines []string) {
	if len(lines) == 0 {
		return
	}
	if pid, err := strconv.Atoi(strings.TrimSpace(lines[0])); err == nil && pid > 0 {
		info.PID = pid
		if procAlive(pid) {
			info.Alive = true
		}
	}
	if len(lines) > 1 && info.Version == "" {
		info.Version = strings.TrimSpace(lines[1])
	}
	if len(lines) > 2 {
		info.ExePath = strings.TrimSpace(lines[2])
	}
}

func desktopLaunchReal(inst *desktopInstall, shippedSsg string) error {
	env := os.Environ()
	if shippedSsg != "" {
		env = append(env, "SSG_BIN="+shippedSsg)
	}
	name, args, err := desktopLaunchNameArgs(inst)
	if err != nil {
		return err
	}
	return desktopStartDetached(name, args, env)
}

func desktopLaunchNameArgs(inst *desktopInstall) (string, []string, error) {
	if inst == nil {
		return "", nil, fmt.Errorf("no desktop install")
	}
	switch inst.Kind {
	case "desktop-file", "binary":
		if inst.ExecPath == "" {
			return "", nil, fmt.Errorf("desktop file has no executable")
		}
		return inst.ExecPath, nil, nil
	case "flatpak":
		name, err := lookPath("flatpak")
		if err != nil {
			return "", nil, fmt.Errorf("flatpak not found")
		}
		return name, []string{"run", inst.Path}, nil
	case "app":
		name, err := lookPath("open")
		if err != nil {
			return "", nil, fmt.Errorf("open not found: %w", err)
		}
		return name, []string{inst.Path}, nil
	default:
		if inst.ExecPath == "" {
			return "", nil, fmt.Errorf("no executable for kind %s", inst.Kind)
		}
		return inst.ExecPath, nil, nil
	}
}

func desktopStartDetached(name string, args []string, env []string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = env
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	winhide.Hide(cmd)
	serveDetach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", name, err)
	}
	_ = cmd.Process.Release()
	return nil
}

func desktopProbeDashboardPort() (int, bool) {
	d := &net.Dialer{Timeout: 200 * time.Millisecond}
	conn, err := d.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", desktopDashboardProbePort))
	if err != nil {
		return 0, false
	}
	_ = conn.Close()
	return desktopDashboardProbePort, true
}

var desktopDashboardProbePort = serveDefaultPort

func desktopWaitDashboard(budget time.Duration) (int, bool) {
	deadline := time.Now().Add(budget)
	for {
		if port, ok := desktopProbeDashPortFn(); ok {
			return port, true
		}
		if time.Now().After(deadline) {
			return 0, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func nonempty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
