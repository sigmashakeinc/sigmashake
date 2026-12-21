package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	vitalsPort  = 7914
	openrigPort = 7957
)

var pluginStopWait = 3 * time.Second

var pluginProbeTimeout = 1500 * time.Millisecond

var provenServePort atomic.Int64

func recordProvenServe(h *Handles, err error) {
	if err != nil || h == nil {
		provenServePort.Store(0)
		return
	}
	provenServePort.Store(int64(h.Port()))
}

const pluginDashboardURLKey = "SSG_DASHBOARD_URL"

func pluginDashboardEnv() []string {
	port := int(provenServePort.Load())
	if port <= 0 || port > 65535 {
		return nil
	}
	return []string{pluginDashboardURLKey + "=http://127.0.0.1:" + strconv.Itoa(port)}
}

type pluginChildSpec struct {
	name     string
	binary   string
	port     int
	args     []string
	env      []string
	identity func(port int) bool
	probe    func(port int) (match, answered bool)
}

var pluginSpecsSeam = pluginSpecs

func pluginSpecs() []pluginChildSpec {
	logDir := filepath.Dir(LogPathForToday())
	_ = os.MkdirAll(logDir, 0o700)
	logFile := filepath.Join(logDir, "openrigd.log")
	return []pluginChildSpec{
		{
			name:     "vitals",
			binary:   "sigmashake-vitals",
			port:     vitalsPort,
			args:     []string{"daemon", "--no-ui", "--listen", "127.0.0.1:" + strconv.Itoa(vitalsPort)},
			identity: vitalsIdentity,
		},
		{
			name:     "openrig",
			binary:   "openrigd",
			port:     openrigPort,
			args:     []string{"--no-ui", "--log-file", logFile},
			env:      []string{"OPENRIG_ADDR=127.0.0.1:" + strconv.Itoa(openrigPort)},
			identity: openrigIdentity,
			probe:    openrigProbe,
		},
	}
}

func pluginGet(port int, path string) (*http.Response, error) {
	client := &http.Client{
		Timeout: pluginProbeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client.Get("http://127.0.0.1:" + strconv.Itoa(port) + path)
}

func vitalsIdentity(port int) bool {
	resp, err := pluginGet(port, "/healthz")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.Header.Get("X-Sigmashake-Service") == "sigmashake-vitals"
}

func openrigIdentity(port int) bool {
	match, _ := openrigProbe(port)
	return match
}

func openrigProbe(port int) (match, answered bool) {
	resp, err := pluginGet(port, "/healthz")
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return false, false
		}
		return false, true
	}
	defer resp.Body.Close()
	var body struct {
		Service string `json:"service"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return false, true
	}
	return body.Service == "openrigd", true
}

type pluginChild struct {
	name string
	port int
	cmd  *exec.Cmd
	done chan struct{}
}

type pluginSet struct {
	mu      sync.Mutex
	stopped bool
	started bool
	list    []*pluginChild
}

var plugins pluginSet

var childOwnsPortSeam = func(pid, port int) string { return serveOwnsPortSeam(pid, port) }

func pluginBinary(ssgPath, binary string) string {
	if goos == "windows" {
		binary += ".exe"
	}
	var candidates []string
	if ex, _ := os.Executable(); ex != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(ex), "binaries", binary))
	}
	if ssgPath != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(ssgPath), binary))
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func StartPluginChildren(ssgPath string, env []string) {
	plugins.mu.Lock()
	if plugins.stopped || plugins.started {
		plugins.mu.Unlock()
		return
	}
	plugins.started = true
	plugins.mu.Unlock()

	for _, spec := range pluginSpecsSeam() {
		if child := startPluginChild(spec, ssgPath, env); child != nil {
			plugins.add(child)
		}
	}
}

func (s *pluginSet) add(c *pluginChild) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		endPluginChild(c)
		return
	}
	s.list = append(s.list, c)
}

func startPluginChild(spec pluginChildSpec, ssgPath string, env []string) *pluginChild {
	bin := pluginBinary(ssgPath, spec.binary)
	if bin == "" {
		logLine(fmt.Sprintf("plugin %s: not started, %s is not part of this install", spec.name, spec.binary))
		return nil
	}
	if !isPortBindable(spec.port) {
		return adoptPluginChild(spec)
	}
	cmd := spawnCommandSeam(bin, spec.args...)
	cmd.Stdout = newLineLogger("[" + spec.name + " stdout]")
	cmd.Stderr = newLineLogger("[" + spec.name + " stderr]")
	setSysProcAttr(cmd)
	extra := append(append([]string(nil), spec.env...), pluginDashboardEnv()...)
	base := filterEnvKey(scrubKeptEnv(env), pluginDashboardURLKey)
	applySpawnEnv(cmd, pluginEnv(base, extra))
	cmd.Stdin = nil
	if err := startOnOwnerThread(func() error { return cmd.Start() }); err != nil {
		logLine(fmt.Sprintf("plugin %s: not started: %v", spec.name, spawnFailure(spec.binary, cmd, err)))
		return nil
	}
	superviseChild(cmd.Process.Pid)
	child := &pluginChild{name: spec.name, port: spec.port, cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		flushChildLogs(cmd)
		logLine("plugin " + spec.name + " exited")
		close(child.done)
	}()
	logLine(fmt.Sprintf("spawned plugin %s PID=%d on 127.0.0.1:%d", spec.name, cmd.Process.Pid, spec.port))

	if !waitForPluginReady(spec, child) {
		return nil
	}
	if why := childOwnsPortSeam(cmd.Process.Pid, spec.port); why != "" {
		logLine(fmt.Sprintf("plugin %s: :%d answers, but our child PID=%d does not own it (%s). The shell stops its child and uses the daemon that holds the port",
			spec.name, spec.port, cmd.Process.Pid, why))
		endPluginChild(child)
		return adoptPluginChild(spec)
	}
	return child
}

func adoptPluginChild(spec pluginChildSpec) *pluginChild {
	match, answered := probePluginChild(spec)
	if match {
		logLine(fmt.Sprintf("plugin %s: adopted the daemon on 127.0.0.1:%d. The shell does not own it and never stops it", spec.name, spec.port))
		return nil
	}
	if !answered {
		logLine(fmt.Sprintf("plugin %s: not started. Port %d did not answer /healthz within %.1f s. It may be a slow %s that is already running. "+
			"Next step: run 'curl -s --max-time 5 http://127.0.0.1:%d/healthz'. If it reports service %s, restart SigmaShake Desktop to adopt it. "+
			"If it does not answer, run 'ss -ltnp | grep :%d' to find the holder",
			spec.name, spec.port, pluginProbeTimeout.Seconds(), spec.binary, spec.port, spec.binary, spec.port))
		return nil
	}
	logLine(fmt.Sprintf("plugin %s: not started. Port %d is in use by another program that is not %s. "+
		"Next step: run 'ss -ltnp | grep :%d' to find it, stop that program, then restart SigmaShake Desktop",
		spec.name, spec.port, spec.binary, spec.port))
	return nil
}

func probePluginChild(spec pluginChildSpec) (match, answered bool) {
	if spec.probe != nil {
		return spec.probe(spec.port)
	}
	return spec.identity(spec.port), true
}

func pluginEnv(base, extra []string) []string {
	out := base
	for _, kv := range extra {
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				out = filterEnvKey(out, kv[:i])
				break
			}
		}
	}
	return append(append([]string(nil), out...), extra...)
}

func waitForPluginReady(spec pluginChildSpec, c *pluginChild) bool {
	for i := 0; i < waitForPortBudget; i++ {
		select {
		case <-c.done:
			if spec.identity(spec.port) {
				logLine(fmt.Sprintf("plugin %s: our daemon ended because the same daemon already holds 127.0.0.1:%d. The shell does not own it and never stops it",
					spec.name, spec.port))
				return false
			}
			logLine(fmt.Sprintf("plugin %s: the daemon ended before it answered on :%d. Look at the lines of [%s stderr] above",
				spec.name, spec.port, spec.name))
			return false
		default:
		}
		if spec.identity(spec.port) {
			return true
		}
		time.Sleep(waitForPortInterval)
	}
	logLine(fmt.Sprintf("plugin %s: the daemon did not answer on :%d in time. The shell stops it", spec.name, spec.port))
	endPluginChild(c)
	return false
}

func endPluginChild(c *pluginChild) {
	if c == nil || c.cmd == nil || c.cmd.Process == nil {
		return
	}
	select {
	case <-c.done:
		return
	default:
	}
	terminateChild(c.cmd)
	select {
	case <-c.done:
	case <-time.After(pluginStopWait):
		killChild(c.cmd)
		select {
		case <-c.done:
		case <-time.After(pluginStopWait):
			logLine("plugin " + c.name + ": the daemon is still there after the kill")
		}
	}
}

func StopPluginChildren() {
	plugins.mu.Lock()
	plugins.stopped = true
	list := plugins.list
	plugins.list = nil
	plugins.mu.Unlock()
	var wg sync.WaitGroup
	for _, c := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			endPluginChild(c)
		}()
	}
	wg.Wait()
}

func PluginChildCount() int {
	plugins.mu.Lock()
	defer plugins.mu.Unlock()
	return len(plugins.list)
}
