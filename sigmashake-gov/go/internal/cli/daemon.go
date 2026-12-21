package cli

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/daemon"
	"github.com/sigmashakeinc/ssg-go/internal/errlog"
	"github.com/spf13/cobra"
)

func newDaemonCmd() *cobra.Command {
	var status, stop, handoff, refresh bool
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Run the eval daemon (or --status / --stop a running one)",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return nil
			}
			switch args[0] {
			case "stop":
				return fmt.Errorf("`ssg daemon stop` is not a subcommand — use `ssg daemon --stop`")
			case "restart":
				return fmt.Errorf("`ssg daemon restart` is not a subcommand — run `ssg daemon --stop`, then `ssg daemon`")
			case "start":
				return fmt.Errorf("`ssg daemon start` is not a subcommand — plain `ssg daemon` starts it")
			case "status":
				return fmt.Errorf("`ssg daemon status` is not a subcommand — use `ssg daemon --status`")
			}
			return fmt.Errorf("unknown argument %q — `ssg daemon` takes flags (--status, --stop), not subcommands", args[0])
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			switch {
			case status:
				return daemonStatus()
			case stop:
				return daemonStop()
			case refresh:
				return handoffExit(daemonRefresh())
			default:
				go autostartDaemonSelfHeal()
				startErrlog("daemon-errors.jsonl")
				defer errlog.Close()
				return handoffExit(daemon.Run(daemon.Options{Version: Version, CommitUnix: buildCommitUnixValue(), Handoff: handoff, FleetAutoEnroll: fleetAutoEnrollForDaemon}))
			}
		},
	}
	var nsMarker string
	f := cmd.Flags()
	f.BoolVar(&status, "status", false, "print daemon metrics and exit")
	f.BoolVar(&stop, "stop", false, "signal the running daemon to stop")
	f.BoolVar(&refresh, "refresh", false, "replace the running daemon with this binary without a gap in evals")
	f.StringVar(&nsMarker, "ns", "", "workspace namespace discovery marker (set by `ssg serve`)")
	_ = f.MarkHidden("ns")
	f.BoolVar(&handoff, "handoff", false, "take over the endpoint from a running daemon without a gap (internal)")
	_ = f.MarkHidden("handoff")
	cmd.AddCommand(newDaemonSocketPathCmd())
	return cmd
}

func newDaemonSocketPathCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "socket-path",
		Short: "Print the eval daemon socket path for this workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), config.DaemonSocketPath())
			return err
		},
	}
}

func daemonRefresh() error {
	config.ClaimStartupLockMarker()
	swapped := false
	defer func() {
		if !swapped {
			config.ReleaseHeldStartupLock()
		}
	}()
	sock, foreign := daemonOwnTarget(serveResolveDaemonSocket())
	if foreign {
		return daemonRefreshForeign(sock)
	}
	switch pid, state, why := serveProbeDaemonStateAt(sock, time.Second); {
	case state == serveProbeNoSocket:
		fmt.Println("daemon: not running; nothing to refresh")
		return nil
	case state == serveProbeNotOurs:
		return daemonRefreshNotOursError(fmt.Sprintf("%s: %s", sock, why))
	case state == serveProbeNotDaemon || pid == 0:
		return fmt.Errorf("the socket answers but is not a daemon (%s): %s; run `ssg daemon --stop`, then start the daemon with `ssg daemon`", sock, why)
	}
	if !refreshHandoffSupported() {
		probe := daemonProbeBuild(sock)
		if daemonRunsThisBuild(probe) {
			fmt.Printf("daemon: already runs this build (%s); nothing to refresh\n", probe.version)
			return nil
		}
		return daemonRefreshNoSwapError(probe)
	}
	if self, err := refreshExecutable(); err == nil {
		prev := serveHandoffBin
		serveHandoffBin = func() string { return self }
		defer func() { serveHandoffBin = prev }()
	}
	out := serveHandoffFn()
	swapped = out == handoffSwapped
	return daemonRefreshResult(out)
}

func daemonRefreshForeign(sock string) error {
	if why := daemonOwnSocketUntrusted(); why != "" {
		return daemonRefreshNotOursError(why)
	}
	fmt.Printf("daemon: no daemon of this workspace namespace is running (%s); nothing to refresh\n", daemonForeignDescription(sock))
	return nil
}

func daemonRefreshNotOursError(detail string) error {
	return fmt.Errorf("the daemon socket is not shown to be the daemon of this user (%s); "+
		"nothing was refreshed and no daemon was started. "+
		"Find the process that listens on the socket. If it is a daemon of yours, run `ssg daemon --stop`; "+
		"then start the daemon with `ssg daemon`", detail)
}

var refreshHandoffSupported = daemon.HandoffSupported

var refreshSelfBuildID = daemon.SelfBuildID

var refreshExecutable = os.Executable

var refreshTwinBuildIDs = func() []string {
	exe, err := refreshExecutable()
	if err != nil {
		return nil
	}
	dir := filepath.Dir(exe)
	candidates := []string{
		filepath.Join(dir, "ssg-go.exe"),
		filepath.Join(dir, "ssg-go-console.exe"),
	}
	if bin := config.SSGBinary(); filepath.IsAbs(bin) {
		candidates = append(candidates, bin)
	}
	var ids []string
	seen := map[string]bool{filepath.Clean(exe): true}
	for _, path := range candidates {
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		if id := daemon.HashImageFile(path); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

type buildProbe struct {
	version        string
	buildID        string
	commitUnix     int64
	fieldsDisagree string
}

func daemonRunsThisBuild(p buildProbe) bool {
	if p.version == "" || p.version != Version {
		return false
	}
	if self := refreshSelfBuildID(); self != "" && p.buildID == self {
		return true
	}
	for _, twin := range refreshTwinBuildIDs() {
		if twin != "" && p.buildID == twin {
			return true
		}
	}
	return false
}

func daemonProbeBuild(sock string) buildProbe {
	conn, err := config.DialDaemon(sock, time.Second)
	if err != nil {
		return buildProbe{}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte(`{"__cmd":"metrics"}` + "\n")); err != nil {
		return buildProbe{}
	}
	line, _ := bufio.NewReader(conn).ReadBytes('\n')
	var parsed struct {
		Version    string `json:"version"`
		SSGVersion string `json:"ssg_version"`
		BuildID    string `json:"build_id"`
		CommitUnix int64  `json:"commit_unix"`
	}
	if json.Unmarshal(line, &parsed) != nil {
		return buildProbe{}
	}
	p := buildProbe{
		version:    reconcileVersionFields(parsed.Version, parsed.SSGVersion),
		buildID:    parsed.BuildID,
		commitUnix: parsed.CommitUnix,
	}
	if p.version == "" && parsed.Version != "" && parsed.SSGVersion != "" {
		p.fieldsDisagree = fmt.Sprintf("version %q, ssg_version %q", parsed.Version, parsed.SSGVersion)
	}
	return p
}

func refreshShortID(id string) string {
	if id == "" {
		return "unknown"
	}
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func daemonRefreshNoSwapError(p buildProbe) error {
	own := fmt.Sprintf("this binary: version %s, build_id %s, commit_unix %d",
		Version, refreshShortID(refreshSelfBuildID()), buildCommitUnixValue())
	const next = "run `ssg daemon --stop`, then start the daemon with `ssg daemon`"
	if p.fieldsDisagree != "" {
		return fmt.Errorf("gap-free handoff is not available here and the version fields of the daemon reply disagree (%s), so the build of the daemon is not known; %s; %s", p.fieldsDisagree, own, next)
	}
	if p.version == "" {
		return fmt.Errorf("gap-free handoff is not available here and the daemon did not answer the build probe (version unknown); %s; %s", own, next)
	}
	return fmt.Errorf("gap-free handoff is not available here and the running daemon is not this build (daemon: version %s, build_id %s, commit_unix %d; %s); %s",
		p.version, refreshShortID(p.buildID), p.commitUnix, own, next)
}

func daemonRefreshResult(out handoffOutcome) error {
	switch out {
	case handoffSwapped:
		fmt.Println("daemon: refresh requested")
		return nil
	case handoffNoPredecessor:
		fmt.Println("daemon: no daemon of this workspace namespace was running when the new image started; nothing was refreshed")
		return nil
	case handoffBusy:
		return daemon.ErrHandoffBusy
	case handoffKept:
		return fmt.Errorf("%w (see the daemon log for the reason)", daemon.ErrHandoffKept)
	case handoffAborted:
		return errors.New("the new image could not take over; the running daemon keeps serving (see the daemon log)")
	}
	return errors.New("the new image could not start or ended before it took over; the running daemon may be stopping (see the daemon log)")
}

var daemonExitFn = os.Exit

func handoffExit(err error) error {
	code := 0
	switch {
	case errors.Is(err, daemon.ErrHandoffBusy):
		code = daemon.ExitHandoffBusy
	case errors.Is(err, daemon.ErrHandoffKept):
		code = daemon.ExitHandoffKept
	case errors.Is(err, daemon.ErrHandoffAborted):
		code = daemon.ExitHandoffAborted
	case errors.Is(err, daemon.ErrHandoffNoPredecessor):
		code = daemon.ExitHandoffNoPredecessor
	default:
		return err
	}
	fmt.Fprintln(os.Stderr, "ssg:", err)
	daemonExitFn(code)
	return err
}

func daemonStatus() error {
	sock := config.ResolveDaemonSocket()
	conn, err := config.DialDaemon(sock, 2*time.Second)
	if err != nil {
		return fmt.Errorf("daemon not reachable at %s: %w", sock, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte(`{"__cmd":"metrics"}` + "\n")); err != nil {
		return err
	}
	line, _ := bufio.NewReader(conn).ReadBytes('\n')
	var snap map[string]any
	if json.Unmarshal(line, &snap) == nil {
		b, _ := json.MarshalIndent(snap, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Print(string(line))
	return nil
}

func daemonStop() error {
	err := daemonStopAuthenticated()
	if err == nil {
		return nil
	}
	cleared, recErr := daemon.ClearStaleOwnership(daemonOwnSocket())
	if cleared {
		fmt.Println("daemon endpoint unreachable; cleared an ownership lock left by a dead owner — `ssg daemon` can start again")
		return nil
	}
	if recErr != nil {
		return fmt.Errorf("%w (stale-ownership recovery also failed: %v)", err, recErr)
	}
	return err
}

var daemonStopReplyTimeout = daemon.ShutdownReplyTimeout

func daemonParsePIDMetadata(metaLines []string) (map[string]string, error) {
	metadata := map[string]string{}
	seen := map[string]bool{}
	for _, line := range metaLines {
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" || seen[key] {
			return nil, fmt.Errorf("bad pid file: invalid or duplicate metadata")
		}
		switch key {
		case "workspace", "birth", "nonce", "cwd", "startedMs":
		default:
			return nil, fmt.Errorf("bad pid file: unknown metadata %q", key)
		}
		seen[key] = true
		metadata[key] = value
	}
	return metadata, nil
}

func daemonReadStopIdentity() (pid int, build, nonce string, err error) {
	data, err := os.ReadFile(config.DaemonPIDPath())
	if err != nil {
		return 0, "", "", fmt.Errorf("no daemon pid file: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 3 {
		return 0, "", "", fmt.Errorf("bad pid file: incomplete identity")
	}
	pid, err = strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || pid <= 0 {
		return 0, "", "", fmt.Errorf("bad pid file: invalid pid")
	}
	metadata, err := daemonParsePIDMetadata(lines[3:])
	if err != nil {
		return 0, "", "", err
	}
	nonce = metadata["nonce"]
	if !daemonStopIdentityComplete(metadata, nonce, lines[2]) {
		return 0, "", "", fmt.Errorf("bad pid file: incomplete authenticated identity")
	}
	return pid, strings.TrimSpace(lines[1]), nonce, nil
}

func daemonStopIdentityComplete(metadata map[string]string, nonce, thirdLine string) bool {
	_, nonceErr := hex.DecodeString(nonce)
	if len(nonce) != 64 || nonceErr != nil || metadata["workspace"] != config.WorkspaceHash() ||
		metadata["birth"] == "" || metadata["cwd"] == "" || strings.TrimSpace(thirdLine) == "" {
		return false
	}
	return true
}

func daemonStopAuthenticated() error {
	sock, foreign := daemonOwnTarget(serveResolveDaemonSocket())
	if foreign {
		return daemonForeignStopError(sock)
	}
	pid, build, nonce, err := daemonReadStopIdentity()
	if err != nil {
		return err
	}

	conn, err := config.DialDaemon(sock, 1500*time.Millisecond)
	if err != nil {
		return fmt.Errorf("daemon endpoint unavailable; refusing PID signal: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(daemonStopReplyTimeout))
	request, _ := json.Marshal(map[string]string{"__cmd": "shutdown", "nonce": nonce})
	if _, err := conn.Write(append(request, '\n')); err != nil {
		return fmt.Errorf("authenticated shutdown request: %w", err)
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("authenticated shutdown response: %w", err)
	}
	if !daemonShutdownAccepted(line, nonce, pid) {
		return fmt.Errorf("daemon endpoint rejected authenticated shutdown: daemon pid %d (build %s) did not accept the nonce. "+
			"A daemon of an older build cannot prove its own identity when it runs without --ns (for example under launchd). "+
			"Stop it with its service manager (macOS: launchctl bootout or launchctl kickstart -k; Linux: systemctl --user stop), "+
			"or run: kill %d. Then run: ssg daemon", pid, build, pid)
	}
	fmt.Printf("daemon pid %d acknowledged authenticated shutdown\n", pid)
	return nil
}

func daemonShutdownAccepted(line []byte, nonce string, pid int) bool {
	var response struct {
		OK       bool   `json:"ok"`
		Stopping bool   `json:"stopping"`
		Nonce    string `json:"nonce"`
		PID      int    `json:"pid"`
	}
	if err := json.Unmarshal(line, &response); err != nil || !response.OK || !response.Stopping ||
		response.Nonce != nonce || response.PID != pid {
		return false
	}
	return true
}
