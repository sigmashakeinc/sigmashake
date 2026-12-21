package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"sigmashake-openrig/internal/api"
	"sigmashake-openrig/internal/brief"
	"sigmashake-openrig/internal/clients"
	"sigmashake-openrig/internal/datadir"
	"sigmashake-openrig/internal/seat"
	"sigmashake-openrig/internal/spec"
	"sigmashake-openrig/internal/store"
)

const defaultAddr = "127.0.0.1:7957"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := execute(ctx, os.Args[1:], os.Getenv, os.Stderr)
	stop()
	os.Exit(code)
}

type options struct {
	defaultCwd  string
	logFile     string
	seatTmpRoot string
	noUI        bool
}

func parseFlags(args []string, out io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("openrigd", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&o.defaultCwd, "default-cwd", "", "absolute `dir` for a seat that has no cwd (default: the working directory)")
	fs.StringVar(&o.logFile, "log-file", "", "absolute `path` of a log file to append to (default: stderr)")
	fs.StringVar(&o.seatTmpRoot, "seat-tmp-root", "", "absolute `dir` that holds the TMPDIR of each worktree seat; ssg serve must see it, so it is not under a private /tmp (default: env OPENRIG_SEAT_TMP_ROOT, then a seats directory inside a tmp directory of your home on Linux)")
	fs.BoolVar(&o.noUI, "no-ui", false, "serve no page of its own, only /healthz and /api/*; needs a loopback IP address")
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() > 0 {
		err := fmt.Errorf("unexpected argument %q", fs.Arg(0))
		fmt.Fprintln(out, "openrigd:", err)
		return options{}, err
	}
	return o, nil
}

const maxLogBytes = 5 << 20

func openLogFile(path string) (*os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("--log-file %q must be an absolute path", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	var rotateErr error
	if info, err := os.Stat(path); err == nil && info.Size() > maxLogBytes {
		rotateErr = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if rotateErr != nil {
		fmt.Fprintf(f, "%s openrigd: log rotation skipped, the log keeps growing: %v\n", time.Now().Format("2006/01/02 15:04:05"), rotateErr)
	}
	return f, nil
}

func resolveDefaultCwd(flagValue string) (string, error) {
	if flagValue == "" {
		cwd, _ := os.Getwd()
		return cwd, nil
	}
	if !filepath.IsAbs(flagValue) {
		return "", fmt.Errorf("--default-cwd %q must be an absolute path", flagValue)
	}
	if info, err := os.Stat(flagValue); err != nil || !info.IsDir() {
		return "", fmt.Errorf("--default-cwd %q is not an existing directory", flagValue)
	}
	return filepath.Clean(flagValue), nil
}

func resolveSeatTmpRoot(flagValue string, env func(string) string) (string, error) {
	name, v := "--seat-tmp-root", flagValue
	if v == "" {
		name, v = "OPENRIG_SEAT_TMP_ROOT", env("OPENRIG_SEAT_TMP_ROOT")
	}
	if v == "" {
		return "", nil
	}
	if !filepath.IsAbs(v) {
		return "", fmt.Errorf("%s %q must be an absolute path", name, v)
	}
	return filepath.Clean(v), nil
}

var setCrashOutput = func(f *os.File) error {
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

func newHTTPServer(h http.Handler, logger *log.Logger) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, ErrorLog: logger}
}

const startupMarkerName = "openrigd-startup-error.txt"

func logFallback(env func(string) string, stderr io.Writer, primary error) (*os.File, error) {
	fmt.Fprintln(stderr, "openrigd:", primary)
	dir := env("OPENRIG_HOME")
	if dir == "" {
		sigDir, err := datadir.Dir(env)
		if err != nil {
			return nil, writeStartupMarker(stderr, primary, err)
		}
		dir = filepath.Join(sigDir, "openrig")
	}
	f, err := openLogFile(filepath.Join(dir, "logs", "openrigd-fallback.log"))
	if err != nil {
		return nil, writeStartupMarker(stderr, primary, err)
	}
	fmt.Fprintf(f, "%s openrigd: --log-file failed, this fallback log is in use: %v\n", time.Now().Format("2006/01/02 15:04:05"), primary)
	return f, nil
}

func writeStartupMarker(stderr io.Writer, primary, fallback error) error {
	text := fmt.Sprintf("%s openrigd could not start its log.\n--log-file: %v\nfallback log: %v\n", time.Now().Format("2006/01/02 15:04:05"), primary, fallback)
	path := filepath.Join(os.TempDir(), startupMarkerName)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		fmt.Fprintln(stderr, "openrigd: marker file not written:", err)
	}
	fmt.Fprintln(stderr, "openrigd:", fallback)
	return fallback
}

func execute(ctx context.Context, args []string, env func(string) string, stderr io.Writer) int {
	opts, err := parseFlags(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	logw := stderr
	if opts.logFile != "" {
		f, err := openLogFile(opts.logFile)
		if err != nil {
			if f, err = logFallback(env, stderr, err); err != nil {
				return 1
			}
		}
		defer f.Close()
		logw = f
		if err := setCrashOutput(f); err != nil {
			fmt.Fprintln(f, "openrigd: crash output not set:", err)
		}
		defer func() { _ = setCrashOutput(nil) }()
	}
	if err := run(ctx, env, logw, nil, opts); err != nil {
		fmt.Fprintln(logw, "openrigd:", err)
		return 1
	}
	return 0
}

type config struct {
	sigDir, dir, addr, cwd                string
	seatTmpRoot                           string
	ssgTokenFile, meshTokenFile           string
	ssg, mbox, board, mesh, cicd, agentOS string
	agentOSRepo                           string
	maxSeats, maxTotal, keepDays          int
}

func envGetter(env func(string) string) func(key, def string) string {
	return func(key, def string) string {
		if v := env(key); v != "" {
			return v
		}
		return def
	}
}

func loadConfig(env func(string) string, opts options) (config, error) {
	var c config
	var err error
	if c.sigDir, err = datadir.Dir(env); err != nil {
		return c, err
	}
	if c.cwd, err = resolveDefaultCwd(opts.defaultCwd); err != nil {
		return c, err
	}
	if c.seatTmpRoot, err = resolveSeatTmpRoot(opts.seatTmpRoot, env); err != nil {
		return c, err
	}
	get := envGetter(env)
	c.addr = get("OPENRIG_ADDR", defaultAddr)
	if opts.noUI {
		if err = api.CheckLoopbackIPAddr(c.addr); err != nil {
			return c, fmt.Errorf("--no-ui: %w", err)
		}
	}
	if err = api.CheckLoopbackAddr(c.addr); err != nil {
		return c, err
	}
	if err = c.readPeers(get); err != nil {
		return c, err
	}
	if err = c.readLimits(env); err != nil {
		return c, err
	}
	c.dir = get("OPENRIG_HOME", filepath.Join(c.sigDir, "openrig"))
	c.ssgTokenFile = get("OPENRIG_SSG_TOKEN_FILE", filepath.Join(c.sigDir, "dashboard.token"))
	c.meshTokenFile = get("OPENRIG_MESH_TOKEN_FILE", filepath.Join(c.sigDir, "mesh-planner.token"))
	return c, nil
}

func (c *config) readPeers(get func(key, def string) string) error {
	c.ssg = get("OPENRIG_SSG_URL", seat.DefaultBase)
	c.mbox = get("OPENRIG_MAILBOX_URL", clients.DefaultMailboxBase)
	c.board = get("OPENRIG_BOARD_URL", clients.DefaultBoardBase)
	c.mesh = get("OPENRIG_MESH_URL", clients.DefaultMeshBase)
	c.cicd = get("OPENRIG_CICD_URL", clients.DefaultCICDBase)
	c.agentOS = get("OPENRIG_AGENTOS_URL", brief.DefaultAgentOSBase)
	for _, u := range []string{c.ssg, c.mbox, c.board, c.mesh, c.cicd, c.agentOS} {
		if err := api.CheckLoopbackURL(u); err != nil {
			return err
		}
	}
	c.agentOSRepo = get("OPENRIG_AGENTOS_REPO", brief.DefaultAgentOSRepo)
	if !brief.RepoIDShape.MatchString(c.agentOSRepo) {
		return errors.New("OPENRIG_AGENTOS_REPO is not an Agent OS repo id")
	}
	return nil
}

func (c *config) readLimits(env func(string) string) error {
	var err error
	if c.maxSeats, err = positive(env, "OPENRIG_MAX_SEATS", spec.DefaultMaxSeats); err != nil {
		return err
	}
	if c.maxTotal, err = positive(env, "OPENRIG_MAX_TOTAL_SEATS", api.DefaultMaxTotalSeats); err != nil {
		return err
	}
	c.keepDays, err = nonNegative(env, "OPENRIG_KEEP_DAYS", defaultKeepDays, maxKeepDays)
	return err
}

func openStore(c config, logger *log.Logger) (*store.Store, string, error) {
	st, err := store.Open(c.dir)
	if err != nil {
		return nil, "", err
	}
	store.Harden(c.dir, logger.Printf)
	token, err := store.Token(c.dir)
	if err != nil {
		return nil, "", err
	}
	st.Logf = logger.Printf
	if n, path, err := st.Prune(time.Duration(c.keepDays) * 24 * time.Hour); err != nil {
		logger.Printf("prune of old rigs failed, all rigs kept: %v", err)
	} else if n > 0 {
		logger.Printf("pruned %d down rigs older than %d days, archive %s", n, c.keepDays, path)
	}
	return st, token, nil
}

func homeDir(env func(string) string, logger *log.Logger) string {
	home, err := datadir.Home(env)
	if err != nil {
		logger.Printf("home directory unknown, mailbox key file not found: %v", err)
		return ""
	}
	return home
}

func newServer(c config, env func(string) string, home string, st *store.Store, token string, logger *log.Logger) *api.Server {
	agentOS := brief.NewAgentOS(c.agentOS)
	agentOS.Repo = c.agentOSRepo
	seats := seat.New(c.ssg, c.ssgTokenFile)
	seats.TokenCmd = seat.CLIToken(brief.SSGCommand(env))
	return api.New(api.Deps{
		Store:              st,
		Seats:              seats,
		DashboardTokenFile: c.ssgTokenFile,
		Mail:               clients.NewMailbox(c.mbox, env, home),
		Board:              clients.NewBoard(c.board),
		Token:              token,
		MaxSeats:           c.maxSeats,
		MaxTotalSeats:      c.maxTotal,
		AgentOS:            agentOS,
		Mesh:               clients.NewMesh(c.mesh, c.meshTokenFile),
		CICD:               clients.NewCICD(c.cicd),
		GitHead:            clients.GitHead,
		Wt:                 clients.RunWt,
		DefaultCwd:         c.cwd,
		BriefDir:           briefDir(c.dir),
		SeatTmpRoot:        c.seatTmpRoot,
		Logf:               logger.Printf,
		SessionsOn:         func() bool { return datadir.SessionsOn(env, logger.Printf) },
		SessionsOnFor:      func(id string) bool { return datadir.SessionsOnFor(env, logger.Printf, id) },
	})
}

const briefMaxAge = 7 * 24 * time.Hour

func pruneBriefsAtStart(home string, logger *log.Logger) {
	n, err := seat.PruneBriefs(briefDir(home), time.Now(), briefMaxAge)
	if err != nil {
		logger.Printf("brief prune: %v", err)
	}
	if n > 0 {
		logger.Printf("removed %d old brief files", n)
	}
}

func briefDir(home string) string {
	if abs, err := filepath.Abs(home); err == nil {
		home = abs
	}
	return filepath.Join(home, "briefs")
}

func listenLoopback(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	if err := api.CheckBound(ln.Addr()); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

func serve(ctx context.Context, srv *api.Server, ln net.Listener, logger *log.Logger, woken [][2]string) error {
	hs := newHTTPServer(srv.Handler(), logger)
	hs.RegisterOnShutdown(srv.Shutdown)
	go srv.NoteWoken(ctx, woken)
	go reconcileLoop(ctx, srv, logger, reconcileEvery)
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	if err := hs.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func run(ctx context.Context, env func(string) string, logw io.Writer, ready chan<- string, opts options) error {
	cfg, err := loadConfig(env, opts)
	if err != nil {
		return err
	}
	logger := log.New(logw, "openrigd: ", log.LstdFlags)
	home := homeDir(env, logger)
	st, token, err := openStore(cfg, logger)
	if err != nil {
		return err
	}
	srv := newServer(cfg, env, home, st, token, logger)
	pruneBriefsAtStart(cfg.dir, logger)
	woken, err := srv.ReconcileState(ctx)
	if err != nil {
		logger.Printf("boot reconcile skipped: %v", err)
	}
	ln, err := listenLoopback(cfg.addr)
	if err != nil {
		return err
	}
	logger.Printf("listening on %s, state in %s", ln.Addr(), cfg.dir)
	if ready != nil {
		ready <- ln.Addr().String()
	}
	return serve(ctx, srv, ln, logger, woken)
}

func positive(env func(string) string, key string, def int) (int, error) {
	v := env(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, errors.New(key + " must be a positive number")
	}
	return n, nil
}

const defaultKeepDays = 30

const maxKeepDays = 36500

func nonNegative(env func(string) string, key string, def, limit int) (int, error) {
	v := env(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > limit {
		return 0, errors.New(key + " must be a number from 0 to " + strconv.Itoa(limit))
	}
	return n, nil
}

const reconcileEvery = 30 * time.Second

func reconcileLoop(ctx context.Context, srv *api.Server, logger *log.Logger, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := srv.Reconcile(ctx); err != nil {
				logger.Printf("reconcile: %v", err)
				continue
			}
			srv.AutoDown(ctx)
		}
	}
}
