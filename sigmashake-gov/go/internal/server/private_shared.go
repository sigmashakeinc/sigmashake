package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var factoryGOOS = runtime.GOOS

const monoMailboxPrefix = "/api/mono/mailbox/"

var factoryStatPath = os.Stat

var (
	errFactoryTooLarge   = errors.New("body too large")
	errFactoryNotRegular = errors.New("not a regular file")
)

const factoryOpenFlags = syscall.O_NONBLOCK | syscall.O_NOCTTY

var factoryProbeTimeout = 1500 * time.Millisecond

var factoryHTTPClient = &http.Client{}

type factoryChecksCoalescer struct {
	mu       sync.Mutex
	inflight chan struct{}
	result   map[string]any
	memoAt   time.Time
	window   time.Duration
	now      func() time.Time
}

const factoryChecksMemo = 2 * time.Second

func (c *factoryChecksCoalescer) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *factoryChecksCoalescer) memo() time.Duration {
	if c.window > 0 {
		return c.window
	}
	return factoryChecksMemo
}

func (c *factoryChecksCoalescer) do(compute func() map[string]any) map[string]any {
	c.mu.Lock()
	if c.inflight == nil && c.clock().Sub(c.memoAt) < c.memo() && c.result != nil {
		res := c.result
		c.mu.Unlock()
		return res
	}
	if c.inflight != nil {
		wait := c.inflight
		c.mu.Unlock()
		<-wait
		c.mu.Lock()
		res := c.result
		c.mu.Unlock()
		return res
	}
	done := make(chan struct{})
	c.inflight = done
	c.mu.Unlock()

	var res map[string]any
	finished := false
	defer func() {
		c.mu.Lock()
		if finished {
			c.result = res
			c.memoAt = c.clock()
		}
		c.inflight = nil
		c.mu.Unlock()
		close(done)
	}()
	res = compute()
	finished = true
	return res
}

func (c *factoryChecksCoalescer) doStale(compute func() map[string]any, staleMax time.Duration) map[string]any {
	c.mu.Lock()
	if c.result != nil {
		age := c.clock().Sub(c.memoAt)
		if age < c.memo() {
			res := c.result
			c.mu.Unlock()
			return res
		}
		if age < staleMax {
			res := c.result
			if c.inflight == nil {
				done := make(chan struct{})
				c.inflight = done
				go c.refresh(compute, done)
			}
			c.mu.Unlock()
			return res
		}
	}
	c.mu.Unlock()
	return c.do(compute)
}

func (c *factoryChecksCoalescer) refresh(compute func() map[string]any, done chan struct{}) {
	var res map[string]any
	defer func() {
		_ = recover()
		c.mu.Lock()
		if res != nil {
			c.result = res
			c.memoAt = c.clock()
		}
		c.inflight = nil
		c.mu.Unlock()
		close(done)
	}()
	res = compute()
}

func (c *factoryChecksCoalescer) last() (map[string]any, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.result, c.memoAt
}

func factoryPluginConvergeInstallRecord(installPath string) bool {
	raw, err := os.ReadFile(installPath)
	if err != nil {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: .installed.json is not valid JSON, leaving it as-is: %v\n", err)
		return false
	}
	source, _ := doc["source"].(string)
	if source != pluginsSourceLocal {
		return false
	}
	doc["source"] = ""
	doc["source_pack_id"] = nil
	doc["content_hash"] = ""
	doc["signing_fingerprint"] = ""
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: marshal converged .installed.json: %v\n", err)
		return false
	}
	if werr := pluginSeedWriteTop(installPath, append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: write converged .installed.json: %v\n", werr)
		return false
	}
	return true
}

func pluginSeedConvergeRecordVersion(installPath, version, label string) bool {
	raw, err := os.ReadFile(installPath)
	if err != nil {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false
	}
	if got, _ := doc["version"].(string); got == version {
		return false
	}
	if pack, _ := doc["source_pack_id"].(string); pack != "" {
		return false
	}
	if hash, _ := doc["content_hash"].(string); hash != "" {
		return false
	}
	if fp, _ := doc["signing_fingerprint"].(string); fp != "" {
		return false
	}
	doc["version"] = version
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: marshal converged .installed.json version: %v\n", label, err)
		return false
	}
	if werr := pluginSeedWriteTop(installPath, append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: %s plugin seed: write converged .installed.json version: %v\n", label, werr)
		return false
	}
	return true
}

func cloudRegistryPath() string { return config.Path("cloud-sessions.json") }

func ppCurrentOs() string {
	switch runtime.GOOS {
	case "linux":
		return "linux"
	case "darwin":
		return "darwin"
	case "windows":
		return "win32"
	default:
		return "unknown"
	}
}

func ppCurrentHostID() string {
	hostname, _ := os.Hostname()
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x64"
	case "386":
		arch = "ia32"
	}
	h := sha256.New()
	h.Write([]byte(hostname))
	h.Write([]byte("|"))
	h.Write([]byte(ppCurrentOs()))
	h.Write([]byte("|"))
	h.Write([]byte(arch))
	return fmt.Sprintf("%x", h.Sum(nil))[:10]
}

func ppCurrentHostLabel() string {
	hostname, _ := os.Hostname()
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("USERNAME")
	}
	if user == "" {
		user = "unknown"
	}
	return fmt.Sprintf("%s (%s) · %s", hostname, user, runtime.GOOS)
}

func factoryOpenRegularInfo(path string) (*os.File, fs.FileInfo, error) {
	fi, err := factoryStatPath(path)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fi, errFactoryNotRegular
	}
	f, err := os.OpenFile(path, os.O_RDONLY|factoryOpenFlags, 0)
	if err != nil {
		return nil, fi, err
	}
	ofi, err := f.Stat()
	if err != nil || !ofi.Mode().IsRegular() {
		f.Close()
		return nil, fi, errFactoryNotRegular
	}
	return f, ofi, nil
}

func factoryOpenRegular(path string) (*os.File, int64, error) {
	f, fi, err := factoryOpenRegularInfo(path)
	if err != nil {
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

func factoryReadCapped(path string, capBytes int64) ([]byte, error) {
	f, _, err := factoryOpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, capBytes+1))
	if err == nil && int64(len(data)) > capBytes {
		err = errFactoryTooLarge
	}
	return data, err
}

var Ppb13UninstallLoginItemPlanned func() bool
