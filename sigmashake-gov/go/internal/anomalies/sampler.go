package anomalies

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/loopback"
)

const (
	DefaultNetDomainURL = "http://127.0.0.1:7949"
	DefaultEgressURL    = "http://127.0.0.1:8889"

	envNetURL    = "NETWORK_DOMAIN_URL"
	envNetAlias  = "SSG_NETWORK_DOMAIN_URL"
	envEgressURL = "EGRESS_ADMIN_URL"

	defaultInterval = 60 * time.Second
	defaultTimeout  = 2 * time.Second
	maxBody         = 64 << 10

	ringBucketS = 300
	ringCap     = 7 * 24 * 3600 / ringBucketS
)

type Config struct {
	NetDomainURL string
	EgressURL    string
	Interval     time.Duration
	Timeout      time.Duration
	Now          func() time.Time
}

func ConfigFromEnv(getenv func(string) string) Config {
	c := Config{NetDomainURL: getenv(envNetAlias), EgressURL: getenv(envEgressURL)}
	if c.NetDomainURL == "" {
		c.NetDomainURL = getenv(envNetURL)
	}
	return c
}

type slot struct {
	bucket int64
	val    float64
	ok     bool
}

type ring struct {
	slots [ringCap]slot
}

func (r *ring) add(bucket int64, delta float64) {
	s := &r.slots[bucket%ringCap]
	if !s.ok || s.bucket != bucket {
		*s = slot{bucket: bucket, ok: true}
	}
	s.val += delta
}

func (r *ring) get(bucket int64) (float64, bool) {
	s := &r.slots[bucket%ringCap]
	if !s.ok || s.bucket != bucket {
		return 0, false
	}
	return s.val, true
}

type metricSpec struct {
	name  string
	key   string
	label string
}

var (
	netDomainMetrics = []metricSpec{
		{"analyze", "network-domain:analyze", "Analyze calls"},
		{"human", "network-domain:human", "Human decisions"},
		{"errors", "network-domain:errors", "Lookup errors"},
	}
	egressMetrics = []metricSpec{
		{"total", "egress:total", "Egress requests"},
		{"blocked", "egress:blocked", "Egress blocked"},
		{"asked", "egress:asked", "Egress asked"},
	}
)

type metric struct {
	metricSpec
	ring *ring
}

type source struct {
	lane    string
	path    string
	base    *url.URL
	cfgErr  error
	parse   func([]byte) (map[string]int64, error)
	metrics []*metric

	status string
	since  int64
	prev   map[string]int64
}

type Sampler struct {
	interval time.Duration
	timeout  time.Duration
	now      func() time.Time
	client   *http.Client
	sources  []*source

	mu sync.Mutex

	runMu  sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewSampler(cfg Config) *Sampler {
	if cfg.Interval <= 0 {
		cfg.Interval = defaultInterval
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.NetDomainURL == "" {
		cfg.NetDomainURL = DefaultNetDomainURL
	}
	if cfg.EgressURL == "" {
		cfg.EgressURL = DefaultEgressURL
	}
	s := &Sampler{
		interval: cfg.Interval,
		timeout:  cfg.Timeout,
		now:      cfg.Now,
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:             nil,
				DialContext:       (&net.Dialer{Control: loopback.Control}).DialContext,
				DisableKeepAlives: true,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	s.sources = []*source{
		newSource(SourceNetworkDomain, cfg.NetDomainURL, "/v1/stats", parseNetDomain, netDomainMetrics),
		newSource(SourceEgress, cfg.EgressURL, "/api/stats", parseEgress, egressMetrics),
	}
	return s
}

func newSource(lane, base, path string, parse func([]byte) (map[string]int64, error), specs []metricSpec) *source {
	src := &source{lane: lane, path: path, parse: parse}
	src.base, src.cfgErr = loopback.Base(base)
	if src.cfgErr != nil {
		src.cfgErr = fmt.Errorf("anomalies: service URL: %w", src.cfgErr)
	}
	for _, sp := range specs {
		src.metrics = append(src.metrics, &metric{metricSpec: sp, ring: &ring{}})
	}
	return src
}

func parseNetDomain(b []byte) (map[string]int64, error) {
	var v struct {
		Lookups *struct {
			Live   *int64 `json:"live"`
			Cached *int64 `json:"cached"`
			Errors *int64 `json:"errors"`
		} `json:"lookups"`
		Decisions *struct {
			Human *int64 `json:"human"`
		} `json:"decisions"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	if v.Lookups == nil || v.Lookups.Live == nil || v.Lookups.Cached == nil || v.Lookups.Errors == nil ||
		v.Decisions == nil || v.Decisions.Human == nil {
		return nil, errors.New("anomalies: network-domain stats have an unexpected shape")
	}
	return map[string]int64{
		"analyze": *v.Lookups.Live + *v.Lookups.Cached,
		"human":   *v.Decisions.Human,
		"errors":  *v.Lookups.Errors,
	}, nil
}

func parseEgress(b []byte) (map[string]int64, error) {
	var v struct {
		Total   *int64 `json:"total"`
		Blocked *int64 `json:"blocked"`
		Asked   *int64 `json:"asked"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	if v.Total == nil || v.Blocked == nil || v.Asked == nil {
		return nil, errors.New("anomalies: egress stats have an unexpected shape")
	}
	return map[string]int64{"total": *v.Total, "blocked": *v.Blocked, "asked": *v.Asked}, nil
}

func (s *Sampler) fetch(ctx context.Context, src *source) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	u := *src.base
	u.Path = src.path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anomalies: %s answered %d", src.lane, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxBody {
		return nil, fmt.Errorf("anomalies: %s answer is too large", src.lane)
	}
	return b, nil
}

func (s *Sampler) sampleOnce(ctx context.Context, now time.Time) {
	for _, src := range s.sources {
		if src.cfgErr != nil {
			continue
		}
		var vals map[string]int64
		b, err := s.fetch(ctx, src)
		if err == nil {
			vals, err = src.parse(b)
		}
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		s.apply(src, now, vals, err)
		s.mu.Unlock()
	}
}

func (s *Sampler) apply(src *source, now time.Time, vals map[string]int64, err error) {
	if err != nil {
		src.status = StatusUnreachable
		src.prev = nil
		return
	}
	src.status = StatusOK
	if src.since == 0 {
		src.since = now.UnixMilli()
	}
	prev := src.prev
	src.prev = vals
	if prev == nil {
		return
	}
	for _, m := range src.metrics {
		if vals[m.name] < prev[m.name] {
			return
		}
	}
	bucket := now.Unix() / ringBucketS
	for _, m := range src.metrics {
		m.ring.add(bucket, float64(vals[m.name]-prev[m.name]))
	}
}

func (s *Sampler) Start(ctx context.Context) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, s.cancel = context.WithCancel(ctx)
	s.done = make(chan struct{})
	go s.loop(ctx, s.done)
}

func (s *Sampler) Stop() {
	s.runMu.Lock()
	cancel, done := s.cancel, s.done
	s.runMu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

func (s *Sampler) loop(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	s.sampleOnce(ctx, s.now())
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sampleOnce(ctx, s.now())
		}
	}
}

func (s *Sampler) Lanes(now time.Time, w Window) []Lane {
	buckets := w.Buckets(now)
	if s == nil {
		return []Lane{emptyLane(SourceNetworkDomain, buckets, netDomainMetrics), emptyLane(SourceEgress, buckets, egressMetrics)}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Lane, 0, len(s.sources))
	for _, src := range s.sources {
		out = append(out, src.buildLane(buckets, w))
	}
	return out
}

func (src *source) buildLane(buckets []int64, w Window) Lane {
	lane := Lane{Source: src.lane, Status: src.status, Series: make([]Series, 0, len(src.metrics))}
	switch {
	case src.cfgErr != nil:
		lane.Status = StatusUnreachable
	case lane.Status == "":
		lane.Status = StatusNoData
	}
	if src.since != 0 {
		since := src.since
		lane.HistorySince = &since
	}
	for _, m := range src.metrics {
		ser := nullSeries(m.key, m.label, buckets)
		for i, b := range buckets {
			if v, ok := m.ring.sum(b, w.Bucket); ok {
				ser.Points[i].V = val(v)
			}
		}
		lane.Series = append(lane.Series, ser)
	}
	return lane
}

func (r *ring) sum(start, length int64) (float64, bool) {
	var total float64
	var seen bool
	for b := start / ringBucketS; b < (start+length)/ringBucketS; b++ {
		if v, ok := r.get(b); ok {
			total += v
			seen = true
		}
	}
	return total, seen
}

func emptyLane(source string, buckets []int64, specs []metricSpec) Lane {
	lane := Lane{Source: source, Status: StatusNoData, Series: make([]Series, 0, len(specs))}
	for _, sp := range specs {
		lane.Series = append(lane.Series, nullSeries(sp.key, sp.label, buckets))
	}
	return lane
}
