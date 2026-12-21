package otelexport

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var osHostnameSeam = os.Hostname

var httpTimeout = 2 * time.Second

const (
	envEndpoint = "SSG_OTEL_ENDPOINT"

	defaultInterval = 60 * time.Second

	maxRequestBody  = 4 * 1024 * 1024
	maxResponseBody = 4 * 1024

	metricsPath = "/v1/metrics"

	resourceServiceName = "ssg-serve"
	scopeName           = "github.com/sigmashakeinc/ssg-go/internal/otelexport"
)

type Metrics struct {
	LatencyBoundsMs   []float64
	Version           string
	LatencyByDecision map[string]LatencyHistogram
	RuleOutcomes      map[string]map[string]int64
	UptimeMs          int64
	Evals             int64
	Blocked           int64
	Forced            int64
	Ok                bool
	Native            bool
	Degraded          bool
}

type LatencyHistogram struct {
	Count   int64
	SumMs   float64
	Buckets []int64
}

type SnapshotFunc func() Metrics

type Stats struct {
	Exported uint64
	Dropped  uint64
	Rejected uint64
}

type Exporter struct {
	endpoint    string
	version     string
	hostname    string
	getSnapshot SnapshotFunc
	interval    time.Duration
	client      *http.Client

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	sending atomic.Bool

	exported atomic.Uint64
	dropped  atomic.Uint64
	rejected atomic.Uint64
}

func NewFromEnv(version string, getSnapshot SnapshotFunc) *Exporter {
	endpoint := strings.TrimSpace(os.Getenv(envEndpoint))
	if endpoint == "" {
		return &Exporter{}
	}
	hostname, err := osHostnameSeam()
	if err != nil {
		hostname = ""
	}
	return &Exporter{
		endpoint:    strings.TrimRight(endpoint, "/"),
		version:     version,
		hostname:    hostname,
		getSnapshot: getSnapshot,
		interval:    defaultInterval,
		client:      &http.Client{Timeout: httpTimeout},
		stopCh:      make(chan struct{}),
	}
}

func (e *Exporter) enabled() bool {
	return e != nil && e.endpoint != "" && e.getSnapshot != nil
}

func (e *Exporter) Start() {
	if !e.enabled() {
		return
	}
	e.wg.Add(1)
	go e.loop()
}

func (e *Exporter) Close() {
	if !e.enabled() {
		return
	}
	e.stopOnce.Do(func() { close(e.stopCh) })
	e.wg.Wait()
	e.safeTick()
}

func (e *Exporter) Stats() Stats {
	if e == nil {
		return Stats{}
	}
	return Stats{
		Exported: e.exported.Load(),
		Dropped:  e.dropped.Load(),
		Rejected: e.rejected.Load(),
	}
}

func (e *Exporter) loop() {
	defer e.wg.Done()
	ticker := time.NewTicker(e.interval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			e.safeTick()
		}
	}
}

func (e *Exporter) safeTick() {
	defer func() { _ = recover() }()
	e.tick()
}

func (e *Exporter) tick() {
	if !e.sending.CompareAndSwap(false, true) {
		return
	}
	defer e.sending.Store(false)
	e.export()
}

func (e *Exporter) export() {
	m := e.getSnapshot()
	if !m.Ok {
		return
	}

	body, ok := e.exportBody(m)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), httpTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint+metricsPath, bytes.NewReader(body))
	if err != nil {
		e.dropped.Add(1)
		return
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		e.dropped.Add(1)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e.dropped.Add(1)
		return
	}
	e.exported.Add(1)
	e.countRejected(respBody)
}

func (e *Exporter) exportBody(m Metrics) ([]byte, bool) {
	body, err := json.Marshal(buildPayload(e.version, e.hostname, m, time.Now()))
	if err != nil {
		e.dropped.Add(1)
		return nil, false
	}
	if len(body) > maxRequestBody {
		e.dropped.Add(1)
		return nil, false
	}
	return body, true
}

func (e *Exporter) countRejected(respBody []byte) {
	if len(respBody) == 0 {
		return
	}
	var parsed otlpExportResponse
	if json.Unmarshal(respBody, &parsed) != nil || parsed.PartialSuccess == nil {
		return
	}
	if n, err := strconv.ParseInt(parsed.PartialSuccess.RejectedDataPoints, 10, 64); err == nil && n > 0 {
		e.rejected.Add(uint64(n))
	}
}
