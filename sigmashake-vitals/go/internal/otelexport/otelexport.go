package otelexport

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func putUint64(dst []byte, v uint64) {
	binary.BigEndian.PutUint64(dst, v)
}

var osHostnameSeam = os.Hostname

var httpTimeout = 2 * time.Second

const (
	envEndpoint = "OTEL_EXPORTER_OTLP_ENDPOINT"

	defaultInterval = 60 * time.Second

	maxRequestBody  = 4 * 1024 * 1024
	maxResponseBody = 4 * 1024

	metricsPath = "/v1/metrics"
	tracesPath  = "/v1/traces"

	resourceServiceName = "vitals"
	scopeName           = "github.com/sigmashakeinc/sigmashake-vitals/internal/otelexport"

	ringCap = 128
)

const (
	metricUptimeSeconds  = "vitals.uptime.seconds"
	metricSamplesTotal   = "vitals.samples.total"
	metricRiskEvalsTotal = "vitals.risk.evaluations.total"
	metricBandTransTotal = "vitals.band.transitions.total"
)

const (
	spanSampleSweep    = "vitals.sample.sweep"
	spanRiskScoring    = "vitals.risk.score"
	spanBandTransition = "vitals.band.transition"
)

type Stats struct {
	Exported     uint64
	Dropped      uint64
	Rejected     uint64
	SpansDropped uint64
}

type span struct {
	name       string
	traceID    [16]byte
	spanID     [8]byte
	startNanos int64
	endNanos   int64
	attrs      []otlpKeyValue
}

type Exporter struct {
	endpoint string
	version  string
	hostname string
	interval time.Duration
	client   *http.Client
	startAt  time.Time

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	sending atomic.Bool

	samplesTotal   atomic.Uint64
	riskEvalsTotal atomic.Uint64
	bandTransTotal atomic.Uint64

	exported     atomic.Uint64
	dropped      atomic.Uint64
	rejected     atomic.Uint64
	spansDropped atomic.Uint64

	spansMu sync.Mutex
	spans   []span
}

func NewFromEnv(version string) *Exporter {
	endpoint := strings.TrimSpace(os.Getenv(envEndpoint))
	if endpoint == "" {
		return &Exporter{}
	}
	hostname, err := osHostnameSeam()
	if err != nil {
		hostname = ""
	}
	return &Exporter{
		endpoint: strings.TrimRight(endpoint, "/"),
		version:  version,
		hostname: hostname,
		interval: defaultInterval,
		client:   &http.Client{Timeout: httpTimeout},
		stopCh:   make(chan struct{}),
	}
}

func (e *Exporter) enabled() bool {
	return e != nil && e.endpoint != ""
}

func (e *Exporter) Start() {
	if !e.enabled() {
		return
	}
	e.startAt = time.Now()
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
		Exported:     e.exported.Load(),
		Dropped:      e.dropped.Load(),
		Rejected:     e.rejected.Load(),
		SpansDropped: e.spansDropped.Load(),
	}
}

func (e *Exporter) IncSamplesCollected() {
	if !e.enabled() {
		return
	}
	e.samplesTotal.Add(1)
}

func (e *Exporter) IncRiskEvaluations() {
	if !e.enabled() {
		return
	}
	e.riskEvalsTotal.Add(1)
}

func (e *Exporter) IncBandTransition() {
	if !e.enabled() {
		return
	}
	e.bandTransTotal.Add(1)
}

func (e *Exporter) RecordSampleSweepSpan(start, end time.Time, ok bool) {
	if !e.enabled() {
		return
	}
	e.pushSpan(spanSampleSweep, start, end, []otlpKeyValue{
		strAttr("result", resultAttr(ok)),
	})
}

func (e *Exporter) RecordRiskScoringSpan(start, end time.Time, sessionCount int, topBand string) {
	if !e.enabled() {
		return
	}
	e.pushSpan(spanRiskScoring, start, end, []otlpKeyValue{
		intAttr("session_count", int64(sessionCount)),
		strAttr("top_band", allowedBand(topBand)),
	})
}

func (e *Exporter) RecordBandTransitionSpan(start, end time.Time, target, from, to string) {
	if !e.enabled() {
		return
	}
	e.pushSpan(spanBandTransition, start, end, []otlpKeyValue{
		strAttr("target", allowedBandTarget(target)),
		strAttr("band_from", allowedBand(from)),
		strAttr("band_to", allowedBand(to)),
	})
}

func (e *Exporter) pushSpan(name string, start, end time.Time, attrs []otlpKeyValue) {
	s := span{
		name:       name,
		startNanos: start.UnixNano(),
		endNanos:   end.UnixNano(),
		attrs:      attrs,
	}
	putUint64(s.traceID[0:8], rand.Uint64())
	putUint64(s.traceID[8:16], rand.Uint64())
	putUint64(s.spanID[0:8], rand.Uint64())

	e.spansMu.Lock()
	defer e.spansMu.Unlock()
	if len(e.spans) >= ringCap {
		e.spansDropped.Add(1)
		return
	}
	e.spans = append(e.spans, s)
}

func (e *Exporter) drainSpans() []span {
	e.spansMu.Lock()
	defer e.spansMu.Unlock()
	if len(e.spans) == 0 {
		return nil
	}
	out := e.spans
	e.spans = nil
	return out
}

func resultAttr(ok bool) string {
	if ok {
		return "ok"
	}
	return "error"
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
	now := time.Now()
	e.exportMetrics(now)
	e.exportTraces(now)
}

func (e *Exporter) exportMetrics(now time.Time) {
	payload := buildMetricsPayload(e.version, e.hostname, e.startAt, now,
		e.samplesTotal.Load(), e.riskEvalsTotal.Load(), e.bandTransTotal.Load())

	body, err := json.Marshal(payload)
	if err != nil {
		e.dropped.Add(1)
		return
	}
	if len(body) > maxRequestBody {
		e.dropped.Add(1)
		return
	}
	rejected, ok := e.post(e.endpoint+metricsPath, body, parseRejectedDataPoints)
	if !ok {
		return
	}
	e.exported.Add(1)
	if rejected > 0 {
		e.rejected.Add(uint64(rejected))
	}
}

func (e *Exporter) exportTraces(now time.Time) {
	spans := e.drainSpans()
	if len(spans) == 0 {
		return
	}

	payload := buildTracesPayload(e.version, e.hostname, spans)
	body, err := json.Marshal(payload)
	if err != nil {
		e.dropped.Add(1)
		return
	}
	if len(body) > maxRequestBody {
		e.dropped.Add(1)
		return
	}
	rejected, ok := e.post(e.endpoint+tracesPath, body, parseRejectedSpans)
	if !ok {
		return
	}
	e.exported.Add(1)
	if rejected > 0 {
		e.rejected.Add(uint64(rejected))
	}
}

func (e *Exporter) post(url string, body []byte, parseRejected func([]byte) int64) (int64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), httpTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		e.dropped.Add(1)
		return 0, false
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		e.dropped.Add(1)
		return 0, false
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e.dropped.Add(1)
		return 0, false
	}
	if len(respBody) == 0 {
		return 0, true
	}
	return parseRejected(respBody), true
}

func parseRejectedDataPoints(body []byte) int64 {
	var parsed otlpExportResponse
	if json.Unmarshal(body, &parsed) != nil || parsed.PartialSuccess == nil {
		return 0
	}
	n, err := strconv.ParseInt(parsed.PartialSuccess.RejectedDataPoints, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func parseRejectedSpans(body []byte) int64 {
	var parsed otlpTracesExportResponse
	if json.Unmarshal(body, &parsed) != nil || parsed.PartialSuccess == nil {
		return 0
	}
	n, err := strconv.ParseInt(parsed.PartialSuccess.RejectedSpans, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func allowedBand(s string) string {
	switch s {
	case "ok", "watch", "risk", "critical", "storm":
		return s
	default:
		return "other"
	}
}

func allowedBandTarget(s string) string {
	switch s {
	case "session", "fork":
		return s
	default:
		return "other"
	}
}
