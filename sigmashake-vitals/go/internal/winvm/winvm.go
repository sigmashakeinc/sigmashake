package winvm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

type VMState = vmodel.VMInfo

const DefaultVMName = "windows11-qemu"

const DefaultDockerContainerName = "WinBoat"

const (
	refreshInterval = 7 * time.Second
	probeTimeout    = 3 * time.Second
	maxBackendError = 240
)

type runnerFunc func(ctx context.Context, args ...string) ([]byte, error)

type dockerRunnerFunc func(ctx context.Context, container string) ([]byte, int, error)

var errDockerUnavailable = errors.New("docker socket unavailable")

var errProbeUnsupported = errors.New("winvm: the Windows-VM probe works on Linux only")

type Prober struct {
	vmName       string
	dockerName   string
	preferDocker bool

	runner       runnerFunc
	dockerRunner dockerRunnerFunc

	mu     sync.RWMutex
	state  VMState
	seeded bool
}

func NewProber(vmName string) *Prober {
	if vmName == "" {
		vmName = DefaultVMName
	}
	return &Prober{
		vmName: vmName,
		state: VMState{
			Name:   vmName,
			State:  "unknown",
			Source: "virsh",
		},
	}
}

func NewAutoProber() *Prober {
	return &Prober{
		vmName:       DefaultVMName,
		dockerName:   DefaultDockerContainerName,
		preferDocker: true,
		state: VMState{
			Name:   DefaultDockerContainerName,
			State:  "unknown",
			Source: "docker",
		},
	}
}

func (p *Prober) Start(ctx context.Context) {
	go func() {
		p.refresh(ctx)
		ticker := time.NewTicker(refreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.refresh(ctx)
			}
		}
	}()
}

func (p *Prober) Probe() VMState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.state
}

func (p *Prober) refresh(ctx context.Context) {
	st := p.probeOnce(ctx)
	p.mu.Lock()
	p.state = st
	p.seeded = true
	p.mu.Unlock()
}

func (p *Prober) probeOnce(parent context.Context) VMState {
	if p.preferDocker {
		if st, authoritative := p.probeDockerOnce(parent); authoritative {
			return st
		}
	}
	return p.probeVirshOnce(parent)
}

func (p *Prober) probeVirshOnce(parent context.Context) VMState {
	st := VMState{Name: p.vmName, State: "unknown", Source: "virsh"}

	ctx, cancel := context.WithTimeout(parent, probeTimeout)
	out, err := p.run(ctx, "domstate", p.vmName)
	cancel()
	if err != nil {
		st.State = "unknown"
		st.Err = errString(err, out)
		return st
	}
	state, perr := parseState(out)
	st.State = state
	if perr != "" {
		st.Err = perr
		return st
	}

	ctx2, cancel2 := context.WithTimeout(parent, probeTimeout)
	infoOut, infoErr := p.run(ctx2, "dominfo", p.vmName)
	cancel2()
	if infoErr == nil {
		mib, auto := parseDominfo(infoOut)
		st.MaxMemMiB = mib
		st.Autostart = auto
	}
	return st
}

type dockerInspect struct {
	Name  string `json:"Name"`
	State struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		Paused     bool   `json:"Paused"`
		Restarting bool   `json:"Restarting"`
		Dead       bool   `json:"Dead"`
		Error      string `json:"Error"`
	} `json:"State"`
	HostConfig struct {
		Memory        int64 `json:"Memory"`
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
}

func (p *Prober) probeDockerOnce(parent context.Context) (VMState, bool) {
	st := VMState{Name: p.dockerName, State: "unknown", Source: "docker"}
	ctx, cancel := context.WithTimeout(parent, probeTimeout)
	out, status, err := p.runDocker(ctx, p.dockerName)
	cancel()
	if errors.Is(err, errDockerUnavailable) || status == http.StatusNotFound {
		return VMState{}, false
	}
	if err != nil {
		st.Err = boundedOneLine("docker inspect: " + err.Error())
		return st, true
	}
	if status != http.StatusOK {
		st.Err = fmt.Sprintf("docker inspect: HTTP %d", status)
		return st, true
	}

	var inspect dockerInspect
	if err := json.Unmarshal(out, &inspect); err != nil {
		st.Err = "docker inspect: invalid response"
		return st, true
	}
	if name := strings.TrimPrefix(strings.TrimSpace(inspect.Name), "/"); name != "" {
		st.Name = name
	}
	statusName := strings.ToLower(strings.TrimSpace(inspect.State.Status))
	switch {
	case statusName == "paused" && inspect.State.Running && inspect.State.Paused &&
		!inspect.State.Restarting && !inspect.State.Dead:
		st.State = "paused"
	case statusName == "running" && inspect.State.Running && !inspect.State.Paused &&
		!inspect.State.Restarting && !inspect.State.Dead:
		st.State = "running"
	case (statusName == "created" || statusName == "exited") &&
		!inspect.State.Running && !inspect.State.Paused &&
		!inspect.State.Restarting && !inspect.State.Dead:
		st.State = "shut off"
	case statusName == "dead" && !inspect.State.Running && !inspect.State.Paused &&
		!inspect.State.Restarting && inspect.State.Dead:
		st.State = "shut off"
	default:
		detail := "docker inspect: inconsistent or unrecognized state " + strconv.Quote(inspect.State.Status)
		if backendDetail := strings.TrimSpace(inspect.State.Error); backendDetail != "" {
			detail += ": " + backendDetail
		}
		st.Err = boundedOneLine(detail)
	}
	if inspect.HostConfig.Memory > 0 {
		st.MaxMemMiB = inspect.HostConfig.Memory / (1024 * 1024)
	}
	restart := strings.ToLower(strings.TrimSpace(inspect.HostConfig.RestartPolicy.Name))
	st.Autostart = restart == "always" || restart == "unless-stopped"
	return st, true
}

func (p *Prober) run(ctx context.Context, args ...string) ([]byte, error) {
	if p.runner != nil {
		return p.runner(ctx, args...)
	}
	if !probeSupported {
		return nil, errProbeUnsupported
	}
	return exec.CommandContext(ctx, "virsh", args...).Output()
}

func (p *Prober) runDocker(ctx context.Context, container string) ([]byte, int, error) {
	if p.dockerRunner != nil {
		return p.dockerRunner(ctx, container)
	}
	if !probeSupported {
		return nil, 0, errDockerUnavailable
	}
	socket := dockerSocketPath()
	if socket == "" {
		return nil, 0, errDockerUnavailable
	}
	dialer := &net.Dialer{Timeout: probeTimeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: probeTimeout}
	endpoint := "http://docker/containers/" + url.PathEscape(container) + "/json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return body, resp.StatusCode, err
}

func dockerSocketPath() string {
	if host := strings.TrimSpace(os.Getenv("DOCKER_HOST")); strings.HasPrefix(host, "unix://") {
		if path := strings.TrimPrefix(host, "unix://"); isSocket(path) {
			return path
		}
	}
	candidates := make([]string, 0, 3)
	if runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); runtimeDir != "" {
		candidates = append(candidates, filepath.Join(runtimeDir, "docker.sock"))
	}
	candidates = append(candidates,
		fmt.Sprintf("/run/user/%d/docker.sock", os.Getuid()),
		"/var/run/docker.sock",
	)
	for _, path := range candidates {
		if isSocket(path) {
			return path
		}
	}
	return ""
}

func isSocket(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func boundedOneLine(value string) string {
	normalized := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	normalized = strings.Join(strings.Fields(normalized), " ")
	runes := []rune(normalized)
	if len(runes) > maxBackendError {
		return string(runes[:maxBackendError])
	}
	return normalized
}

func parseState(out []byte) (state string, errMsg string) {
	s := strings.TrimSpace(string(out))
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		s = line
		break
	}
	switch s {
	case "running", "shut off", "paused":
		return s, ""
	case "":
		return "unknown", "virsh domstate: empty output"
	default:
		return "unknown", "virsh domstate: unrecognized state " + strconv.Quote(s)
	}
}

func parseDominfo(out []byte) (maxMemMiB int64, autostart bool) {
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Max memory:"):
			rest := strings.TrimSpace(strings.TrimPrefix(line, "Max memory:"))
			fields := strings.Fields(rest)
			if len(fields) >= 1 {
				if kib, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
					maxMemMiB = kib / 1024
				}
			}
		case strings.HasPrefix(line, "Autostart:"):
			rest := strings.TrimSpace(strings.TrimPrefix(line, "Autostart:"))
			if rest == "enable" {
				autostart = true
			}
		}
	}
	return maxMemMiB, autostart
}

func errString(err error, out []byte) string {
	msg := err.Error()
	tail := strings.TrimSpace(string(out))
	if tail != "" {
		if i := strings.IndexByte(tail, '\n'); i >= 0 {
			tail = tail[:i]
		}
		msg = msg + ": " + tail
	}
	return msg
}
