package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/daemon"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/datadir"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/enforce"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/otelexport"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/procscan"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/sampler"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/selflimit"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/server"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/sessions"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/store"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/supervisor"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

type GateReaderFactory func(repoRoot string) daemon.GateReader

var defaultGateFactory GateReaderFactory = func(_ string) daemon.GateReader {
	return &nopGateReader{}
}

var gateFactory = defaultGateFactory

func RegisterGateFactory(f GateReaderFactory) { gateFactory = f }

type nopGateReader struct{}

func (n *nopGateReader) Read() []vmodel.Gate { return nil }

func (n *nopGateReader) Present() bool { return false }

func (n *nopGateReader) Note() string { return "" }

func Execute(args []string) int {
	sub := "daemon"
	rest := args
	if len(args) > 0 {
		switch args[0] {
		case "daemon", "status", "health", "top", "vitals", "enforce",
			"install-service", "uninstall-service", "audit-verify", "restore-drill":
			sub = args[0]
			rest = args[1:]
		}
	}

	switch sub {
	case "daemon":
		return runDaemon(rest)
	case "status", "health":
		return runStatus()
	case "top":
		return runTop()
	case "vitals":
		return runVitals()
	case "enforce":
		return runEnforce(rest)
	case "install-service":
		return runService(rest, false, os.Stdout, os.Stderr, realServiceIO())
	case "uninstall-service":
		return runService(rest, true, os.Stdout, os.Stderr, realServiceIO())
	case "audit-verify":
		return runAuditVerifyCmd(os.Stdout, os.Stderr)
	case "restore-drill":
		return runRestoreDrillCmd(os.Stdout, os.Stderr)
	}
	return 0
}

type daemonOpts struct {
	noUI   bool
	listen string
}

func parseDaemonFlags(args []string, stderr io.Writer) (daemonOpts, bool) {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o daemonOpts
	fs.BoolVar(&o.noUI, "no-ui", false, "serve only /healthz and the JSON and SSE API; every UI route answers 404")
	fs.StringVar(&o.listen, "listen", "", "exact loopback address to bind, for example 127.0.0.1:7914 (no port scan)")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return daemonOpts{}, false
	}
	return o, true
}

func checkDaemonOpts(o daemonOpts, stderr io.Writer) bool {
	if o.listen == "" {
		return true
	}
	if _, err := server.ParseListenAddr(o.listen); err != nil {
		fmt.Fprintf(stderr, "vitals: %v\n", err)
		return false
	}
	return true
}

func runDaemonArgs(ctx context.Context, dd string, args []string, _, stderr io.Writer) int {
	o, ok := parseDaemonFlags(args, stderr)
	if !ok || !checkDaemonOpts(o, stderr) {
		return 2
	}
	return runDaemonWith(ctx, dd, o)
}

func runDaemon(args []string) int {
	opts, ok := parseDaemonFlags(args, os.Stderr)
	if !ok || !checkDaemonOpts(opts, os.Stderr) {
		return 2
	}
	selflimit.Apply()

	if p := os.Getenv(logFileEnv); p != "" {
		capOversizeFile(p+".stderr", defaultLogMaxBytes)
		if rl, err := newRotatingLog(p, defaultLogMaxBytes, defaultLogKeep); err != nil {
			fmt.Fprintf(os.Stderr, "vitals: log file %s: %v (keeping stderr)\n", p, err)
		} else {
			log.SetOutput(rl)
			defer rl.Close()
		}
	}

	dd, err := datadir.Resolve()
	if err != nil {
		fmt.Fprintf(os.Stderr, "vitals: datadir: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return runDaemonWith(ctx, dd, opts)
}

func runDaemonIn(ctx context.Context, dd string) int {
	return runDaemonWith(ctx, dd, daemonOpts{})
}

func RunDaemonContext(ctx context.Context, args []string, stderr io.Writer) int {
	o, ok := parseDaemonFlags(args, stderr)
	if !ok || !checkDaemonOpts(o, stderr) {
		return 2
	}
	dd, err := datadir.Resolve()
	if err != nil {
		fmt.Fprintf(stderr, "vitals: datadir: %v\n", err)
		return 1
	}
	return runDaemonWith(ctx, dd, o)
}

func runDaemonWith(ctx context.Context, dd string, opts daemonOpts) int {
	smp := sampler.New()
	scn := procscan.New()
	fnd := sessions.New()

	st, err := store.Open(filepath.Join(dd, "telemetry.jsonl"), 20000, 120)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vitals: store: %v\n", err)
		return 1
	}
	defer st.Close()

	gr := gateFactory("")

	sup := supervisor.New(supervisor.Opts{})
	d := daemon.New(daemon.Config{}, smp, scn, fnd, gr, st, sup)

	enc := enforce.New(dd)
	d.SetEnforcer(enc)

	otel := otelexport.NewFromEnv(daemon.Version)
	otel.Start()
	defer otel.Close()
	d.SetOtelExporter(otel)

	srv := server.New(d, dd)
	srv.SetNoUI(opts.noUI)
	if opts.listen != "" {
		if err := srv.SetListenAddr(opts.listen); err != nil {
			fmt.Fprintf(os.Stderr, "vitals: %v\n", err)
			return 2
		}
	}

	sseChild := supervisor.Child{
		Name: "sse-heartbeat",
		Run: func(ctx context.Context) error {
			<-ctx.Done()
			return nil
		},
	}
	daemonChild := supervisor.Child{
		Name: "daemon",
		Run:  d.Run,
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	serverErr := make(chan error, 1)
	go func() {
		err := srv.Listen()
		serverErr <- err
		if err != nil {
			cancel()
		}
	}()

	sup.Run(ctx, daemonChild, sseChild)

	_ = srv.Close()

	if err := <-serverErr; err != nil {
		fmt.Fprintf(os.Stderr, "vitals: server: %v\n", err)
		return 1
	}
	return 0
}

func runStatus() int {
	h, err := getJSON[vmodel.Health]("/api/health")
	if err != nil {
		fmt.Fprintf(os.Stderr, "vitals status: %v\n", err)
		return 1
	}
	fmt.Printf("status:   %s\n", h.Status)
	fmt.Printf("uptime:   %.0fs\n", h.Uptime)
	fmt.Printf("ticks_ok: %d  ticks_err: %d\n", h.TicksOK, h.TicksErr)
	fmt.Printf("rss:      %d MiB\n", h.SelfRSSMB)
	return 0
}

func runVitals() int {
	host, err := getJSON[vmodel.Host]("/api/vitals")
	if err != nil {
		fmt.Fprintf(os.Stderr, "vitals vitals: %v\n", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(host)
	return 0
}

func runTop() int {
	sessions, err := getJSON[[]vmodel.Session]("/api/sessions")
	if err != nil {
		fmt.Fprintf(os.Stderr, "vitals top: %v\n", err)
		return 1
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].Risk.Score > sessions[j].Risk.Score
	})

	fmt.Printf("%-20s %-8s %-6s %-6s %-8s %s\n",
		"SESSION", "BAND", "SCORE", "CPU%", "RSS_MB", "REASONS")
	fmt.Println(strings.Repeat("-", 80))
	for _, s := range sessions {
		reasons := strings.Join(s.Risk.Reasons, "; ")
		if len(reasons) > 50 {
			reasons = reasons[:47] + "..."
		}
		fmt.Printf("%-20s %-8s %-6d %-6.1f %-8d %s\n",
			truncate(s.SessionID, 20),
			s.Risk.Band,
			s.Risk.Score,
			s.CPUPct,
			s.RSSMB,
			reasons,
		)
	}
	return 0
}

func runEnforce(args []string) int {
	dd, err := datadir.Resolve()
	if err != nil {
		fmt.Fprintf(os.Stderr, "vitals enforce: datadir: %v\n", err)
		return 1
	}
	e := enforce.New(dd)

	if len(args) == 0 || args[0] == "--status" {
		on, dryRun := e.Posture()
		fmt.Printf("enforce: on=%v dry_run=%v\n", on, dryRun)
		return 0
	}

	switch args[0] {
	case "--on":
		if err := e.SetPosture(true, false); err != nil {
			fmt.Fprintf(os.Stderr, "vitals enforce: %v\n", err)
			return 1
		}
		fmt.Println("enforce: armed (live mode)")
	case "--off":
		if err := e.SetPosture(false, false); err != nil {
			fmt.Fprintf(os.Stderr, "vitals enforce: %v\n", err)
			return 1
		}
		fmt.Println("enforce: off")
	case "--dry-run":
		if err := e.SetPosture(true, true); err != nil {
			fmt.Fprintf(os.Stderr, "vitals enforce: %v\n", err)
			return 1
		}
		fmt.Println("enforce: armed (dry-run mode)")
	default:
		fmt.Fprintf(os.Stderr, "usage: vitals enforce [--on|--off|--dry-run|--status]\n")
		return 1
	}
	return 0
}

var baseURLOverride string

func baseURL() (string, error) {
	if baseURLOverride != "" {
		return baseURLOverride, nil
	}
	dd, err := datadir.Resolve()
	if err != nil {
		return "", err
	}
	portBytes, err := os.ReadFile(filepath.Join(dd, "vitals.port"))
	if err != nil {
		return "", fmt.Errorf("daemon not running (no port file): %w", err)
	}
	port := strings.TrimSpace(string(portBytes))
	if _, err := strconv.Atoi(port); err != nil {
		return "", fmt.Errorf("invalid port in port file: %q", port)
	}
	return "http://127.0.0.1:" + port, nil
}

func getJSON[T any](path string) (T, error) {
	var zero T
	base, err := baseURL()
	if err != nil {
		return zero, err
	}
	resp, err := http.Get(base + path)
	if err != nil {
		return zero, fmt.Errorf("GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return zero, fmt.Errorf("read %s: %w", path, err)
	}
	if resp.StatusCode != 200 {
		return zero, fmt.Errorf("GET %s: status %d: %s", path, resp.StatusCode, body)
	}
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		return zero, fmt.Errorf("decode %s: %w", path, err)
	}
	return out, nil
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-1] + "…"
}
