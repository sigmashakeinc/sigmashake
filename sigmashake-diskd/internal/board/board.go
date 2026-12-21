package board

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

const (
	DefaultURL = "http://127.0.0.1:7934"
	EnvURL     = "DISKD_BOARD_URL"
	Timeout    = 5 * time.Second
	MaxSubject = 300
	MaxBody    = 8000
	agent      = "diskd"
)

func Base() (*url.URL, error) {
	raw := os.Getenv(EnvURL)
	if raw == "" {
		raw = DefaultURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("board address: %w", err)
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return nil, fmt.Errorf("board address %q is not on loopback", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("board address %q has no http scheme", raw)
	}
	return u, nil
}

func Post(ctx context.Context, subject, body string) error {
	base, err := Base()
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	payload, err := json.Marshal(map[string]string{
		"kind": "note", "subject": cutUnits(subject, MaxSubject), "body": cutBytes(body, MaxBody),
		"host": host, "agent": agent, "harness": agent,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	u := *base
	u.Path = "/api/post"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/json")
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the board answered %s", resp.Status)
	}
	return nil
}

func cutUnits(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !isRuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }
