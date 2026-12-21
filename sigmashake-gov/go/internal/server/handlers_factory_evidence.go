package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	factoryStageHealthy     = "healthy"
	factoryStageDegraded    = "degraded"
	factoryStageDetected    = "detected"
	factoryStageNotDetected = "not-detected"
	factoryStageFail        = "fail"

	factoryCheckOK          = "ok"
	factoryCheckDegraded    = "degraded"
	factoryCheckUnavailable = "unavailable"
	factoryCheckFail        = "fail"
	factoryCheckUnknown     = "unknown"
)

var (
	factoryProcSelfCgroup = "/proc/self/cgroup"
	factorySystemdUserDir string
	factoryBoardHost      = factoryNoBoardHost
)

func factoryNoBoardHost() string { return "" }

const (
	factoryJSONReadCap   = 256 << 10
	factoryFetchMaxHops  = 3
	factoryErrBackoffMax = 30 * time.Second
)

var (
	errFactoryPending     = errors.New("probe pending")
	errFactoryTimeout     = errors.New("timeout")
	errFactoryPanic       = errors.New("probe panic")
	errFactoryURLRefused  = errors.New("url refused")
	errFactoryRedirect    = errors.New("redirect refused")
	errFactoryUnreachable = errors.New("unreachable")
	errFactoryBadJSON     = errors.New("bad json")
)

const (
	factorySourceFresh = "fresh"
	factorySourceStale = "stale"
	factorySourceNone  = "none"
)

type factoryTTLResult[T any] struct {
	Value  T
	Source string
	Age    time.Duration
	Err    error
	Capped bool
	Note   string
}

type factoryTTL[T any] struct {
	ttl      time.Duration
	maxStale time.Duration
	deadline time.Duration
	now      func() time.Time
	build    func(ctx context.Context) (T, error)

	mu        sync.Mutex
	val       T
	has       bool
	at        time.Time
	lastErr   error
	lastErrAt time.Time
	flight    chan struct{}
}

func newFactoryTTL[T any](ttl, maxStale time.Duration, build func(ctx context.Context) (T, error)) *factoryTTL[T] {
	return &factoryTTL[T]{ttl: ttl, maxStale: maxStale, now: time.Now, build: build}
}

type factoryTTLKey struct {
	r    *Router
	name string
	typ  reflect.Type
}

var factoryTTLCaches sync.Map

func factoryTTLFor[T any](r *Router, name string, ttl, maxStale, deadline time.Duration, build func(ctx context.Context) (T, error)) *factoryTTL[T] {
	key := factoryTTLKey{r, name, reflect.TypeOf((*T)(nil))}
	if v, ok := factoryTTLCaches.Load(key); ok {
		return v.(*factoryTTL[T])
	}
	c := newFactoryTTL(ttl, maxStale, build)
	c.deadline = deadline
	v, _ := factoryTTLCaches.LoadOrStore(key, c)
	return v.(*factoryTTL[T])
}

func (c *factoryTTL[T]) Get(ctx context.Context, wait time.Duration) factoryTTLResult[T] {
	c.mu.Lock()
	res, done, answered := c.getLocked(ctx)
	c.mu.Unlock()
	if answered {
		return res
	}

	finished := false
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
		finished = true
	case <-timer.C:
	case <-ctx.Done():
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.has {
		return factoryTTLResult[T]{Value: c.val, Source: factorySourceFresh, Age: c.now().Sub(c.at)}
	}
	res = factoryTTLResult[T]{Source: factorySourceNone, Err: errFactoryPending}
	if finished && c.lastErr != nil {
		res.Err = c.lastErr
	}
	return res
}

func (c *factoryTTL[T]) getLocked(ctx context.Context) (res factoryTTLResult[T], done chan struct{}, answered bool) {
	now := c.now()
	age := now.Sub(c.at)
	c.expireLocked(age)
	if c.has && age < c.ttl {
		return factoryTTLResult[T]{Value: c.val, Source: factorySourceFresh, Age: age}, nil, true
	}
	done = c.refreshLocked(ctx, now)
	if c.has {
		return c.staleLocked(age), nil, true
	}
	if done == nil {
		return factoryTTLResult[T]{Source: factorySourceNone, Err: c.lastErr}, nil, true
	}
	return res, done, false
}

func (c *factoryTTL[T]) expireLocked(age time.Duration) {
	if c.has && age >= c.ttl && (c.maxStale <= 0 || age > c.maxStale) {
		var zero T
		c.val, c.has = zero, false
	}
}

func (c *factoryTTL[T]) refreshLocked(ctx context.Context, now time.Time) chan struct{} {
	done := c.flight
	if done == nil && (c.lastErr == nil || now.Sub(c.lastErrAt) >= c.backoff()) {
		done = c.startLocked(ctx)
	}
	return done
}

func (c *factoryTTL[T]) backoff() time.Duration {
	if c.ttl < factoryErrBackoffMax {
		return c.ttl
	}
	return factoryErrBackoffMax
}

func (c *factoryTTL[T]) staleLocked(age time.Duration) factoryTTLResult[T] {
	res := factoryTTLResult[T]{
		Value: c.val, Source: factorySourceStale, Age: age,
		Capped: age > 2*c.ttl, Note: "stale " + factoryAgeText(age),
	}
	if c.lastErr != nil {
		res.Err = c.lastErr
		res.Capped = true
		res.Note += ", last error " + c.lastErr.Error()
	}
	return res
}

func (c *factoryTTL[T]) startLocked(reqCtx context.Context) chan struct{} {
	done := make(chan struct{})
	c.flight = done
	d := c.deadline
	if d <= 0 {
		d = factoryProbeTimeout
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(reqCtx), d)
	go func() {
		defer cancel()
		v, err := c.runBuild(ctx)
		c.mu.Lock()
		switch {
		case err == nil:
			c.val, c.has, c.at, c.lastErr = v, true, c.now(), nil
		case errors.Is(err, context.Canceled):
		case errors.Is(err, context.DeadlineExceeded):
			c.lastErr, c.lastErrAt = errFactoryTimeout, c.now()
		default:
			c.lastErr, c.lastErrAt = err, c.now()
		}
		c.flight = nil
		c.mu.Unlock()
		close(done)
	}()
	return done
}

func (c *factoryTTL[T]) runBuild(ctx context.Context) (T, error) {
	type out struct {
		v   T
		err error
	}
	ch := make(chan out, 1)
	go func() {
		defer func() {
			if recover() != nil {
				ch <- out{err: errFactoryPanic}
			}
		}()
		v, err := c.build(ctx)
		ch <- out{v, err}
	}()
	select {
	case o := <-ch:
		return o.v, o.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

func factoryURLAllowed(u *url.URL) bool {
	switch u.Scheme {
	case "https":
		return u.Hostname() != ""
	case "http":
		h := u.Hostname()
		if ip := net.ParseIP(h); h == "localhost" || (ip != nil && ip.IsLoopback()) {
			return true
		}
		board := factoryBoardHost()
		return board != "" && strings.EqualFold(u.Host, board)
	}
	return false
}

func factoryCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > factoryFetchMaxHops ||
		req.URL.Host != via[0].URL.Host ||
		(via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https") ||
		!factoryURLAllowed(req.URL) {
		return errFactoryRedirect
	}
	return nil
}

func factoryFetchJSON(ctx context.Context, rawURL string, capBytes int64, out any) (int, error) {
	code, data, err := factoryFetchBody(ctx, rawURL, capBytes, nil)
	if err != nil || code < 200 || code > 299 {
		return code, err
	}
	if json.Unmarshal(data, out) != nil {
		return code, errFactoryBadJSON
	}
	return code, nil
}

func factoryFetchBody(ctx context.Context, rawURL string, capBytes int64, hdr map[string]string) (int, []byte, error) {
	u, perr := url.Parse(rawURL)
	req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if perr != nil || rerr != nil || !factoryURLAllowed(u) {
		return 0, nil, errFactoryURLRefused
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	client := *factoryHTTPClient
	client.CheckRedirect = factoryCheckRedirect
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, factoryFetchErr(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, capBytes+1))
	switch {
	case err != nil:
		return resp.StatusCode, nil, factoryFetchErr(ctx, err)
	case int64(len(data)) > capBytes:
		return resp.StatusCode, nil, errFactoryTooLarge
	}
	return resp.StatusCode, data, nil
}

func factoryFetchErr(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, errFactoryRedirect):
		return errFactoryRedirect
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errFactoryTimeout
	}
	return errFactoryUnreachable
}

type factoryFileMemo[T any] struct {
	mu    sync.Mutex
	path  string
	mtime time.Time
	size  int64
	val   T
	has   bool
}

func (m *factoryFileMemo[T]) load(path string, read func() (T, error)) (T, error) {
	var zero T
	fi, err := os.Stat(path)
	if err != nil {
		return zero, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.has && m.path == path && m.size == fi.Size() && m.mtime.Equal(fi.ModTime()) {
		return m.val, nil
	}
	v, err := read()
	if err != nil {
		return zero, err
	}
	m.path, m.size, m.mtime, m.val, m.has = path, fi.Size(), fi.ModTime(), v, true
	return v, nil
}

func factoryAgeText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(max(int(d/time.Second), 0)) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

func factorySlugPart(prefix string, items []string) string {
	if len(items) == 0 {
		return ""
	}
	return factoryPipelineBoundedDetail(prefix, items)
}

func factoryJoinDetail(parts ...string) string {
	kept := parts[:0]
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	d := strings.Join(kept, "; ")
	if len(d) > factoryPipelineDetailCap {
		cut := factoryPipelineDetailCap - 3
		for cut > 0 && !utf8.RuneStart(d[cut]) {
			cut--
		}
		d = d[:cut] + "..."
	}
	return d
}
