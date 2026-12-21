package cli

import (
	"bufio"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/daemon"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/errlog"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-go/internal/procreap"
	"github.com/sigmashakeinc/ssg-go/internal/procsweep"
	"github.com/sigmashakeinc/ssg-go/internal/resourcelimit"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/sigmashakeinc/ssg-go/internal/voicesettings"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

type serveLog struct{}

func (serveLog) Info(msg string) { fmt.Println(msg) }
func (serveLog) Warn(msg string) { fmt.Fprintln(os.Stderr, msg) }

func startErrlog(name string) {
	if err := errlog.Init(config.Path("logs", name), 0); err != nil {
		fmt.Fprintf(os.Stderr, "errlog: disabled: %v\n", err)
	}
}

func hardenDBFiles(d *db.DB) {
	for _, err := range d.HardenFiles() {
		errlog.Warn("db", "db_harden_skipped", "err", err.Error())
	}
}

func newServeCmd() *cobra.Command {
	var (
		port      int
		noAuth    bool
		open      bool
		noBrowser bool
		stop      bool
		host      string
		tlsCert   string
		tlsKey    string
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the local approval dashboard HTTP server (auto-starts the daemon)",
		Long: "Start the local approval dashboard HTTP server on the configured port (default 5599),\n" +
			"bound to 127.0.0.1. Also auto-starts the eval daemon. Token auth is on by default\n" +
			"(token saved to ~/.sigmashake/dashboard.token). Watches .rules files for hot-reload.\n\n" +
			"  ssg serve --stop   request a running serve to shut down via its authenticated\n" +
			"                     HTTP endpoint (no PID signal; --port selects a non-default port)",
		Args: serveNoPositionalArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := serveCheckHost(host); err != nil {
				return err
			}
			if stop {
				return serveRunStop(port)
			}
			bindNow, err := serveResolveBind()
			if err != nil {
				return err
			}
			if err := serveCheckTLSFlags(tlsCert, tlsKey, bindNow); err != nil {
				return err
			}
			return serveRun(serveFlags{
				port:      port,
				noAuth:    noAuth,
				open:      open,
				noBrowser: noBrowser,
				tlsCert:   tlsCert,
				tlsKey:    tlsKey,
			})
		},
	}
	f := cmd.Flags()
	f.IntVar(&port, "port", 0, "HTTP port (default 5599)")
	f.BoolVar(&noAuth, "no-auth", false, "disable token auth (requires SSG_DASHBOARD_ALLOW_NO_AUTH=1 env)")
	f.BoolVar(&open, "open", false, "open the dashboard in the default browser on startup")
	f.BoolVar(&noBrowser, "no-browser", false, "do not auto-open the dashboard in a browser")
	f.BoolVar(&stop, "stop", false, "request a running serve to shut down via its authenticated HTTP endpoint")
	f.StringVar(&tlsCert, "tls-cert", "", "PEM certificate file: serve TLS 1.3 on a non-loopback SSG_BIND (needs --tls-key)")
	f.StringVar(&tlsKey, "tls-key", "", "PEM private key file for --tls-cert")
	f.StringVar(&host, "host", "", "accepted for compatibility; serve binds to loopback only")
	_ = f.MarkHidden("host")
	return cmd
}

func serveCheckHost(host string) error {
	if host == "" || serveIsLoopbackBind(host) {
		return nil
	}
	return fmt.Errorf("ssg serve binds to loopback only: --host %q is not accepted (use 127.0.0.1, localhost or ::1)", host)
}

func serveCheckTLSFlags(cert, key, bind string) error {
	if cert == "" && key == "" {
		return nil
	}
	if cert == "" || key == "" {
		return errors.New("ssg serve: --tls-cert and --tls-key must be given together")
	}
	if serveIsLoopbackBind(bind) {
		return fmt.Errorf("ssg serve: --tls-cert/--tls-key need a non-loopback SSG_BIND (got %q); a loopback serve stays plain HTTP", bind)
	}
	if _, err := server.LoadTLSConfig(cert, key); err != nil {
		return fmt.Errorf("ssg serve: %w", err)
	}
	return nil
}

func serveNoPositionalArgs(_ *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	msg := fmt.Sprintf("ssg serve takes no positional argument (got %q)", strings.Join(args, " "))
	if args[0] == "service" {
		msg += `: did you mean "ssg serve-service"?`
	}
	return errors.New(msg)
}

func serveRunStop(port int) error {
	if port == 0 {
		port = serveDefaultPort
	}
	operationID, err := serveRandomUUID()
	if err != nil {
		return fmt.Errorf("serve --stop: generate operation id: %w", err)
	}
	ok, caveat := requestServeShutdown(port, operationID)
	if ok {
		fmt.Printf("ssg serve on port %d acknowledged the shutdown request and stopped.\n", port)
		return nil
	}
	fmt.Fprintf(os.Stderr,
		"[ssg] serve --stop did not confirm shutdown: %s\n"+
			"[ssg] There is no fallback kill for a serve that won't stop over HTTP.\n"+
			"[ssg] If `ssg serve` is running in a foreground terminal, press Ctrl-C there to stop it directly.\n"+
			"[ssg] If it is running detached, use whatever supervisor manages it (systemd/launchd/the desktop app) to stop the service.\n",
		caveat)
	return fmt.Errorf("serve --stop: %s", caveat)
}

type serveFlags struct {
	port      int
	noAuth    bool
	open      bool
	noBrowser bool
	tlsCert   string
	tlsKey    string
}

func serveAuthDisabled(noAuthFlag bool) bool {
	return noAuthFlag && os.Getenv("SSG_DASHBOARD_ALLOW_NO_AUTH") == "1"
}

func serveTakeNoBrowserEnv(fl serveFlags) serveFlags {
	if os.Getenv("SSG_NO_BROWSER") == "1" {
		fl.noBrowser = true
	}
	_ = os.Unsetenv("SSG_NO_BROWSER")
	return fl
}

func serveResolvePort(fl serveFlags) int {
	port := fl.port
	if port == 0 {
		port = serveDefaultPort
	}
	serveRunPort = port
	return port
}

func serveRun(fl serveFlags) error {
	server.BootMark("main+cobra")
	serveReapInheritedChildren()

	fl = serveTakeNoBrowserEnv(fl)

	port := serveResolvePort(fl)

	bind, bindErr := serveResolveBind()
	if bindErr != nil {
		return bindErr
	}

	if code, handled := serveLiveDashboardEarlyExit(port); handled {
		osExit(code)
		return nil
	}

	serveEnsureDataDir()
	startErrlog("serve-errors.jsonl")
	defer errlog.Close()
	server.BootMark("serve-preflight")

	authDisabled := serveAuthDisabled(fl.noAuth)

	serveApplyAuthOff(authDisabled, bind)

	serveApplyResourceLimits()

	serveReadyCh := make(chan struct{})
	serveInitClaudeTerminal(port)
	server.BootMark("authpref+limits+hook-secret")
	_, _ = terminal.InstallClaudeStateMod()
	server.BootMark("claude-mod")
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	runDone := make(chan struct{})
	defer close(runDone)
	defer signal.Stop(sigCh)
	earlySigCh := make(chan os.Signal, 2)
	signal.Notify(earlySigCh, syscall.SIGINT, syscall.SIGTERM)
	earlySigStop := make(chan struct{})
	go serveWatchEarlySignals(earlySigCh, earlySigStop, osExit)
	stopEarly := sync.OnceFunc(func() {
		close(earlySigStop)
		signal.Stop(earlySigCh)
	})
	defer stopEarly()
	server.BootMark("signal-notify")
	bi := CurrentBuildInfo()
	srv := server.New(server.Options{
		Port:        port,
		Bind:        bind,
		Version:     Version,
		Ready:       serveReadyCh,
		Commit:      bi.Commit,
		CommitUnix:  bi.CommitUnix,
		TLSCertFile: fl.tlsCert,
		TLSKeyFile:  fl.tlsKey,
	})
	token := srv.Token()
	hardenDBFiles(srv.DB())
	server.BootMark("new-returned")

	shutdownSrv := sync.OnceFunc(func() { _ = srv.Shutdown() })
	defer shutdownSrv()

	srv.StartIntegrations(fmt.Sprintf("http://127.0.0.1:%d", port))
	devkitRefreshStart(Version, runDone)

	go func() {
		<-serveReadyCh
		srv.StartRemoteWatch(func(addr string) {
			fmt.Printf("serve: remote listener on http://%s (tailnet only; pair with `ssg remote pair`)\n", addr)
		})
	}()

	serveRefuseInsecureBind(token, bind, fl.tlsCert != "", authDisabled)

	displayHost := serveDisplayHost(bind)
	serveTightenLogMode(config.Path(serveSystemdLogName), func(line string) { fmt.Println(line) })
	scheme := "http"
	if fl.tlsCert != "" {
		scheme = "https"
	}
	dashboardURL, bannerLines := serveStartupBannerScheme(scheme, displayHost, port, token, actorStdoutIsTTY())
	for _, line := range bannerLines {
		fmt.Println(line)
	}

	server.BootMark("banner")
	serveScheduleReap(bind, port, serveReadyCh)
	go serveAfterReady(serveReadyCh, serveClaimPIDFiles, serveWarmClaudeProbes)
	healStop := make(chan struct{})
	defer close(healStop)
	go serveRunPIDHeal(serveReadyCh, healStop, servePIDHealInterval)

	pre := &servePreamble{stopDaemonWatchdog: func() {}}
	if serveShouldRunPreamble(bind, port) {
		pre.run(dashboardURL, fl)
	}
	server.BootMark("preamble")
	defer pre.stopDaemonWatchdog()

	stopEarly()
	var sigSeen atomic.Bool
	sigDone := make(chan struct{})
	exit := osExit
	sh := &serveShutdown{
		sigCh:       sigCh,
		runDone:     runDone,
		sigSeen:     &sigSeen,
		sigDone:     sigDone,
		exit:        exit,
		shutdownSrv: shutdownSrv,
		pre:         pre,
	}
	go sh.run()

	server.BootMark("signals")
	if err := serveStartSettled(srv.Start, serveBindSettle, serveBindSettleStep); err != nil {
		return serveHandleStartError(err, port)
	}
	return serveWaitSignalShutdown(&sigSeen, sigDone)
}

func serveResolveBind() (string, error) {
	be := strings.TrimSpace(os.Getenv("SSG_BIND"))
	if be == "" {
		return serveDefaultBind, nil
	}
	if !serveBindLooksValid(be) {
		return "", fmt.Errorf("ssg serve: SSG_BIND=%q is not a valid bind address "+
			"(use an IPv4 or IPv6 address, an IPv6 literal bare or in brackets, or a host name; no port)", be)
	}
	return strings.TrimSuffix(strings.TrimPrefix(be, "["), "]"), nil
}

func serveInitClaudeTerminal(port int) {
	terminal.SetClaudeServePort(port)
	if err := terminal.LoadClaudeHookSecret(); err != nil {
		fmt.Fprintf(os.Stderr, "[terminal/claude-mod] hook key secret not saved: %v\n", err)
	}
}

var (
	serveTailnetV4 = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
	serveTailnetV6 = &net.IPNet{IP: net.IP{0xfd, 0x7a, 0x11, 0x5c, 0xa1, 0xe0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, Mask: net.CIDRMask(48, 128)}
)

func serveIsTailnetBind(bind string) bool {
	ip := net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(bind, "["), "]"))
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		return serveTailnetV4.Contains(v4)
	}
	return serveTailnetV6.Contains(ip)
}

func serveRefuseInsecureBind(token, bind string, tlsOn, noAuth bool) {
	if serveIsLoopbackBind(bind) {
		return
	}
	override := os.Getenv("SSG_ALLOW_INSECURE_BIND") == "1"
	if token == "" && override && noAuth {
		return
	}
	if token != "" && (override || tlsOn || serveIsTailnetBind(bind)) {
		return
	}
	if token != "" {
		fmt.Fprintf(os.Stderr,
			"[serve] refusing to start: SSG_BIND=%s is a non-loopback address and no TLS is configured, "+
				"so the dashboard token would travel in plain HTTP. Pass --tls-cert and --tls-key, "+
				"bind to loopback (the default), bind to a Tailscale address (%s or "+
				"%s, encrypted by WireGuard), use 'ssg remote enable' for phone and "+
				"tablet access, or set SSG_ALLOW_INSECURE_BIND=1 if a TLS proxy or the container "+
				"network protects the traffic (NOT recommended otherwise).\n", bind, serveTailnetV4.String(), serveTailnetV6.String())
		osExit(1)
		return
	}
	fmt.Fprintf(os.Stderr,
		"[serve] refusing to start: SSG_BIND=%s exposes the dashboard on a non-loopback "+
			"interface with authentication disabled. Re-enable auth ('ssg dashboard auth on', "+
			"or unset SSG_DASHBOARD_TOKEN=disable), bind to loopback, or pass --no-auth together "+
			"with SSG_ALLOW_INSECURE_BIND=1 to publish it with no token on purpose (NOT "+
			"recommended). SSG_ALLOW_INSECURE_BIND=1 alone lifts only the TLS requirement, and "+
			"--tls-cert and --tls-key encrypt the transport but do not replace the token.\n", bind)
	osExit(1)
}

func serveDisplayHost(bind string) string {
	if bind == "0.0.0.0" || bind == "::" {
		return "127.0.0.1"
	}
	return bind
}

func serveHandleStartError(err error, port int) error {
	msg := err.Error()
	if strings.Contains(msg, "address already in use") || strings.Contains(msg, "in use") {
		if serveReportPortOccupied(port) {
			osExit(0)
		}
		osExit(1)
	}
	return fmt.Errorf("serve: %w", err)
}

func serveWaitSignalShutdown(sigSeen *atomic.Bool, sigDone <-chan struct{}) error {
	if sigSeen.Load() {
		select {
		case <-sigDone:
		case <-time.After(serveSignalShutdownDeadline):
			fmt.Fprintf(os.Stderr, "[serve] FATAL: shutdown did not finish within %s (daemon stop or PID release hung); exiting non-zero, the daemon may be orphaned\n", serveSignalShutdownDeadline)
			osExit(1)
			return fmt.Errorf("serve: shutdown did not finish within %s", serveSignalShutdownDeadline)
		}
	}
	return nil
}

type servePreamble struct {
	stopDaemonWatchdog func()
	voiceLockMu        sync.Mutex
	voiceLockRelease   func()
}

func (pre *servePreamble) releaseVoiceLock() {
	pre.voiceLockMu.Lock()
	if pre.voiceLockRelease != nil {
		pre.voiceLockRelease()
	}
	pre.voiceLockMu.Unlock()
}

func (pre *servePreamble) run(dashboardURL string, fl serveFlags) {
	fmt.Println("Starting eval daemon…")
	go func() {
		if err := serveEnsureDaemonSerialized(); err != nil {
			fmt.Fprintf(os.Stderr, "[serve] daemon auto-start: %v\n", err)
		}
	}()

	pre.stopDaemonWatchdog = serveStartDaemonWatchdog()

	go func() {
		release, err := voicesettings.New().HoldDaemonLock()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[serve] voice-settings daemon lock: %v (voice-s2s single-writer protection degraded; dashboard unaffected)\n", err)
			return
		}
		pre.voiceLockMu.Lock()
		pre.voiceLockRelease = release
		pre.voiceLockMu.Unlock()
	}()

	serveMaybeOpenBrowser(dashboardURL, fl)

	fmt.Println("Dashboard ready. The daemon watches .sigmashake/rules/ for live reload.")
}

type serveShutdown struct {
	sigCh       <-chan os.Signal
	runDone     <-chan struct{}
	sigSeen     *atomic.Bool
	sigDone     chan struct{}
	exit        func(int)
	shutdownSrv func()
	pre         *servePreamble
}

func (h *serveShutdown) run() {
	var sig os.Signal
	select {
	case sig = <-h.sigCh:
	case <-h.runDone:
		return
	}
	h.sigSeen.Store(true)
	serveBeginPIDShutdown()
	serveLogSignal(sig)
	fmt.Println(serveShutdownReasonLine(sig, serveSignalExitCode))
	h.pre.stopDaemonWatchdog()
	h.shutdownSrv()
	h.pre.releaseVoiceLock()
	serveStopDaemonFn()
	serveReleasePIDFile()
	fmt.Println("ssg dashboard stopped.")
	h.exit(serveSignalExitCode)
	close(h.sigDone)
}

func serveWatchEarlySignals(sigs <-chan os.Signal, stop <-chan struct{}, exit func(int)) {
	seen := 0
	for {
		select {
		case <-stop:
			return
		case <-sigs:
			seen++
			if seen >= 2 {
				fmt.Fprintln(os.Stderr, "serve: second signal during start: exiting now")
				exit(serveSignalExitCode)
				return
			}
		}
	}
}

func serveApplyResourceLimits() {
	resourcelimit.EnableGCPacing()
	rlCfg, rlErr := resourcelimit.Load()
	if rlErr != nil {
		return
	}
	rlApplied := resourcelimit.Apply(rlCfg)
	if rlCfg.MemoryLimitMB > 0 || rlCfg.CPUPercent > 0 {
		fmt.Printf("serve: resource limits applied — memoryLimitMB=%d (soft GC target) cpuPercent=%d effectiveGOMAXPROCS=%d/%d\n",
			rlApplied.MemoryLimitMB, rlApplied.CPUPercent,
			rlApplied.EffectiveGOMAXPROCS, rlApplied.NumCPU)
	}
}

const (
	serveDefaultPort = 5599
	serveDefaultBind = "127.0.0.1"
)

const serveSystemdLogName = "systemd-ssg-serve.log"

const serveSignalExitCode = 0

var serveChmod = os.Chmod

func serveStartupBanner(displayHost string, port int, token string, showToken bool) (openURL string, lines []string) {
	return serveStartupBannerScheme("http", displayHost, port, token, showToken)
}

func serveStartupBannerScheme(scheme, displayHost string, port int, token string, showToken bool) (openURL string, lines []string) {
	bareURL := scheme + "://" + net.JoinHostPort(displayHost, strconv.Itoa(port))
	if token == "" {
		return bareURL, []string{
			fmt.Sprintf("ssg dashboard running on %s", bareURL),
			"Auth disabled. Re-enable with: `ssg dashboard auth on`",
		}
	}
	openURL = bareURL + "?token=" + token
	printed := bareURL
	if showToken {
		printed = openURL
	}
	lines = []string{fmt.Sprintf("ssg dashboard running on %s", printed)}
	if !showToken {
		lines = append(lines, "Token not printed: stdout is not a terminal. Run `ssg dashboard` for the full URL.")
	}
	return openURL, append(lines,
		"Token auth enabled. Reprint URL any time: `ssg dashboard url`",
		"Disable auth (single-user dev / CI): `ssg dashboard auth off`")
}

func serveTightenLogMode(path string, logf func(string)) {
	fi, err := os.Lstat(path)
	if err != nil {
		return
	}
	if !fi.Mode().IsRegular() {
		logf(fmt.Sprintf("[serve] %s is not a regular file: its mode is not changed", path))
		return
	}
	perm := fi.Mode().Perm()
	if perm&0o077 == 0 {
		return
	}
	want := (perm &^ 0o077) | 0o600
	if err := serveChmod(path, want); err != nil {
		logf(fmt.Sprintf("[serve] warning: could not chmod %s to %04o (mode %04o): %v", path, want, perm, err))
		return
	}
	logf(fmt.Sprintf("[serve] chmod %s from %04o to %04o: the log once held the dashboard token", path, perm, want))
}

func serveOccupantLine(port int, info updateServeHealthInfo, supervisor string) (line string, same bool) {
	if info.version != "" && info.version == Version {
		return fmt.Sprintf(
			"[ssg] dashboard already running on 127.0.0.1:%d (pid %d, version %s, supervisor %s) — "+
				"already up to date, nothing to do",
			port, info.pid, info.version, supervisor), true
	}
	return fmt.Sprintf(
		"[ssg] dashboard already running on 127.0.0.1:%d (pid %d, version %s, supervisor %s) — "+
			"not starting a second one; run `ssg update` to apply a newer binary",
		port, info.pid, updateOrUnknown(info.version), supervisor), false
}

var (
	serveProbeHealthFn = updateProbeServeHealth
	serveNowFn         = time.Now
)

const (
	serveStandbyStateName   = "serve-standby-last.json"
	serveStandbyRepeatEvery = time.Hour
)

type serveStandbyState struct {
	Port      int    `json:"port"`
	PID       int    `json:"pid"`
	Version   string `json:"version"`
	PrintedAt int64  `json:"printedAt"`
}

func serveLiveDashboardEarlyExit(port int) (code int, handled bool) {
	if server.HasInheritedListener() {
		return 0, false
	}
	info, ok := serveProbeHealthFn(port)
	if !ok {
		return 0, false
	}
	supervisor := updateResolveParentKind(runtime.GOOS, info.supervisor, info.pid)
	if supervisor == "" {
		return 0, false
	}
	line, same := serveOccupantLine(port, info, supervisor)
	serveStandbyPrintOnce(serveStandbyState{Port: port, PID: info.pid, Version: info.version}, line)
	if same {
		return 0, true
	}
	return 1, true
}

func serveStandbyPrintOnce(cur serveStandbyState, line string) {
	path := config.Path(serveStandbyStateName)
	now := serveNowFn()
	if raw, err := os.ReadFile(path); err == nil {
		var last serveStandbyState
		if json.Unmarshal(raw, &last) == nil &&
			last.Port == cur.Port && last.PID == cur.PID && last.Version == cur.Version &&
			now.Sub(time.Unix(last.PrintedAt, 0)) < serveStandbyRepeatEvery {
			return
		}
	}
	fmt.Fprintln(os.Stderr, line)
	cur.PrintedAt = now.Unix()
	if raw, err := json.Marshal(cur); err == nil {
		_ = os.WriteFile(path, raw, 0o600)
	}
}

func serveReportPortOccupied(port int) (sameVersionHealthy bool) {
	if info, ok := updateProbeServeHealth(port); ok {
		supervisor := updateResolveParentKind(runtime.GOOS, info.supervisor, info.pid)
		if supervisor == "" {
			supervisor = "none"
		}
		line, same := serveOccupantLine(port, info, supervisor)
		fmt.Fprintln(os.Stderr, line)
		return same
	}
	fmt.Fprintf(os.Stderr, "[ssg] 127.0.0.1:%d is in use by a non-ssg process — not starting\n", port)
	return false
}

var dashLivePortFn = func() (int, bool) {
	if p, ok := serveOwnerRecordPort(); ok {
		return p, true
	}
	return desktopProbeDashboardPort()
}

func dashResolvePort() int {
	if p, ok := dashLivePortFn(); ok && p > 0 {
		return p
	}
	return serveDefaultPort
}

var (
	serveDaemonSocketWaitDeadline = 8 * time.Second
)

func serveBindLooksValid(s string) bool {
	if strings.HasPrefix(s, "[") || strings.HasSuffix(s, "]") {
		if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
			return false
		}
		ip := net.ParseIP(s[1 : len(s)-1])
		return ip != nil && strings.Contains(s, ":")
	}
	for _, c := range s {
		if !serveBindCharOK(c) {
			return false
		}
	}
	return s != ""
}

func serveBindCharOK(c rune) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') || c == '_' || c == '.' || c == ':'
}

func serveIsLoopbackBind(bind string) bool {
	switch bind {
	case "127.0.0.1", "::1", "[::1]", "localhost":
		return true
	}
	return false
}

func serveAuthPrefEnabled() bool {
	return serveDashboardReadAuthPref().Enabled
}

var serveAuthRefusal = server.AuthOffRefusal

func serveApplyAuthOff(authDisabled bool, bind string) {
	envDisable := os.Getenv("SSG_DASHBOARD_TOKEN") == "disable"
	pref := serveDashboardReadAuthPref()
	if !authDisabled && !envDisable && (pref.Enabled || (!pref.Present && !serveIsLoopbackBind(bind))) {
		return
	}
	if reason := serveAuthRefusal(); reason != "" {
		fmt.Fprintf(os.Stderr, "[serve] dashboard auth-off ignored, the token gate stays on: %s\n", reason)
		return
	}
	_ = os.Setenv("SSG_DASHBOARD_TOKEN", "disable")
	if authDisabled || (envDisable && os.Getenv("SSG_DASHBOARD_ALLOW_NO_AUTH") == "1") {
		fmt.Fprint(os.Stderr, serveAuthOffDevNotice)
		return
	}
	fmt.Fprint(os.Stderr, serveAuthOffNotice)
}

const serveAuthOffNotice = "[serve] Note: the token gate is off (default). " +
	"Cross-site browser requests that change state are refused. " +
	"Run `ssg dashboard auth on` to turn the token gate on.\n"

const serveAuthOffDevNotice = "[serve] WARNING: the token gate is off (development mode). " +
	"Cross-site browser requests that change state are refused.\n"

func serveEnsureDaemon() error {
	serveSweepOrphanDaemons()
	adopted, alive := serveAdoptDaemon()
	if adopted {
		clearDaemonSpawnStatus()
		return nil
	}

	if why := daemonOwnSocketUntrusted(); why != "" {
		refused := fmt.Errorf("ssg serve started no daemon: the daemon socket does not show that no daemon runs: %s. "+
			"Find the process that listens on the socket. If it is a daemon of yours, run `ssg daemon --stop`; "+
			"then start the daemon with `ssg daemon`. Or, if no process listens on the socket, remove the socket file", why)
		writeDaemonSpawnStatus(daemonSpawnStatus{
			AttemptedAt: time.Now().UTC().Format(time.RFC3339),
			SpawnError:  refused.Error(),
			LogPath:     config.DaemonLogPath(),
			NotOurs:     true,
		})
		return refused
	}

	sock := daemonOwnSocket()
	if reclaimed, blocked := serveReclaimStaleDaemonOwnership(sock); blocked != nil {
		wedgeErr := serveOwnershipWedgeError(blocked)
		writeDaemonSpawnStatus(daemonSpawnStatus{
			AttemptedAt: time.Now().UTC().Format(time.RFC3339),
			SpawnError:  wedgeErr.Error(),
			LogPath:     config.DaemonLogPath(),
		})
		return wedgeErr
	} else if reclaimed {
		fmt.Println("serve: cleared a stale daemon ownership lock left by an uncleanly-exited daemon")
	}

	cmd, logPath, closeLog := serveDaemonCmd()
	defer closeLog()
	if err := cmd.Start(); err != nil {
		writeDaemonSpawnStatus(daemonSpawnStatus{
			AttemptedAt: time.Now().UTC().Format(time.RFC3339),
			SpawnError:  err.Error(),
			LogPath:     logPath,
		})
		return fmt.Errorf("spawn daemon: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	procreap.Watch(pid)

	deadline := time.Now().Add(serveDaemonSocketWaitDeadline)
	for time.Now().Before(deadline) {
		if alive() {
			clearDaemonSpawnStatus()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	writeDaemonSpawnStatus(daemonSpawnStatus{
		AttemptedAt: time.Now().UTC().Format(time.RFC3339),
		PID:         pid,
		LogPath:     logPath,
	})
	return nil
}

func serveAdoptDaemon() (adopted bool, alive func() bool) {
	target, foreign := daemonOwnTarget(serveResolveDaemonSocket())
	if foreign {
		return false, serveOwnDaemonAlive
	}
	version, _ := serveProbeDaemonMetricsAt(target, 800*time.Millisecond)
	return version != "", serveOwnDaemonAlive
}

func serveDaemonCmd(extraArgs ...string) (cmd *exec.Cmd, logPath string, closeLog func()) {
	return serveDaemonCmdWithBin(config.SSGBinary(), extraArgs...)
}

func serveDaemonCmdWithBin(bin string, extraArgs ...string) (cmd *exec.Cmd, logPath string, closeLog func()) {
	args := append([]string{"daemon", "--ns=" + config.WorkspaceHash()}, extraArgs...)
	cmd = exec.Command(bin, args...)
	winhide.Hide(cmd)
	cmd.Env = append(config.StripStartupLockEnv(server.StripReexecHandoffEnv(serveEnvWithoutInspector())), "SSG_SERVE_PID="+strconv.Itoa(os.Getpid()))
	cmd.Stdin = nil
	logPath = config.DaemonLogPath()
	closeLog = func() {}
	if logF := serveOpenDaemonLog(); logF != nil {
		cmd.Stdout = logF
		cmd.Stderr = logF
		closeLog = func() { _ = logF.Close() }
	} else {
		cmd.Stdout = nil
		cmd.Stderr = nil
	}
	serveDetach(cmd)
	return cmd, logPath, closeLog
}

//goperf:ignore GP001 persisted json key order
type daemonSpawnStatus struct {
	AttemptedAt      string `json:"attempted_at"`
	PID              int    `json:"pid,omitempty"`
	SpawnError       string `json:"spawn_error,omitempty"`
	LogPath          string `json:"log_path,omitempty"`
	WatchdogGaveUp   bool   `json:"watchdog_gave_up,omitempty"`
	WatchdogAttempts int    `json:"watchdog_attempts,omitempty"`
	NotOurs          bool   `json:"not_ours,omitempty"`
}

func daemonSpawnStatusPath() string {
	return config.Path("run", config.WorkspaceHash(), "daemon-spawn.json")
}

func writeDaemonSpawnStatus(rec daemonSpawnStatus) {
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	path := daemonSpawnStatusPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, b, 0o644)
}

func clearDaemonSpawnStatus() {
	_ = os.Remove(daemonSpawnStatusPath())
}

func readDaemonSpawnStatus() (daemonSpawnStatus, bool) {
	b, err := os.ReadFile(daemonSpawnStatusPath())
	if err != nil {
		return daemonSpawnStatus{}, false
	}
	var rec daemonSpawnStatus
	if json.Unmarshal(b, &rec) != nil {
		return daemonSpawnStatus{}, false
	}
	return rec, true
}

const serveDaemonLogMaxBytes = 1 << 20

func serveOpenDaemonLog() *os.File {
	logPath := config.DaemonLogPath()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil
	}
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > serveDaemonLogMaxBytes {
		_ = os.Rename(logPath, logPath+".1")
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil
	}
	return f
}

func serveEnsureDataDir() {
	dataDir := config.Dir()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		fallback := serveWritableFallback()
		if fallback != "" && fallback != dataDir {
			fmt.Fprintf(os.Stderr,
				"[serve] data dir %q unwritable (%v); falling back to %q\n",
				dataDir, err, fallback)
			_ = os.Setenv("SIGMASHAKE_HOME", fallback)
		} else {
			fmt.Fprintf(os.Stderr, "[serve] data dir %q unwritable (%v); continuing in degraded mode\n",
				dataDir, err)
		}
		return
	}
	runDir := filepath.Dir(config.DaemonSocketPath())
	if runDir != dataDir {
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "[serve] run dir %q: %v (daemon will retry)\n", runDir, err)
		}
	}
}

func serveWritableFallback() string {
	for _, base := range []func() (string, error){os.UserCacheDir, func() (string, error) { return os.TempDir(), nil }} {
		dir, err := base()
		if err != nil || dir == "" {
			continue
		}
		candidate := filepath.Join(dir, "sigmashake")
		if mkErr := os.MkdirAll(candidate, 0o755); mkErr == nil {
			return candidate
		}
	}
	return ""
}

func serveReapSiblings() {
	serveReapStaleSiblingServesFn(serveLog{}, serveRunPort, serveDefaultPort)
}

var serveReapStaleSiblingServesFn = procsweep.ReapStaleSiblingServes

var (
	serveReapSiblingsFn = serveReapSiblings
	serveBindFreeFn     = serveBindFree
)

func serveShouldRunPreamble(bind string, port int) bool {
	return server.HasInheritedListener() || serveBindFreeFn(bind, port)
}

func serveScheduleReap(bind string, port int, ready <-chan struct{}) {
	if serveShouldRunPreamble(bind, port) {
		go func() {
			<-ready
			serveReapSiblingsFn()
		}()
		return
	}
	serveReapSiblingsFn()
	if !serveBindFreeFn(bind, port) {
		fmt.Fprintf(os.Stderr, "[serve] port %d still in use after reaping stale siblings; the listener bind below will report the conflict\n", port)
	}
}

func serveBindFree(bind string, port int) bool {
	addr := net.JoinHostPort(bind, strconv.Itoa(port))
	deadline := time.Now().Add(serveBindSettle)
	for {
		free, err := serveBindProbeOnce(addr)
		if free {
			return true
		}
		if !authAddrInUse(err) || !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(serveBindSettleStep)
	}
}

func serveBindProbeOnce(addr string) (bool, error) {
	if runtime.GOOS == "linux" {
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
	}
	ln, err := serveBindListen("tcp", addr)
	if err != nil {
		return false, err
	}
	_ = ln.Close()
	return true, nil
}

var (
	serveBindSettle     = 500 * time.Millisecond
	serveBindSettleStep = 10 * time.Millisecond
	serveBindListen     = net.Listen
)

func serveStartSettled(start func() error, settle, step time.Duration) error {
	deadline := time.Now().Add(settle)
	for {
		err := start()
		if err == nil || !strings.HasPrefix(err.Error(), "server: listen ") ||
			!authAddrInUse(err) || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(step)
	}
}

func servdOwnerPath() string { return config.ServeOwnerPath() }

type servdOwnerRecord = config.ServeOwnerRecord

func serveAfterReady(ready <-chan struct{}, claimPIDFiles, warmProbe func()) {
	<-ready
	claimPIDFiles()
	warmProbe()
}

func serveWarmClaudeProbes() {
	terminal.WarmClaudeRemoteControlProbe()
	terminal.WarmClaudeAdvisorProbe()
}

var servePIDHealInterval = 30 * time.Second

var servePIDHealBackoff = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 15 * time.Second}

var (
	servePIDMu       sync.Mutex
	servePIDShutdown bool
)

func serveBeginPIDShutdown() {
	servePIDMu.Lock()
	servePIDShutdown = true
	servePIDMu.Unlock()
}

func serveReadOwnerRecord() (rec servdOwnerRecord, ok bool) {
	b, err := os.ReadFile(servdOwnerPath())
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.PID <= 0 {
		return servdOwnerRecord{}, false
	}
	return rec, true
}

var serveRunPort int

type serveOwnerFile struct {
	config.ServeOwnerRecord
	Port int `json:"port,omitempty"`
}

func serveOwnerRecordPort() (port int, ok bool) {
	b, err := os.ReadFile(servdOwnerPath())
	if err != nil {
		return 0, false
	}
	var rec serveOwnerFile
	if json.Unmarshal(b, &rec) != nil || rec.PID <= 0 || rec.Port <= 0 || rec.Port > 65535 {
		return 0, false
	}
	if !serveOwnerLive(rec.PID, rec.StartToken, rec.Executable) {
		return 0, false
	}
	return rec.Port, true
}

func serveReadPIDRecord() int {
	b, err := os.ReadFile(config.ServePidPath())
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func serveOtherLiveOwner() bool {
	pid := serveReadPIDRecord()
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	var token, exe string
	if rec, ok := serveReadOwnerRecord(); ok && rec.PID == pid {
		token, exe = rec.StartToken, rec.Executable
	}
	return serveOwnerLive(pid, token, exe)
}

var serveOwnerProbeFn = lifecycle.OwnerProbe

func serveOwnerLive(pid int, token, exe string) bool {
	return serveOwnerProbeFn(pid, token, exe) == lifecycle.OwnerAlive
}

func serveOwnerFileHeldByOther() bool {
	rec, ok := serveReadOwnerRecord()
	if !ok || rec.PID == os.Getpid() {
		return false
	}
	return serveOwnerLive(rec.PID, rec.StartToken, rec.Executable)
}

func serveRecordNamesSelf() bool {
	if serveReadPIDRecord() != os.Getpid() {
		return false
	}
	rec, ok := serveReadOwnerRecord()
	return ok && (rec.PID == os.Getpid() || serveOwnerFileHeldByOther())
}

func serveReleasePIDFile() {
	servePIDMu.Lock()
	defer servePIDMu.Unlock()
	if serveReadPIDRecord() == os.Getpid() {
		_ = os.Remove(config.ServePidPath())
	}
}

func serveHealPIDFiles() {
	if serveRecordNamesSelf() || serveOtherLiveOwner() {
		return
	}
	serveClaimPIDFiles()
}

func serveRunPIDHeal(ready, stop <-chan struct{}, interval time.Duration) {
	select {
	case <-ready:
	case <-stop:
		return
	}
	backoff := servePIDHealBackoff
	firstDelay := interval
	if len(backoff) > 0 {
		firstDelay = backoff[0]
	}
	t := time.NewTimer(firstDelay)
	defer t.Stop()
	for i := 0; ; i++ {
		if i > 0 {
			d := interval
			if i < len(backoff) {
				d = backoff[i]
			}
			t.Reset(d)
		}
		select {
		case <-t.C:
			serveHealPIDFiles()
		case <-stop:
			return
		}
	}
}

func serveClaimPIDFiles() {
	servePIDMu.Lock()
	defer servePIDMu.Unlock()
	if servePIDShutdown || serveOtherLiveOwner() {
		return
	}
	pidPath := config.ServePidPath()
	_ = os.MkdirAll(filepath.Dir(pidPath), 0o755)
	serveAtomicWriteRecord(pidPath, strconv.Itoa(os.Getpid()))

	if serveOwnerFileHeldByOther() {
		return
	}
	serveWriteOwnerFile()
}

func serveWriteOwnerFile() {
	owner := lifecycle.CurrentOwnerIdentity()
	rec := serveOwnerFile{ServeOwnerRecord: servdOwnerRecord{
		PID:        owner.PID,
		StartToken: owner.StartToken,
		Executable: owner.Executable,
		RecordedAt: time.Now().UTC().Format(time.RFC3339),
	}, Port: serveRunPort}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	path := servdOwnerPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	serveAtomicWriteRecord(path, string(b))
}

func serveAtomicWriteRecord(path, content string) {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 4
	}
	for i := 0; i < attempts; i++ {
		if err := atomicWrite(path, content); err == nil {
			return
		}
		if i+1 < attempts {
			time.Sleep(15 * time.Millisecond)
		}
	}
}

func serveSweepOrphanDaemons() {
	isDev := os.Getenv("SSG_SOURCE_ENTRY") != ""
	reported, buildID := serveProbeDaemonMetrics(serveSweepProbeTimeout)
	if reported == "" {
		return
	}
	if !isDev && reported == Version {
		buildID = serveAwaitBuildID(buildID)
	}
	if !isDev && reported == Version && !serveDaemonImageStale(buildID) {
		return
	}
	if serveSweepHandoffDone() {
		return
	}
	if serveSweepStopDaemon() == nil {
		serveWaitDaemonGone(serveDaemonGoneDeadline)
	}
}

func serveSweepHandoffDone() bool {
	if sock, foreign := daemonOwnTarget(serveResolveDaemonSocket()); foreign {
		fmt.Printf("serve: no swap: %s\n", daemonForeignDescription(sock))
		return true
	}
	switch serveHandoffFn() {
	case handoffSwapped:
		return true
	case handoffBusy:
		fmt.Println("serve: daemon swap skipped: another handoff holds the swap lock; the running daemon keeps serving (retry: ssg daemon --refresh)")
		return true
	case handoffKept:
		fmt.Println("serve: daemon swap refused: the new image loaded less healthy rules than the running daemon, which keeps serving (see the daemon log)")
		return true
	case handoffAborted:
		fmt.Println("serve: daemon swap failed: the new image could not take over; the running daemon keeps serving (see the daemon log)")
		return true
	case handoffNoPredecessor:
		fmt.Println("serve: no daemon of this workspace namespace was running when the swap started; serve starts one")
		return true
	}
	return false
}

var serveSweepProbeTimeout = 800 * time.Millisecond

type handoffOutcome int

const (
	handoffSwapped handoffOutcome = iota
	handoffBusy
	handoffKept
	handoffAborted
	handoffFailed
	handoffNoPredecessor
)

var serveHandoffFn = serveHandoffDaemon

var serveHandoffWait = serveDaemonSocketWaitDeadline

const serveHandoffProbeTimeout = 250 * time.Millisecond

var (
	serveHandoffBusyTries = 3
	serveHandoffBusyPause = 300 * time.Millisecond
)

var serveHandoffBin = config.SSGBinary

var serveHandoffAllowed = func() bool {
	return daemon.HandoffSupported() && !config.RunningFromTestBinary()
}

func serveHandoffDaemon() handoffOutcome {
	if !serveHandoffAllowed() {
		return handoffFailed
	}
	for try := 1; ; try++ {
		out := serveHandoffOnce()
		if out != handoffBusy || try >= serveHandoffBusyTries {
			return out
		}
		time.Sleep(serveHandoffBusyPause)
	}
}

func serveHandoffOnce() handoffOutcome {
	cmd, _, closeLog := serveDaemonCmdWithBin(serveHandoffBin(), "--handoff")
	defer closeLog()
	if err := cmd.Start(); err != nil {
		return handoffFailed
	}
	pid := cmd.Process.Pid
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.Now().Add(serveHandoffWait)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for time.Now().Before(deadline) {
		select {
		case err := <-exited:
			return serveHandoffResult(err)
		case <-tick.C:
			if serveProbeDaemonPID(serveHandoffProbeTimeout) == pid {
				return handoffSwapped
			}
		}
	}
	fmt.Printf("serve: daemon swap still pending (successor pid %d); the running daemon serves until it ends (see the daemon log)\n", pid)
	return handoffSwapped
}

func handoffExitOutcome(err error) handoffOutcome {
	if err == nil {
		return handoffSwapped
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		switch exitErr.ExitCode() {
		case daemon.ExitHandoffBusy:
			return handoffBusy
		case daemon.ExitHandoffKept:
			return handoffKept
		case daemon.ExitHandoffAborted:
			return handoffAborted
		}
	}
	return handoffFailed
}

func serveHandoffResult(err error) handoffOutcome {
	out := handoffExitOutcome(err)
	if out == handoffKept && !serveOwnDaemonAlive() {
		return handoffNoPredecessor
	}
	return out
}

func serveProbeDaemonPID(timeout time.Duration) int {
	return serveProbeDaemonPIDAt(serveResolveDaemonSocket(), timeout)
}

func serveProbeDaemonPIDAt(sock string, timeout time.Duration) int {
	pid, _, _ := serveProbeDaemonStateAt(sock, timeout)
	return pid
}

type serveProbeState int

const (
	serveProbeNoSocket serveProbeState = iota
	serveProbeNotDaemon
	serveProbeDaemon
	serveProbeNotOurs
)

func serveProbeDaemonStateAt(sock string, timeout time.Duration) (int, serveProbeState, string) {
	conn, err := serveDialDaemon(sock, timeout)
	if err != nil {
		if class, why := classifyDialError(sock, err); class == dialNotOurs {
			return 0, serveProbeNotOurs, why
		}
		return 0, serveProbeNoSocket, ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write([]byte(`{"__cmd":"metrics"}` + "\n")); err != nil {
		return 0, serveProbeNotDaemon, "it accepted the connection and then did not take the request"
	}
	line, _ := bufio.NewReader(conn).ReadBytes('\n')
	if len(line) == 0 {
		return 0, serveProbeNotDaemon, "it gave no reply"
	}
	var parsed struct {
		PID int `json:"pid"`
	}
	if json.Unmarshal(line, &parsed) != nil {
		return 0, serveProbeNotDaemon, "its reply is not JSON"
	}
	if parsed.PID == 0 {
		return 0, serveProbeNotDaemon, "its reply has no pid"
	}
	return parsed.PID, serveProbeDaemon, ""
}

var serveSweepStopDaemon = daemonStop

const serveDaemonGoneDeadline = 3 * time.Second

func serveWaitDaemonGone(deadline time.Duration) {
	end := time.Now().Add(deadline)
	for time.Now().Before(end) {
		if !serveDaemonAlive() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

var (
	serveBuildIDRetries   = 5
	serveBuildIDRetryWait = 100 * time.Millisecond
)

func serveAwaitBuildID(id string) string {
	if id != "" || daemon.SelfBuildID() == "" {
		return id
	}
	for i := 0; i < serveBuildIDRetries && id == ""; i++ {
		time.Sleep(serveBuildIDRetryWait)
		_, id = serveProbeDaemonMetrics(800 * time.Millisecond)
	}
	return id
}

func serveDaemonImageStale(daemonBuildID string) bool {
	self := daemon.SelfBuildID()
	return self != "" && self != daemonBuildID
}

func serveAdoptUnbackedDaemon() bool {
	return serveProbeDaemonSocket(800*time.Millisecond) != ""
}

func serveEnvWithoutInspector() []string {
	src := os.Environ()
	out := make([]string, 0, len(src))
	for _, kv := range src {
		if strings.HasPrefix(kv, "BUN_INSPECT=") || strings.HasPrefix(kv, "SSG_INSPECTOR_SPAWNED=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

const serveDaemonAliveProbeTimeout = 250 * time.Millisecond

func serveDaemonAlive() bool {
	return serveProbeDaemonSocket(serveDaemonAliveProbeTimeout) != ""
}

func serveProbeDaemonSocket(timeout time.Duration) string {
	version, _ := serveProbeDaemonMetrics(timeout)
	return version
}

var serveResolveDaemonSocket = config.ResolveDaemonSocket

func serveProbeDaemonMetrics(timeout time.Duration) (version, buildID string) {
	return serveProbeDaemonMetricsAt(serveResolveDaemonSocket(), timeout)
}

func serveOwnDaemonAlive() bool {
	version, _ := serveProbeDaemonMetricsAt(daemonOwnSocket(), serveDaemonAliveProbeTimeout)
	return version != ""
}

func serveProbeDaemonMetricsAt(sock string, timeout time.Duration) (version, buildID string) {
	version, buildID, _ = serveProbeDaemonMetricsDial(sock, timeout)
	return version, buildID
}

func serveProbeDaemonMetricsDial(sock string, timeout time.Duration) (version, buildID, untrusted string) {
	conn, err := serveDialDaemon(sock, timeout)
	if err != nil {
		if class, why := classifyDialError(sock, err); class == dialNotOurs {
			return "", "", why
		}
		return "", "", ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write([]byte(`{"__cmd":"metrics"}` + "\n")); err != nil {
		return "", "", ""
	}
	line, _ := bufio.NewReader(conn).ReadBytes('\n')
	var parsed struct {
		Version    string `json:"version"`
		SSGVersion string `json:"ssg_version"`
		BuildID    string `json:"build_id"`
	}
	if json.Unmarshal(line, &parsed) != nil {
		return "", "", ""
	}
	version = reconcileVersionFields(parsed.Version, parsed.SSGVersion)
	if version == "" {
		return "", "", ""
	}
	return version, parsed.BuildID, ""
}

func reconcileVersionFields(version, ssgVersion string) string {
	switch {
	case version != "" && ssgVersion != "":
		if version != ssgVersion {
			return ""
		}
		return version
	case ssgVersion != "":
		return ssgVersion
	default:
		return version
	}
}

func serveStopDaemonViaPIDFile() {
	_ = daemonStop()
}

var serveStopDaemonFn = serveStopDaemonViaPIDFile

var serveSignalShutdownDeadline = 30 * time.Second

func serveMaybeOpenBrowser(url string, fl serveFlags) {
	skip := fl.noBrowser ||
		os.Getenv("SSG_NO_BROWSER") == "1" ||
		os.Getenv("SSH_CONNECTION") != ""
	if skip {
		return
	}

	if server.HasInheritedListener() || os.Getenv("SSG_SERVE_REEXEC") == "1" {
		return
	}

	cooldownPath := config.Path(".dashboard_last_open")
	if _, err := os.Stat(cooldownPath); err == nil {
		fmt.Println("Browser auto-open skipped: dashboard already opened once")
		return
	}

	if r := serveOpenBrowser(url); r.opened {
		fmt.Println("Opening dashboard in default browser...")
		_ = os.MkdirAll(filepath.Dir(cooldownPath), 0o755)
		_ = os.WriteFile(cooldownPath, []byte{}, 0o644)
	} else if r.reason != "" {
		fmt.Printf("Browser auto-open skipped: %s\n", r.reason)
	}
}

func newDashboardCmd() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "dashboard",
		Short: "Show or manage the dashboard URL and auth token",
		Long: "Show or manage the local approval dashboard URL and auth token.\n\n" +
			"  ssg dashboard              show URL + auth status (default)\n" +
			"  ssg dashboard url          print a sign-in URL (single use, valid 60 s, if auth on)\n" +
			"  ssg dashboard token        print just the bare token\n" +
			"  ssg dashboard open         open a sign-in URL in the default browser\n" +
			"  ssg dashboard rotate       generate a new token (invalidates old)\n" +
			"  ssg dashboard auth status  show auth state + token age\n" +
			"  ssg dashboard auth on      enable auth (token-gated)\n" +
			"  ssg dashboard auth off     disable auth (clear token; persist preference)",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return dashRunStatus(jsonOut)
		},
	}
	cmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Print URL, token, auth state",
		RunE:  func(_ *cobra.Command, _ []string) error { return dashRunStatus(jsonOut) },
	}
	urlCmd := &cobra.Command{
		Use:   "url",
		Short: "Print a sign-in URL (single use, valid 60 s, if auth on)",
		Long: "Print the dashboard URL. With auth on, the URL holds a single-use code that\n" +
			"works once and for 60 seconds, not the owner token. Run the command again\n" +
			"for a new link. An older serve takes the token in the URL (this fallback\n" +
			"ends in a later release).",
		RunE: func(_ *cobra.Command, _ []string) error { return dashRunURL(jsonOut) },
	}
	tokenCmd := &cobra.Command{
		Use:   "token",
		Short: "Print just the bare token",
		RunE:  func(_ *cobra.Command, _ []string) error { return dashRunToken(jsonOut) },
	}
	openCmd := &cobra.Command{
		Use:   "open",
		Short: "Open a sign-in URL in the default browser (single use, valid 60 s)",
		Long: "Open the dashboard in the default browser. With auth on, the URL holds a\n" +
			"single-use code that works once and for 60 seconds, not the owner token.",
		RunE: func(_ *cobra.Command, _ []string) error { return dashRunOpen(jsonOut) },
	}
	rotateCmd := &cobra.Command{
		Use:   "rotate",
		Short: "Generate a new token (invalidates the old one)",
		RunE:  func(_ *cobra.Command, _ []string) error { return dashRunRotate(jsonOut) },
	}
	authCmd := &cobra.Command{
		Use:   "auth [status|on|off]",
		Short: "Persist the auth on/off preference",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			action := "status"
			if len(args) > 0 {
				action = args[0]
			}
			switch action {
			case "status":
				return dashRunStatus(jsonOut)
			case "on", "enable":
				return dashRunAuthOn(jsonOut)
			case "off", "disable":
				return dashRunAuthOff(jsonOut)
			default:
				fmt.Fprintf(os.Stderr, "ssg dashboard auth: unknown action '%s'. Use: status | on | off\n", action)
				osExit(1)
				return nil
			}
		},
	}

	cmd.AddCommand(statusCmd, urlCmd, tokenCmd, openCmd, rotateCmd, authCmd)
	return cmd
}

type dashTokenFile = config.DashTokenRecord

var dashTokenAsRead *dashTokenFile

func dashReadTokenFile() *dashTokenFile {
	if dashTokenAsRead != nil {
		cp := *dashTokenAsRead
		return &cp
	}
	rec, err := config.ReadDashboardToken()
	if err != nil {
		return nil
	}
	return &rec
}

func dashWriteTokenFile(token string) error {
	_, err := dashWriteTokenFileBytes(token)
	return err
}

func dashWriteTokenFileBytes(token string) ([]byte, error) {
	instance, err := serveRandomUUID()
	if err != nil {
		return nil, err
	}
	payload := config.EncodeDashTokenRecord(dashTokenFile{
		Token:     token,
		CreatedAt: time.Now().UnixMilli(),
		Instance:  instance,
	})
	if err := dashAtomicWrite(payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func dashAtomicWrite(data []byte) error {
	err := config.WriteDashboardTokenRaw(data)
	if errors.Is(err, config.ErrDashTokenInsecure) {
		return fmt.Errorf("%s is a symlink or not a regular file. `ssg dashboard rotate` does not write through it. "+
			"Replace it with a regular file, then run `ssg dashboard rotate` again. The file was not changed: %w",
			config.DashboardTokenPath(), err)
	}
	return err
}

func dashMakeURL(token string) string {
	base := fmt.Sprintf("http://%s:%d", serveDefaultBind, dashResolvePort())
	if token != "" {
		return base + "?token=" + token
	}
	return base
}

func dashTokenAgeDays(createdAt int64) int64 {
	if createdAt == 0 {
		return -1
	}
	return (time.Now().UnixMilli() - createdAt) / (24 * 60 * 60 * 1000)
}

func dashTokenShown(pref serveDashboardAuthPref, tf *dashTokenFile) bool {
	return tf != nil && tf.Token != "" && (!pref.Present || pref.Enabled)
}

func dashAuthOn(pref serveDashboardAuthPref, tf *dashTokenFile) bool {
	return pref.Enabled || (!pref.Present && tf != nil && tf.Token != "")
}

func dashRunStatus(jsonOut bool) error {
	pref := serveDashboardReadAuthPref()
	tf := dashReadTokenFile()
	var token string
	if dashTokenShown(pref, tf) {
		token = tf.Token
	}
	authOn := dashLiveAuthOn(dashResolvePort(), pref, tf)
	url := dashMakeURL(token)
	var createdAt int64
	ageDays := int64(-1)
	if tf != nil {
		createdAt = tf.CreatedAt
		ageDays = dashTokenAgeDays(tf.CreatedAt)
	}

	if jsonOut {
		out := map[string]any{
			"auth_enabled":     authOn,
			"url":              url,
			"token":            dashNullableStr(token),
			"token_created_at": dashNullableInt(createdAt),
			"token_age_days":   dashNullableAge(ageDays),
			"token_path":       config.DashboardTokenPath(),
			"bind":             serveDefaultBind,
			"port":             dashResolvePort(),
		}
		b, _ := json.Marshal(out)
		fmt.Println(string(b))
		return nil
	}

	ageStr := "(no token yet — run `ssg serve` once to generate)"
	if ageDays == 0 {
		ageStr = "today"
	} else if ageDays > 0 {
		ageStr = fmt.Sprintf("%dd ago", ageDays)
	}

	authStr := "off"
	if authOn {
		authStr = "on (token-gated)"
	}
	tokenStr := "(none — auth disabled)"
	if token != "" {
		tokenStr = token
	}

	fmt.Print("SSG Dashboard\n" +
		fmt.Sprintf("  URL:           %s\n", url) +
		fmt.Sprintf("  Auth:          %s\n", authStr) +
		fmt.Sprintf("  Token:         %s\n", tokenStr) +
		fmt.Sprintf("  Token created: %s\n", ageStr) +
		fmt.Sprintf("  Bind:          %s:%d (loopback only)\n\n", serveDefaultBind, dashResolvePort()) +
		"Commands:\n" +
		"  ssg dashboard url       Print the URL (copy/paste-friendly)\n" +
		"  ssg dashboard open      Open the URL in your browser\n" +
		"  ssg dashboard rotate    Rotate the token (invalidates old)\n" +
		"  ssg dashboard auth off  Turn the token gate off (default)\n" +
		"  ssg dashboard auth on   Turn the token gate on\n")
	return nil
}

func dashRunURL(jsonOut bool) error {
	pref := serveDashboardReadAuthPref()
	s := dashSignInURL("/")
	if jsonOut {
		b, _ := json.Marshal(dashSignInJSON(s, dashSignInAuthEnabled(pref.Enabled, s)))
		fmt.Println(string(b))
		return nil
	}
	fmt.Println(s.URL)
	dashPrintSignInNote(s)
	return nil
}

func dashRunToken(jsonOut bool) error {
	pref := serveDashboardReadAuthPref()
	tf := dashReadTokenFile()
	if !dashTokenShown(pref, tf) {
		if jsonOut {
			b, _ := json.Marshal(map[string]any{"token": nil, "auth_enabled": pref.Enabled, "caps": server.CurrentAuthCaps()})
			fmt.Println(string(b))
			return nil
		}
		if pref.Enabled {
			fmt.Fprint(os.Stderr, "ssg dashboard: no token yet — run `ssg serve` once to generate.\n")
		} else {
			fmt.Fprint(os.Stderr, "ssg dashboard: auth is off — there is no token.\n")
		}
		osExit(1)
		return nil
	}
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"token": tf.Token, "auth_enabled": true, "caps": server.CurrentAuthCaps()})
		fmt.Println(string(b))
		return nil
	}
	fmt.Println(tf.Token)
	return nil
}

func dashRunOpen(jsonOut bool) error {
	pref := serveDashboardReadAuthPref()
	s := dashSignInURL("/")
	r := serveOpenBrowser(s.URL)
	if jsonOut {
		m := dashSignInJSON(s, dashSignInAuthEnabled(pref.Enabled, s))
		m["opened"] = r.opened
		m["reason"] = dashNullableStr(r.reason)
		b, _ := json.Marshal(m)
		fmt.Println(string(b))
		return nil
	}
	if r.opened {
		fmt.Printf("Opening %s\n", s.URL)
	} else {
		reason := r.reason
		if reason == "" {
			reason = "unknown"
		}
		fmt.Printf("%s\n(browser auto-open skipped: %s)\n", s.URL, reason)
	}
	dashPrintSignInNote(s)
	return nil
}

var dashRotateReloadTimeout = 45 * time.Second

var (
	dashRotateProbeTimeout = 2 * time.Second
	dashRotateProbeTries   = 3
)

var dashRotateLateGrace = 2 * time.Second

var dashRotateLateSleep = time.Sleep

var dashRotatePollInterval = 200 * time.Millisecond

const (
	dashReloadApplied    = "applied"
	dashReloadNotRunning = "not_running"
	dashReloadSkipped    = "not_reloaded"
	dashReloadFailed     = "failed"
	dashReloadTimedOut   = "timed_out"
	dashReloadNoHealth   = "no_health"
)

var dashRotateReloadFn = dashRotateReload

func dashRotateReload(oldTok *dashTokenFile, newToken string) (state, detail string) {
	port := dashResolvePort()
	healthy, answers := dashRotateProbe(port)
	if !healthy {
		if answers {
			return dashReloadNoHealth, fmt.Sprintf(
				"a serve answers on port %d but did not report health", port)
		}
		return dashReloadNotRunning, ""
	}
	if oldTok != nil && oldTok.Token != "" && slices.Contains(server.CurrentAuthCaps(), "rotate1") {
		if state, detail, done := dashRotateByEndpoint(port, oldTok.Token, newToken); done {
			return state, detail
		}
	}
	if updateApplyGOOS == "windows" {
		return dashReloadSkipped, "a live reload is not available on Windows"
	}
	if oldTok == nil || oldTok.Token == "" {
		return dashReloadSkipped, "there was no previous token file to authenticate with"
	}
	dashTokenAsRead = oldTok
	opID := fmt.Sprintf("dashboard-rotate-%d", time.Now().UnixNano())
	ok, caveat := requestServeReexec(port, opID, "")
	dashTokenAsRead = nil
	if !ok {
		if strings.Contains(caveat, fmt.Sprintf("HTTP %d", http.StatusUnauthorized)) {
			caveat = "the running serve does not accept the token in the token file " +
				"(it holds a different token in memory, or it was started with SSG_DASHBOARD_TOKEN), " +
				"so rotate cannot reload it. The serve reads the token file at its next start"
		}
		return dashReloadFailed, caveat
	}
	deadline := time.Now().Add(dashRotateReloadTimeout)
	for !authVerifyDashToken(port, newToken) {
		if time.Now().After(deadline) {
			return dashReloadTimedOut, fmt.Sprintf(
				"the serve on port %d did not accept the new token within %s. "+
					"The serve log has the reason (for example, the file of the serve binary was replaced on disk)",
				port, dashRotateReloadTimeout)
		}
		time.Sleep(dashRotatePollInterval)
	}
	return dashReloadApplied, ""
}

func dashRotateByEndpoint(port int, oldToken, newToken string) (state, detail string, done bool) {
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/dashboard/rotate", port), nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("X-SigmaShake-Token", oldToken)
	resp, err := (&http.Client{Timeout: dashRotateReloadTimeout}).Do(req)
	if err != nil {
		if tf := dashReadTokenFile(); tf != nil && tf.Token != "" &&
			tf.Token != oldToken && tf.Token != newToken && authVerifyDashToken(port, tf.Token) {
			return dashReloadApplied, "", true
		}
		return dashReloadFailed, fmt.Sprintf("the rotate request to port %d failed: %v", port, err), true
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return dashReloadApplied, "", true
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusConflict:
		return "", "", false
	case http.StatusUnauthorized:
		return dashReloadFailed, "the running serve does not accept the token in the token file " +
			"(it holds a different token in memory, or it was started with SSG_DASHBOARD_TOKEN), " +
			"so rotate cannot reload it. The serve reads the token file at its next start", true
	}
	return dashReloadFailed, fmt.Sprintf("the rotate endpoint on port %d returned HTTP %d", port, resp.StatusCode), true
}

func dashRotateProbe(port int) (healthy, answers bool) {
	client := &http.Client{Timeout: dashRotateProbeTimeout}
	for i := 0; i < dashRotateProbeTries; i++ {
		if i > 0 {
			time.Sleep(dashRotatePollInterval)
		}
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
		if err != nil {
			continue
		}
		var body struct {
			PID int `json:"pid"`
		}
		ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&body) == nil && body.PID > 0
		resp.Body.Close()
		if ok {
			return true, true
		}
	}
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), dashRotateProbeTimeout)
	if err != nil {
		return false, false
	}
	_ = c.Close()
	return false, true
}

func dashRotateRollback(raw []byte, existed bool) error {
	if !existed {
		return config.RemoveDashboardToken()
	}
	return dashAtomicWrite(raw)
}

func dashRotateLateCheck(oldTok *dashTokenFile, token string) (late, neither bool) {
	dashRotateLateSleep(dashRotateLateGrace)
	port := dashResolvePort()
	if authVerifyDashToken(port, token) {
		return true, false
	}
	return false, oldTok == nil || !authVerifyDashToken(port, oldTok.Token)
}

func dashRotateReportFailure(jsonOut bool, state, detail string, rbErr error, neither bool) error {
	if jsonOut {
		m := map[string]any{
			"rotated":      false,
			"reload":       state,
			"reload_error": detail,
			"rolled_back":  rbErr == nil,
		}
		if rbErr != nil {
			m["rollback_error"] = rbErr.Error()
		}
		b, _ := json.Marshal(m)
		fmt.Println(string(b))
	}
	fmt.Fprintf(os.Stderr, "ssg dashboard: the running serve did not reload: %s\n", detail)
	if rbErr != nil {
		fmt.Fprintf(os.Stderr, "ssg dashboard: ROLLBACK FAILED. The token file %s still holds the NEW token.\n"+
			"Reason: %v\n"+
			"The running serve can hold the old token. Fix the file, or run `ssg dashboard rotate` again.\n",
			config.DashboardTokenPath(), rbErr)
		return excSilentErr{}
	}
	fmt.Fprint(os.Stderr, "The token file was rolled back. The token did not change.\n")
	if state == dashReloadNoHealth {
		fmt.Fprint(os.Stderr, "Run `ssg dashboard rotate` again when the serve reports health.\n")
	}
	if neither {
		fmt.Fprintf(os.Stderr, "WARNING: the serve on port %d accepts neither the old token nor the new token.\n"+
			"Its state is not known. Check the serve before you use the dashboard.\n", dashResolvePort())
	}
	return excSilentErr{}
}

func dashRunRotate(jsonOut bool) error {
	token, err := serveRandomUUID()
	if err != nil {
		return fmt.Errorf("dashboard: rotate token: %w", err)
	}
	oldRaw, readErr := config.ReadDashboardTokenRaw()
	oldTok := dashReadTokenFile()
	newRaw, err := dashWriteTokenFileBytes(token)
	if err != nil {
		return fmt.Errorf("dashboard: rotate token: %w", err)
	}
	state, detail := dashRotateReloadFn(oldTok, token)
	switch state {
	case dashReloadFailed, dashReloadTimedOut, dashReloadNoHealth:
		rbErr := dashRotateRollback(oldRaw, readErr == nil)
		late, neither := false, false
		if rbErr == nil && state == dashReloadTimedOut {
			late, neither = dashRotateLateCheck(oldTok, token)
		}
		if !late {
			return dashRotateReportFailure(jsonOut, state, detail, rbErr, neither)
		}
		if err := dashAtomicWrite(newRaw); err != nil {
			return fmt.Errorf("dashboard: the serve accepts the new token late, but the token file %s "+
				"still holds the OLD token and could not be written again: %w", config.DashboardTokenPath(), err)
		}
		state, detail = dashReloadApplied, "the serve reloaded late, after the wait ended. The token file was written again"
	}
	if state == dashReloadApplied {
		if tf := dashReadTokenFile(); tf != nil && tf.Token != "" {
			token = tf.Token
		}
	}
	dashRotatePrintSuccess(jsonOut, token, state, detail)
	return nil
}

func dashRotatePrintSuccess(jsonOut bool, token, state, detail string) {
	url := dashMakeURL(token)
	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"rotated":                true,
			"token":                  token,
			"url":                    url,
			"reload":                 state,
			"reload_detail":          dashNullableStr(detail),
			"rolled_back":            false,
			"open_tabs_need_refresh": true,
		})
		fmt.Println(string(b))
		return
	}
	fmt.Printf("Rotated dashboard token.\nNew URL: %s\n", url)
	switch state {
	case dashReloadApplied:
		fmt.Print("Reloaded in place: the running serve now uses the new token; open dashboard tabs need one refresh.\n")
		if detail != "" {
			fmt.Printf("Note: %s.\n", detail)
		}
	case dashReloadNotRunning:
		fmt.Print("No serve is running. The serve uses the new token at its next start;\n" +
			"open dashboard tabs need one refresh then.\n")
	default:
		fmt.Printf("The running serve was not reloaded: %s.\n"+
			"The serve uses the new token at its next start; open dashboard tabs need one refresh then.\n", detail)
	}
}

func dashRunAuthOn(jsonOut bool) error {
	if err := serveDashboardWriteAuthPref(true); err != nil {
		return fmt.Errorf("dashboard: write auth pref: %w", err)
	}
	tf := dashReadTokenFile()
	var token string
	if tf != nil {
		token = tf.Token
	}
	url := dashMakeURL(token)
	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"auth_enabled":     true,
			"url":              url,
			"token":            dashNullableStr(token),
			"restart_required": true,
		})
		fmt.Println(string(b))
		return nil
	}
	reuse := "generated on next `ssg serve`"
	if tf != nil {
		reuse = "reused"
	}
	fmt.Printf("Auth enabled. Token will be %s.\nURL: %s\nRestart `ssg serve` to apply.\n", reuse, url)
	return nil
}

func dashRunAuthOff(jsonOut bool) error {
	if err := serveDashboardWriteAuthPref(false); err != nil {
		return fmt.Errorf("dashboard: write auth pref: %w", err)
	}
	_ = config.RemoveDashboardToken()
	url := dashMakeURL("")
	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"auth_enabled":     false,
			"url":              url,
			"restart_required": true,
		})
		fmt.Println(string(b))
		return nil
	}
	fmt.Print("Auth disabled. The dashboard is now reachable without a token.\n" +
		fmt.Sprintf("URL: %s\n", url) +
		fmt.Sprintf("Bind: %s (loopback only — not exposed on the network).\n", serveDefaultBind) +
		"Restart `ssg serve` to apply.\n" +
		"Re-enable with: ssg dashboard auth on\n")
	return nil
}

func dashNullableStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func dashNullableInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func dashNullableAge(v int64) any {
	if v < 0 {
		return nil
	}
	return v
}

//goperf:ignore GP001 persisted json key order
type serveDashboardAuthPref struct {
	Enabled   bool  `json:"enabled"`
	UpdatedAt int64 `json:"updated_at"`
	Present   bool  `json:"-"`
}

func serveDashboardAuthPrefPath() string { return config.Path("dashboard-auth.json") }

func serveDashboardReadAuthPref() serveDashboardAuthPref {
	raw, err := os.ReadFile(serveDashboardAuthPrefPath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return serveDashboardAuthPref{Enabled: false, UpdatedAt: 0, Present: false}
		}
		return serveDashboardAuthPref{Enabled: true, UpdatedAt: 0, Present: true}
	}
	var parsed struct {
		Enabled   *bool `json:"enabled"`
		UpdatedAt int64 `json:"updated_at"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &parsed) == nil && parsed.Enabled != nil {
		return serveDashboardAuthPref{Enabled: *parsed.Enabled, UpdatedAt: parsed.UpdatedAt, Present: true}
	}
	return serveDashboardAuthPref{Enabled: true, UpdatedAt: 0, Present: true}
}

func serveDashboardWriteAuthPref(enabled bool) error {
	payload, _ := json.Marshal(serveDashboardAuthPref{Enabled: enabled, UpdatedAt: time.Now().UnixMilli()})
	if err := os.MkdirAll(filepath.Dir(serveDashboardAuthPrefPath()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(serveDashboardAuthPrefPath(), payload, 0o600)
}

func newWatchCmd() *cobra.Command {
	var (
		jsonOut    bool
		alert      bool
		intervalMs int
	)
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Live daemon health monitor (TUI · --json stream · --alert)",
		Long: "HFT-grade daemon health monitor. Connects to the daemon Unix socket and tails the\n" +
			"audit_log for live eval events.\n\n" +
			"  ssg watch           live ANSI TUI (refresh every 1s)\n" +
			"  ssg watch --json    structured JSON stream (one object per tick)\n" +
			"  ssg watch --alert   errors/blocks only (quiet mode for scripts)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return watchRun(jsonOut, alert, intervalMs)
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&jsonOut, "json", "j", false, "structured JSON stream")
	f.BoolVar(&alert, "alert", false, "blocks/errors only")
	f.IntVar(&intervalMs, "interval", 1000, "poll interval in milliseconds")
	return cmd
}

type watchAuditRow struct {
	ID         int64   `json:"id"`
	Tool       string  `json:"tool"`
	Input      *string `json:"input"`
	Decision   string  `json:"decision"`
	RuleID     *string `json:"rule_id"`
	Timestamp  int64   `json:"timestamp"`
	DurationNS int64   `json:"duration_ns"`
}

type watchMetrics struct {
	UptimeMS         int64 `json:"uptime_ms"`
	StartedAt        int64 `json:"started_at"`
	LastEvalAt       int64 `json:"last_eval_at"`
	LastRuleReloadAt int64 `json:"last_rule_reload_at"`

	EvalsTotal int64 `json:"evals_total"`
	Decisions  struct {
		Allow  int64 `json:"allow"`
		Block  int64 `json:"block"`
		Log    int64 `json:"log"`
		Ask    int64 `json:"ask"`
		Force  int64 `json:"force"`
		Shadow int64 `json:"shadow"`
	} `json:"decisions"`

	Engine struct {
		NativeEvals int64 `json:"native_evals"`
		TSEvals     int64 `json:"ts_evals"`
		NativePct   int64 `json:"native_pct"`
	} `json:"engine"`

	Latency struct {
		Samples int64 `json:"samples"`
		P50NS   int64 `json:"p50_ns"`
		P95NS   int64 `json:"p95_ns"`
		P99NS   int64 `json:"p99_ns"`
		MaxNS   int64 `json:"max_ns"`
	} `json:"latency"`

	MemoryRSSMB float64 `json:"memory_rss_mb"`
	CPUPct      float64 `json:"cpu_pct"`
	PID         int64   `json:"pid"`
	SSGVersion  string  `json:"ssg_version"`

	raw json.RawMessage
}

type watchState struct {
	metrics      *watchMetrics
	recentRows   []watchAuditRow
	maxID        int64
	restartCount int
	daemonNote   string
}

var watchStopCh chan struct{}

func watchRun(jsonMode, alertMode bool, intervalMsFlag int) error {
	intervalMs := intervalMsFlag
	if intervalMs < 500 {
		intervalMs = 500
	}
	interval := time.Duration(intervalMs) * time.Millisecond

	state := &watchState{
		metrics:    nil,
		recentRows: nil,
		maxID:      watchGetMaxAuditID(),
	}

	if !jsonMode && !alertMode {
		fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[H")
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	stopCh := watchStopCh

	loop := &watchLoop{state: state, jsonMode: jsonMode, alertMode: alertMode, prevWasUp: serveDaemonAlive()}

	loop.tick()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-sigCh:
			watchLeaveScreen(jsonMode, alertMode)
			osExit(0)
			return nil
		case <-stopCh:
			watchLeaveScreen(jsonMode, alertMode)
			osExit(0)
			return nil
		case <-ticker.C:
			loop.tick()
		}
	}
}

type watchLoop struct {
	state     *watchState
	jsonMode  bool
	alertMode bool
	prevWasUp bool
}

func (w *watchLoop) tick() {
	state := w.state
	metrics, note := watchQueryDaemonMetricsWhy()
	isUp := metrics != nil

	if !w.prevWasUp && isUp {
		state.restartCount++
	}
	wasPrevUp := w.prevWasUp
	w.prevWasUp = isUp

	newRows := watchGetRecentAuditRows(state.maxID, 50)
	watchMergeRows(state, newRows)

	state.metrics = metrics
	state.daemonNote = note

	switch {
	case w.jsonMode:
		watchEmitJSONNote(metrics, newRows, note)
	case w.alertMode:
		watchEmitAlertsNote(metrics, newRows, wasPrevUp, note)
	default:
		watchRenderTUI(state)
	}
}

func watchMergeRows(state *watchState, newRows []watchAuditRow) {
	if len(newRows) == 0 {
		return
	}
	for _, r := range newRows {
		if r.ID > state.maxID {
			state.maxID = r.ID
		}
	}
	combined := append(append([]watchAuditRow{}, newRows...), state.recentRows...)
	if len(combined) > 20 {
		combined = combined[:20]
	}
	state.recentRows = combined
}

func watchLeaveScreen(jsonMode, alertMode bool) {
	if !jsonMode && !alertMode {
		fmt.Fprint(os.Stdout, "\x1b[?1049l")
	}
}

func watchQueryDaemonMetrics() *watchMetrics {
	m, _ := watchQueryDaemonMetricsWhy()
	return m
}

func watchQueryDaemonMetricsWhy() (*watchMetrics, string) {
	sock := config.ResolveDaemonSocket()
	conn, err := serveDialDaemon(sock, 800*time.Millisecond)
	if err != nil {
		if why := dialUnclearReason(sock, err); why != "" {
			return nil, fmt.Sprintf("%s: %s", sock, why)
		}
		return nil, ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(800 * time.Millisecond))
	if _, err := conn.Write([]byte(`{"__cmd":"metrics"}` + "\n")); err != nil {
		return nil, ""
	}
	const maxResponseBytes = 64 * 1024
	r := bufio.NewReader(conn)
	line, err := r.ReadBytes('\n')
	if (err != nil && len(line) == 0) || len(line) > maxResponseBytes {
		return nil, ""
	}
	var m watchMetrics
	if json.Unmarshal(line, &m) != nil {
		return nil, ""
	}
	m.raw = json.RawMessage(append([]byte(nil), strings.TrimSpace(string(line))...))
	return &m, ""
}

func watchGetMaxAuditID() int64 {
	var maxID int64
	watchWithAuditDB(func(sqlDB *sql.DB) {
		row := sqlDB.QueryRow(`SELECT COALESCE(MAX(rowid), 0) FROM audit_log`)
		_ = row.Scan(&maxID)
	})
	return maxID
}

func watchGetRecentAuditRows(afterID int64, limit int) []watchAuditRow {
	var out []watchAuditRow
	watchWithAuditDB(func(sqlDB *sql.DB) {
		rows, err := sqlDB.Query(
			`SELECT rowid, tool, input, decision, rule_id, timestamp,
			        COALESCE(duration_ns, 0) AS duration_ns
			 FROM audit_log
			 WHERE rowid > ?
			 ORDER BY rowid DESC
			 LIMIT ?`, afterID, limit)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				row    watchAuditRow
				input  sql.NullString
				ruleID sql.NullString
			)
			if err := rows.Scan(&row.ID, &row.Tool, &input, &row.Decision, &ruleID, &row.Timestamp, &row.DurationNS); err != nil {
				continue
			}
			if input.Valid {
				v := input.String
				row.Input = &v
			}
			if ruleID.Valid {
				v := ruleID.String
				row.RuleID = &v
			}
			out = append(out, row)
		}
	})
	return out
}

func watchWithAuditDB(fn func(*sql.DB)) {
	database, err := db.Open(config.DBPath())
	if err != nil {
		return
	}
	defer database.Close()
	fn(database.SQLDB())
}

func watchEmitJSON(metrics *watchMetrics, newRows []watchAuditRow) {
	watchEmitJSONNote(metrics, newRows, "")
}

func watchEmitJSONNote(metrics *watchMetrics, newRows []watchAuditRow, note string) {
	if newRows == nil {
		newRows = []watchAuditRow{}
	}
	var metricsField any
	if metrics != nil && len(metrics.raw) > 0 {
		metricsField = metrics.raw
	} else {
		metricsField = nil
	}
	out := map[string]any{
		"ts":         time.Now().UnixMilli(),
		"daemon_up":  metrics != nil,
		"metrics":    metricsField,
		"new_events": newRows,
	}
	if note != "" {
		out["daemon_note"] = "not reachable, not shown to be the daemon of this user: " + note
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))
}

func watchEmitAlerts(metrics *watchMetrics, newRows []watchAuditRow, prevWasUp bool) {
	watchEmitAlertsNote(metrics, newRows, prevWasUp, "")
}

func watchEmitAlertsNote(metrics *watchMetrics, newRows []watchAuditRow, prevWasUp bool, note string) {
	if metrics == nil && prevWasUp {
		if note != "" {
			fmt.Fprintf(os.Stderr, "[ssg-watch] ALERT daemon NOT REACHABLE (not shown to be the daemon of this user: %s) — %s\n", note, watchISOTime(time.Now()))
		} else {
			fmt.Fprintf(os.Stderr, "[ssg-watch] ALERT daemon DOWN — %s\n", watchISOTime(time.Now()))
		}
	}
	for _, row := range newRows {
		if row.Decision == "block" || row.Decision == "force" {
			fmt.Printf("[ssg-watch] %s %s @ %s (%s)\n",
				strings.ToUpper(row.Decision), row.Tool,
				watchISOTime(time.UnixMilli(row.Timestamp)),
				watchFmtNs(row.DurationNS))
		}
	}
}

const (
	watchReset   = "\x1b[0m"
	watchBold    = "\x1b[1m"
	watchDim     = "\x1b[2m"
	watchGreen   = "\x1b[32m"
	watchRed     = "\x1b[31m"
	watchYellow  = "\x1b[33m"
	watchCyan    = "\x1b[36m"
	watchMagenta = "\x1b[35m"
	watchWhite   = "\x1b[37m"
)

func watchRenderTUI(state *watchState) {
	var lines []string
	m := state.metrics

	lines = append(lines, fmt.Sprintf("%sSSG Daemon Monitor%s %sv%s%s  %s%s%s",
		watchBold, watchReset, watchDim, Version, watchReset, watchDim, watchFmtTime(time.Now()), watchReset))
	lines = append(lines, strings.Repeat("─", 62))

	lines = append(lines, watchTUIDaemonLinesNote(m, state.daemonNote)...)

	if state.restartCount > 0 {
		lines = append(lines, fmt.Sprintf("%sRestarts:  %d detected this session%s",
			watchYellow, state.restartCount, watchReset))
	}

	lines = append(lines, strings.Repeat("─", 62))
	lines = append(lines, fmt.Sprintf("%s%sLive tail%s  %s(newest first)%s",
		watchBold, watchWhite, watchReset, watchDim, watchReset))

	lines = append(lines, watchTUIEventLines(state.recentRows)...)

	lines = append(lines, strings.Repeat("─", 62))
	lines = append(lines, fmt.Sprintf("%sCtrl+C to exit · --json for machine output · --alert for errors only%s",
		watchDim, watchReset))

	fmt.Fprint(os.Stdout, "\x1b[H\x1b[J")
	fmt.Fprint(os.Stdout, strings.Join(lines, "\n")+"\n")
}

func watchTUIDaemonLines(m *watchMetrics) []string {
	return watchTUIDaemonLinesNote(m, "")
}

func watchTUIDaemonLinesNote(m *watchMetrics, note string) []string {
	var lines []string
	if m == nil && note != "" {
		lines = append(lines, fmt.Sprintf("%s%sDaemon:%s    %sNOT REACHABLE%s — not shown to be the daemon of this user",
			watchYellow, watchBold, watchReset, watchYellow, watchReset))
		lines = append(lines, fmt.Sprintf("%s           %s%s", watchDim, note, watchReset))
		lines = append(lines, fmt.Sprintf("%s           Do not start a second daemon; run: ssg daemon --status%s", watchDim, watchReset))
		return lines
	}
	if m == nil {
		lines = append(lines, fmt.Sprintf("%s%sDaemon:%s    %sDOWN%s — socket not found",
			watchRed, watchBold, watchReset, watchRed, watchReset))
		if pid := readDaemonPID(); pid > 0 {
			lines = append(lines, fmt.Sprintf("%s           PID file: %d (stale?)%s", watchDim, pid, watchReset))
		}
		lines = append(lines, fmt.Sprintf("%s           Run: ssg daemon   to start%s", watchDim, watchReset))
		return lines
	}
	lines = append(lines, fmt.Sprintf("%s%sDaemon:%s    %sUP%s  PID %s%d%s · uptime %s%s%s · mem %gMB",
		watchGreen, watchBold, watchReset, watchGreen, watchReset,
		watchBold, m.PID, watchReset,
		watchBold, watchFmtUptime(m.UptimeMS), watchReset,
		m.MemoryRSSMB))

	lines = append(lines, fmt.Sprintf("Evals:     %s%d%s total · %s%d allow%s · %s%d block%s · %s%d force%s · %s%d log%s",
		watchBold, m.EvalsTotal, watchReset,
		watchGreen, m.Decisions.Allow, watchReset,
		watchRed, m.Decisions.Block, watchReset,
		watchMagenta, m.Decisions.Force, watchReset,
		watchYellow, m.Decisions.Log, watchReset))

	lines = append(lines, fmt.Sprintf("Latency:   p50=%s%s%s · p95=%s · p99=%s · max=%s  %s[%d%% native]%s",
		watchBold, watchFmtNs(m.Latency.P50NS), watchReset,
		watchFmtNs(m.Latency.P95NS),
		watchFmtNs(m.Latency.P99NS),
		watchFmtNs(m.Latency.MaxNS),
		watchDim, m.Engine.NativePct, watchReset))

	lastEval := "never"
	if m.LastEvalAt > 0 {
		secsAgo := int64((float64(time.Now().UnixMilli()-m.LastEvalAt) / 1000) + 0.5)
		lastEval = fmt.Sprintf("%ds ago", secsAgo)
	}
	lines = append(lines, fmt.Sprintf("Engine:    %d native · %d TS · last eval %s",
		m.Engine.NativeEvals, m.Engine.TSEvals, lastEval))
	return lines
}

func watchTUIEventLines(rows []watchAuditRow) []string {
	if len(rows) == 0 {
		return []string{fmt.Sprintf("%s  No events yet%s", watchDim, watchReset)}
	}
	var lines []string
	for _, row := range rows {
		if row.Tool == "__daemon" {
			detail := watchDaemonRowDetail(row)
			lines = append(lines, fmt.Sprintf("  %s%s%s  %s⚙ daemon %s%s%s",
				watchDim, watchFmtTime(time.UnixMilli(row.Timestamp)), watchReset,
				watchCyan, row.Decision, detail, watchReset))
		} else {
			lines = append(lines, fmt.Sprintf("  %s%s%s  %s  %s%s%s  %s%s%s",
				watchDim, watchFmtTime(time.UnixMilli(row.Timestamp)), watchReset,
				watchDecisionIcon(row.Decision),
				watchBold, watchPadStr(row.Tool, 10), watchReset,
				watchDim, watchFmtNs(row.DurationNS), watchReset))
		}
	}
	return lines
}

func watchDaemonRowDetail(row watchAuditRow) string {
	detail := ""
	if row.Input != nil {
		var parsed struct {
			Detail string `json:"detail"`
		}
		if json.Unmarshal([]byte(*row.Input), &parsed) == nil && parsed.Detail != "" {
			detail = " (" + parsed.Detail + ")"
		}
	}
	return detail
}

func watchFmtNs(ns int64) string {
	switch {
	case ns == 0:
		return "—"
	case ns < 1_000:
		return fmt.Sprintf("%dns", ns)
	case ns < 1_000_000:
		return fmt.Sprintf("%.1fµs", float64(ns)/1_000)
	default:
		return fmt.Sprintf("%.1fms", float64(ns)/1_000_000)
	}
}

func watchFmtUptime(ms int64) string {
	s := ms / 1000
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	m := s / 60
	if m < 60 {
		return fmt.Sprintf("%dm %ds", m, s%60)
	}
	h := m / 60
	return fmt.Sprintf("%dh %dm", h, m%60)
}

func watchFmtTime(t time.Time) string {
	return t.Format("15:04:05")
}

func watchISOTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func watchDecisionIcon(decision string) string {
	switch decision {
	case "allow":
		return watchGreen + "✓ allow" + watchReset
	case "block":
		return watchRed + "✗ block" + watchReset
	case "force":
		return watchMagenta + "→ force" + watchReset
	case "log":
		return watchYellow + "· log  " + watchReset
	case "ask":
		return watchCyan + "? ask  " + watchReset
	default:
		return watchDim + "· " + watchPadEnd(decision, 5) + watchReset
	}
}

func watchPadStr(s string, width int) string {
	if len(s) >= width {
		return s[:width]
	}
	return s + strings.Repeat(" ", width-len(s))
}

func watchPadEnd(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}

type serveBrowserResult struct {
	opened bool
	reason string
}

func serveOpenBrowser(url string) serveBrowserResult {
	if reason := serveBrowserSkipReason(); reason != "" {
		return serveBrowserResult{opened: false, reason: reason}
	}

	name, args := serveBrowserOpener(url)

	if _, err := lookPath(name); err != nil {
		return serveBrowserResult{opened: false, reason: name + " not found"}
	}
	cmd := exec.Command(name, args...)
	winhide.Hide(cmd)
	if err := browserStart(cmd); err != nil {
		return serveBrowserResult{opened: false, reason: err.Error()}
	}
	go func() { _ = cmd.Wait() }()
	return serveBrowserResult{opened: true}
}

func serveBrowserSkipReason() string {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return "remote session (SSH)"
	}
	if os.Getenv("SSG_NO_BROWSER") == "1" {
		return "SSG_NO_BROWSER=1"
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return "no display"
	}
	return ""
}

func serveBrowserOpener(url string) (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		return "open", []string{url}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", url}
	default:
		return "xdg-open", []string{url}
	}
}

var browserStart = func(cmd *exec.Cmd) error { return cmd.Start() }

func serveRandomUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("crypto/rand unavailable: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
