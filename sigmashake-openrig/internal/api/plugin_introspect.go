package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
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
	introspectCacheMax    = 256
	introspectMaxInflight = 4
	introspectReserved    = 2
	introspectNegTTL      = 2 * time.Second
	introspectHintTTL     = 30 * time.Second
	introspectMaxBody     = 1 << 16
)

var errNotLoopback = errors.New("api: introspect address is not loopback")

type introspector struct {
	clientOnce sync.Once
	client     *http.Client

	mu      sync.Mutex
	ok      map[[sha256.Size]byte]time.Time
	flights map[[sha256.Size]byte]*flight
	neg     map[[sha256.Size]byte]time.Time
	hint    map[[sha256.Size]byte]time.Time
}

type flight struct {
	done     chan struct{}
	ok       bool
	priority bool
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
		raw = introspectDefault
	}
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || !introspectTargetOK(u) {
		return "", false
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/") + introspectPath, true
}

func introspectTargetOK(u *url.URL) bool {
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" {
		return false
	}
	return loopbackHostName(u.Hostname())
}

func loopbackHostName(host string) bool {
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

func (c *introspector) ask(ctx context.Context, target, given, dashboard string, limit time.Duration) (active bool, fault string) {
	ctx, cancel := context.WithTimeout(ctx, limit)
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

func fresh(start, now time.Time) bool { return within(start, now, introspectCacheTTL) }

func put(m map[[sha256.Size]byte]time.Time, key [sha256.Size]byte, start, now time.Time, ttl time.Duration) map[[sha256.Size]byte]time.Time {
	if m == nil || len(m) >= introspectCacheMax {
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

func (c *introspector) cachedLocked(key [sha256.Size]byte, now time.Time) bool {
	start, ok := c.ok[key]
	if ok && !fresh(start, now) {
		delete(c.ok, key)
		return false
	}
	return ok
}

func (c *introspector) cached(key [sha256.Size]byte, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cachedLocked(key, now)
}

func (c *introspector) remember(key [sha256.Size]byte, start, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, t := range c.ok {
		if !fresh(t, now) {
			delete(c.ok, k)
		}
	}
	c.ok = put(c.ok, key, start, now, introspectCacheTTL)
	c.hint = put(c.hint, key, start, now, introspectHintTTL)
	delete(c.neg, key)
}

func (c *introspector) rememberNegative(key [sha256.Size]byte, start, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.hint, key)
	c.neg = put(c.neg, key, start, now, introspectNegTTL)
}

func (c *introspector) negative(key [sha256.Size]byte, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	start, ok := c.neg[key]
	if ok && !within(start, now, introspectNegTTL) {
		delete(c.neg, key)
		return false
	}
	return ok
}

func (c *introspector) priorityLocked(key [sha256.Size]byte, now time.Time) bool {
	start, ok := c.hint[key]
	if ok && !within(start, now, introspectHintTTL) {
		delete(c.hint, key)
		return false
	}
	return ok
}

func (c *introspector) unknownFlightsLocked() int {
	n := 0
	for _, f := range c.flights {
		if !f.priority {
			n++
		}
	}
	return n
}

func (c *introspector) join(key [sha256.Size]byte, now time.Time) (f *flight, leader, cached, busy bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cachedLocked(key, now) {
		return nil, false, true, false
	}
	if f, ok := c.flights[key]; ok {
		return f, false, false, false
	}
	priority := c.priorityLocked(key, now)
	if len(c.flights) >= introspectMaxInflight ||
		(!priority && c.unknownFlightsLocked() >= introspectMaxInflight-introspectReserved) {
		return nil, false, false, true
	}
	if c.flights == nil {
		c.flights = map[[sha256.Size]byte]*flight{}
	}
	f = &flight{done: make(chan struct{}), priority: priority}
	c.flights[key] = f
	return f, true, false, false
}

func (c *introspector) finish(key [sha256.Size]byte, f *flight) {
	c.mu.Lock()
	delete(c.flights, key)
	c.mu.Unlock()
	close(f.done)
}

func (s *Server) introspectAdmin(ctx context.Context, given, dashboard string) bool {
	key := sha256.Sum256([]byte(given))
	if s.intro.cached(key, s.d.Now()) {
		return true
	}
	if s.intro.negative(key, s.d.Now()) {
		return false
	}
	target, ok := introspectURL(os.Getenv(introspectEnv))
	if !ok {
		s.d.Logf("openrig: plugin token check denied: %s is not a loopback URL", introspectEnv)
		return false
	}
	f, leader, cached, busy := s.intro.join(key, s.d.Now())
	switch {
	case cached:
		return true
	case busy:
		s.d.Logf("openrig: plugin token check denied: ssg dashboard answer fault: busy")
		return false
	case !leader:
		select {
		case <-f.done:
			return f.ok
		case <-ctx.Done():
			return false
		}
	}
	defer s.intro.finish(key, f)
	f.ok = s.leadQuestion(target, given, dashboard, key)
	return f.ok
}

func (s *Server) leadQuestion(target, given, dashboard string, key [sha256.Size]byte) bool {
	limit := introspectTimeout
	if s.d.IntrospectTimeout > 0 && s.d.IntrospectTimeout < limit {
		limit = s.d.IntrospectTimeout
	}
	start := s.d.Now()
	active, fault := s.intro.ask(context.Background(), target, given, dashboard, limit)
	if fault != "" {
		s.d.Logf("openrig: plugin token check denied: ssg dashboard answer fault: %s", fault)
		return false
	}
	if active {
		s.intro.remember(key, start, s.d.Now())
	} else {
		s.intro.rememberNegative(key, start, s.d.Now())
	}
	return active
}
