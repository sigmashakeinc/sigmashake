package toolchain

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type Runner interface {
	Run(ctx context.Context, argv []string) (string, error)
}

type Env struct {
	GOOS, GOARCH string
	Home         string
	Getenv       func(string) string
	LookPath     func(string) (string, error)
	ReadFile     func(string) ([]byte, error)
	Exe          func() (string, error)
	Stat         func(string) (os.FileInfo, error)
	Getwd        func() (string, error)
	Uid          int
	Runner       Runner
	HTTP         *http.Client
	Health       func(ctx context.Context, url string) bool
	Stdin        io.Reader
	StdinTTY     bool
	Out, Err     io.Writer
	TempDir      string
	log          io.Writer
	pinned       map[string]string

	StepTimeout  time.Duration
	ProbeTimeout time.Duration
	NetTimeout   time.Duration
	HealthWait   time.Duration

	GoDLURL     string
	GoFileBase  string
	NodeDistURL string
}

func DefaultEnv() *Env {
	home, _ := os.UserHomeDir()
	e := &Env{
		GOOS:         runtime.GOOS,
		GOARCH:       runtime.GOARCH,
		Home:         home,
		Getenv:       os.Getenv,
		LookPath:     exec.LookPath,
		ReadFile:     os.ReadFile,
		Exe:          os.Executable,
		Getwd:        os.Getwd,
		Uid:          os.Getuid(),
		HTTP:         &http.Client{},
		Stdin:        os.Stdin,
		StdinTTY:     fileIsTerminal(os.Stdin),
		Out:          os.Stdout,
		Err:          os.Stderr,
		TempDir:      os.TempDir(),
		StepTimeout:  15 * time.Minute,
		ProbeTimeout: 5 * time.Second,
		NetTimeout:   20 * time.Second,
		HealthWait:   8 * time.Second,
		GoDLURL:      "https://go.dev/dl/?mode=json",
		GoFileBase:   "https://go.dev/dl/",
		NodeDistURL:  "https://nodejs.org/dist/",
	}
	e.Runner = execRunner{e: e}
	e.Health = e.httpHealth
	return e
}

func fileIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (e *Env) httpHealth(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (e *Env) isWindows() bool { return e.GOOS == "windows" }

func (e *Env) join(parts ...string) string {
	if e.isWindows() {
		return strings.Join(parts, `\`)
	}
	return strings.Join(parts, "/")
}

func (e *Env) knownDirs(bin string) []string {
	dirs := e.commonDirs()
	if e.isWindows() {
		if la := e.Getenv("LOCALAPPDATA"); la != "" {
			dirs = append(dirs, e.join(la, "Programs", bin))
		}
	}
	return dirs
}

func (e *Env) commonDirs() []string {
	h := e.Home
	if e.isWindows() {
		if up := e.Getenv("USERPROFILE"); up != "" {
			h = up
		}
		dirs := []string{
			e.join(h, ".bun", "bin"),
			e.join(h, ".local", "bin"),
			e.join(h, "go", "bin"),
		}
		if la := e.Getenv("LOCALAPPDATA"); la != "" {
			dirs = append(dirs, e.join(la, "Microsoft", "WinGet", "Links"))
		}
		if pf := e.Getenv("ProgramFiles"); pf != "" {
			dirs = append(dirs, e.join(pf, "Go", "bin"), e.join(pf, "nodejs"), e.join(pf, "Git", "cmd"))
		}
		return dirs
	}
	dirs := []string{
		e.join(h, ".bun", "bin"),
		e.join(h, ".local", "bin"),
		e.join(h, ".local", "go", "bin"),
		e.join(h, ".local", "node", "bin"),
		e.join(h, "go", "bin"),
	}
	if e.GOOS == "darwin" {
		dirs = append(dirs, "/opt/homebrew/bin", "/opt/homebrew/opt/node@24/bin", "/usr/local/opt/node@24/bin", "/usr/local/bin")
	}
	return dirs
}

func (e *Env) resolve(bin string) (path string, onPath, ok bool) {
	if p, err := e.LookPath(bin); err == nil {
		return p, true, true
	}
	if c := e.candidates(bin); len(c) > 0 {
		return c[0], false, true
	}
	return "", false, false
}

func (e *Env) candidates(bin string) []string {
	names := []string{bin}
	if e.isWindows() {
		names = []string{bin + ".exe", bin + ".cmd", bin + ".bat", bin}
	}
	var out []string
	for _, dir := range e.knownDirs(bin) {
		for _, n := range names {
			p := e.join(dir, n)
			if info, err := e.stat(filepath.FromSlash(p)); err == nil && !info.IsDir() {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func (e *Env) stat(p string) (os.FileInfo, error) {
	if e.Stat != nil {
		return e.Stat(p)
	}
	return os.Stat(p)
}

func (e *Env) pin(bin, path string) {
	if e.pinned == nil {
		e.pinned = map[string]string{}
	}
	e.pinned[bin] = path
}

func (e *Env) have(bin string) bool {
	_, _, ok := e.resolve(bin)
	return ok
}

type execRunner struct{ e *Env }

func (r execRunner) Run(ctx context.Context, argv []string) (string, error) {
	name := argv[0]
	if !filepath.IsAbs(name) {
		if p, _, ok := r.e.resolve(name); ok {
			name = p
		}
	}
	cmd := exec.CommandContext(ctx, name, argv[1:]...)
	extra := strings.Join(r.e.commonDirs(), string(os.PathListSeparator))
	cmd.Env = append(os.Environ(), "PATH="+extra+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.WaitDelay = 2 * time.Second
	winhide.Hide(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
