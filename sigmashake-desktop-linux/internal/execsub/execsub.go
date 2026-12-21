package execsub

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/winopts"
)

type TerminalExecEvent struct {
	SessionId string `json:"sessionId"`
	Command   string `json:"command"`
	Title     string `json:"title"`
}

var maxEventLine = 8 << 20

type Handler func(ev TerminalExecEvent)

type LogFunc func(text string)

type Config struct {
	Port           int
	Token          string
	Handler        Handler
	Log            LogFunc
	ReconnectDelay time.Duration
}

func (c *Config) reconnectDelay() time.Duration {
	if c.ReconnectDelay > 0 {
		return c.ReconnectDelay
	}
	return 3 * time.Second
}

func (c *Config) logf(format string, args ...interface{}) {
	if c.Log == nil {
		return
	}
	c.Log(fmt.Sprintf(format, args...))
}

func Run(cfg Config, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}

		if err := connect(cfg, stop); errors.Is(err, bufio.ErrTooLong) {
			cfg.logf("execsub: event line over cap (%d bytes) — reconnecting in %s", maxEventLine, cfg.reconnectDelay())
		} else if err != nil {
			cfg.logf("execsub: disconnected (%v) — reconnecting in %s", err, cfg.reconnectDelay())
		}

		select {
		case <-stop:
			return
		case <-time.After(cfg.reconnectDelay()):
		}
	}
}

func (c Config) resolvePort() (int, bool) {
	if p, ok := winopts.LiveDashboardPort(); ok {
		return p, true
	}
	if c.Port == 0 {
		return 0, false
	}
	return c.Port, true
}

func connect(cfg Config, stop <-chan struct{}) error {
	port, ok := cfg.resolvePort()
	if !ok {
		return fmt.Errorf("no live dashboard port")
	}
	resp, err := openEventStream(cfg, port)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	cfg.logf("execsub: connected to /api/events (port %d)", port)

	done := make(chan struct{})
	go func() {
		select {
		case <-stop:
			resp.Body.Close()
		case <-done:
		}
	}()
	defer close(done)

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, min(64<<10, maxEventLine)), maxEventLine)
	readFrames(cfg, scanner)

	if err := scanner.Err(); err != nil {
		select {
		case <-stop:
			return nil
		default:
			return fmt.Errorf("read: %w", err)
		}
	}
	return io.EOF
}

func openEventStream(cfg Config, port int) (*http.Response, error) {
	url := fmt.Sprintf("http://127.0.0.1:%d/api/events", port)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected status %d from /api/events", resp.StatusCode)
	}
	return resp, nil
}

func readFrames(cfg Config, scanner *bufio.Scanner) {
	var eventName, dataBuf strings.Builder
	for scanner.Scan() {
		line := scanner.Text()

		switch {
		case strings.HasPrefix(line, "event:"):
			eventName.Reset()
			eventName.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "event:")))

		case strings.HasPrefix(line, "data:"):
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))

		case line == "":
			name := eventName.String()
			data := dataBuf.String()
			eventName.Reset()
			dataBuf.Reset()
			dispatchTerminalExec(cfg, name, data)
		}
	}
}

func dispatchTerminalExec(cfg Config, name, data string) {
	if name != "terminal-exec" || data == "" {
		return
	}
	var ev TerminalExecEvent
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		cfg.logf("execsub: malformed terminal-exec payload: %v", err)
		return
	}
	cfg.logf("execsub: terminal-exec event (session=%s command=%q)", ev.SessionId, ev.Command)
	if cfg.Handler != nil {
		cfg.Handler(ev)
	}
}
