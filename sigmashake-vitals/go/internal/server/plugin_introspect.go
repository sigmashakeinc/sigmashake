package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	introspectPath        = "/api/internal/plugin-token/introspect"
	introspectEnv         = "SSG_DASHBOARD_URL"
	introspectTimeout     = 500 * time.Millisecond
	introspectCacheTTL    = time.Second
	introspectNegTTL      = 2 * time.Second
	introspectCacheMax    = 256
	introspectMaxInflight = 4
	introspectMaxBody     = 1 << 16
)

var errNotLoopback = errors.New("server: introspect address is not loopback")

var introspectDefaultBase = introspectDefault

type introspector struct {
	now func() time.Time

	clientOnce sync.Once
	client     *http.Client

	mu       sync.Mutex
	ok       map[[sha256.Size]byte]time.Time
	neg      map[[sha256.Size]byte]time.Time
	inflight int
}

func (c *introspector) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func loopbackOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errNotLoopback
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return errNotLoopback
	}
	return nil
}

func (c *introspector) httpClient() *http.Client {
	c.clientOnce.Do(func() {
		dialer := &net.Dialer{Timeout: introspectTimeout, Control: loopbackOnly}
		c.client = &http.Client{
			Transport: &http.Transport{
				Proxy:               nil,
				DialContext:         dialer.DialContext,
				MaxIdleConns:        2,
				MaxIdleConnsPerHost: 2,
				IdleConnTimeout:     30 * time.Second,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	})
	return c.client
}

func introspectURL(raw string) (string, bool) {
	if raw == "" {
		raw = introspectDefaultBase
	}
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || !acceptableIntrospectBase(u) {
		return "", false
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/") + introspectPath, true
}

func acceptableIntrospectBase(u *url.URL) bool {
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func exactString(answer map[string]json.RawMessage, key string) string {
	var s string
	if json.Unmarshal(answer[key], &s) != nil {
		return ""
	}
	return s
}

func adminAnswer(answer map[string]json.RawMessage) bool {
	var active bool
	if json.Unmarshal(answer["active"], &active) != nil || !active {
		return false
	}
	return exactString(answer, "plugin") == pluginID &&
		exactString(answer, "scope") == "ordinary" &&
		exactString(answer, "role") == "admin"
}

func (c *introspector) ask(ctx context.Context, target, given, dashboard string) (active bool, fault string) {
	ctx, cancel := context.WithTimeout(ctx, introspectTimeout)
	defer cancel()
	body, err := json.Marshal(map[string]string{"token": given, "plugin": pluginID})
	if err != nil {
		return false, "request"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, "request"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(pluginTokenHeader, dashboard)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return false, "unreachable"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, "status"
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, introspectMaxBody))
	if err != nil {
		return false, "unreachable"
	}
	var answer map[string]json.RawMessage
	if json.Unmarshal(raw, &answer) != nil || answer == nil {
		return false, "malformed"
	}
	return adminAnswer(answer), ""
}

func within(start, now time.Time, ttl time.Duration) bool {
	age := now.Sub(start)
	return age >= 0 && age < ttl
}

func put(m map[[sha256.Size]byte]time.Time, key [sha256.Size]byte, start, now time.Time, ttl time.Duration) map[[sha256.Size]byte]time.Time {
	if len(m) >= introspectCacheMax {
		for k, t := range m {
			if !within(t, now, ttl) {
				delete(m, k)
			}
		}
	}
	if m == nil || len(m) >= introspectCacheMax {
		m = map[[sha256.Size]byte]time.Time{}
	}
	m[key] = start
	return m
}

func (c *introspector) cached(key [sha256.Size]byte, now time.Time) (active, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if start, ok := c.ok[key]; ok {
		if within(start, now, introspectCacheTTL) {
			return true, true
		}
		delete(c.ok, key)
	}
	if start, ok := c.neg[key]; ok {
		if within(start, now, introspectNegTTL) {
			return false, true
		}
		delete(c.neg, key)
	}
	return false, false
}

func (c *introspector) remember(key [sha256.Size]byte, active bool, start, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if active {
		c.ok = put(c.ok, key, start, now, introspectCacheTTL)
		delete(c.neg, key)
		return
	}
	c.neg = put(c.neg, key, start, now, introspectNegTTL)
	delete(c.ok, key)
}

func (c *introspector) acquire() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight >= introspectMaxInflight {
		return false
	}
	c.inflight++
	return true
}

func (c *introspector) release() {
	c.mu.Lock()
	c.inflight--
	c.mu.Unlock()
}

func logFault(class string) {
	if ok, _ := rejectLog.allow(time.Now()); ok {
		log.Printf("server: plugin token check denied: ssg daemon answer fault: %s", class)
	}
}

func (c *introspector) check(ctx context.Context, given, dashboard string) bool {
	key := sha256.Sum256([]byte(given))
	if active, known := c.cached(key, c.clock()); known {
		return active
	}
	target, ok := introspectURL(os.Getenv(introspectEnv))
	if !ok {
		logFault("not_loopback")
		return false
	}
	if !c.acquire() {
		logFault("busy")
		return false
	}
	defer c.release()
	start := c.clock()
	active, fault := c.ask(ctx, target, given, dashboard)
	if fault != "" {
		logFault(fault)
		return false
	}
	c.remember(key, active, start, c.clock())
	return active
}
