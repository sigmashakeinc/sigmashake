package capturereq

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultInterval = 250 * time.Millisecond

	StaleAfter = 60 * time.Second

	maxIDLen = 128

	maxRequestBytes = 64 << 10
)

func Message(window string) string {
	w := "the requested window"
	if window != "" {
		w = "window '" + window + "'"
	}
	return "capture is not supported by SigmaShake Desktop for Linux (" + w + "): " +
		"this build of SigmaShake Desktop for Linux does not implement capture yet. " +
		"Fallback: take the screenshot with the screenshot tool of your desktop, " +
		"or open the dashboard URL in a browser and use its screenshot tool; " +
		"use `ssg debug snapshot` for the daemon state."
}

type Poller struct {
	dir      string
	answered map[string]struct{}

	beforeAnswer func(requestPath string)
}

func NewPoller(dir string) *Poller {
	return &Poller{dir: dir, answered: map[string]struct{}{}}
}

func Dir(sigmashakeHome string) string {
	return filepath.Join(sigmashakeHome, "capture-requests")
}

func validID(id string) bool {
	if id == "" || len(id) > maxIDLen {
		return false
	}
	for _, c := range id {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-':
		default:
			return false
		}
	}
	return true
}

func requestID(name string) string {
	if !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".done.json") {
		return ""
	}
	id := strings.TrimSuffix(name, ".json")
	if !validID(id) {
		return ""
	}
	return id
}

type requestBody struct {
	Window        string `json:"window"`
	RequestedAtMs int64  `json:"requested_at_ms"`
}

func (p *Poller) Sweep(now time.Time) (int, error) {
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}

	seen := map[string]struct{}{}
	count := 0
	var firstErr error
	for _, e := range entries {
		id := requestID(e.Name())
		if id == "" || e.IsDir() {
			continue
		}
		seen[id] = struct{}{}
		counted, werr := p.answerRequest(now, id, e.Name())
		if werr != nil && firstErr == nil {
			firstErr = werr
		}
		if counted {
			count++
		}
	}
	p.forgetUnseen(seen)
	return count, firstErr
}

func (p *Poller) forgetUnseen(seen map[string]struct{}) {
	for id := range p.answered {
		if _, ok := seen[id]; !ok {
			delete(p.answered, id)
		}
	}
}

func (p *Poller) answerRequest(now time.Time, id, name string) (bool, error) {
	if _, done := p.answered[id]; done {
		return false, nil
	}
	donePath := filepath.Join(p.dir, id+".done.json")
	if _, err := os.Stat(donePath); err == nil {
		p.answered[id] = struct{}{}
		return false, nil
	}

	var req requestBody
	reqPath := filepath.Join(p.dir, name)
	raw, rerr := readCapped(reqPath)
	if rerr != nil {
		return false, nil
	}
	_ = json.Unmarshal(raw, &req)
	if req.RequestedAtMs > 0 && now.Sub(time.UnixMilli(req.RequestedAtMs)) > StaleAfter {
		p.answered[id] = struct{}{}
		return false, nil
	}

	if p.beforeAnswer != nil {
		p.beforeAnswer(reqPath)
	}
	if werr := writeAnswer(donePath, Message(sanitizeLabel(req.Window))); werr != nil {
		return false, werr
	}
	p.answered[id] = struct{}{}
	if _, serr := os.Stat(reqPath); os.IsNotExist(serr) {
		_ = os.Remove(donePath)
		return false, nil
	}
	return true, nil
}

func readCapped(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxRequestBytes))
}

func sanitizeLabel(w string) string {
	if len(w) > 32 {
		return ""
	}
	for _, c := range w {
		if c < 'a' || c > 'z' {
			return ""
		}
	}
	return w
}

func writeAnswer(donePath, msg string) error {
	body, err := json.Marshal(map[string]string{"status": "error", "error": msg})
	if err != nil {
		return err
	}
	tmp := donePath + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, donePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func Run(ctx context.Context, dir string, interval time.Duration, logf func(string)) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	p := NewPoller(dir)
	t := time.NewTicker(interval)
	defer t.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := p.Sweep(time.Now())
			switch {
			case err != nil && !failing:
				failing = true
				logf("capture requests: " + err.Error())
			case err == nil:
				failing = false
			}
			if n > 0 {
				logf("capture requests: answered " + strconv.Itoa(n) + " request(s) with the unsupported-platform error")
			}
		}
	}
}
