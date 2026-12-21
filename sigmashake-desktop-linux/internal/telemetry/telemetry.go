package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxBufferedEvents = 256
	flushThreshold    = 64
	flushInterval     = 5 * time.Second
	requestTimeout    = 2 * time.Second
	maxResponseBytes  = 4 << 10
	maxRequestBytes   = 4 << 20
	serviceName       = "sigmashake-desktop-linux"
)

type EventName uint8

const (
	Other EventName = iota
	AppStart
	AppStop
	DaemonAdopted
	DaemonSpawned
	DaemonUnhealthy
	UpdateCheck
)

type Event struct {
	appVersion    string
	os            string
	uptimeS       int64
	event         EventName
	daemonHealthy bool
}

func NewEvent(name EventName, appVersion string, uptimeS int64, daemonHealthy bool) Event {
	return normalizedEvent(Event{
		event:         name,
		appVersion:    appVersion,
		uptimeS:       uptimeS,
		daemonHealthy: daemonHealthy,
	})
}

type Snapshot struct {
	Exported uint64
	Dropped  uint64
	Rejected uint64
}

var (
	globalMu sync.Mutex
	global   *batcher
	counters struct {
		exported atomic.Uint64
		dropped  atomic.Uint64
		rejected atomic.Uint64
	}
)

func Init(appVersion ...string) {
	endpoint := strings.TrimSpace(os.Getenv("SSG_OTEL_ENDPOINT"))
	if endpoint == "" {
		return
	}
	if !validEndpoint(endpoint) {
		log.Printf("telemetry: SSG_OTEL_ENDPOINT refused (needs https, or http on loopback; no user info; no link-local or unspecified address)")
		return
	}
	version := "unknown"
	if len(appVersion) != 0 {
		version = validVersion(appVersion[0])
	}

	globalMu.Lock()
	if global != nil {
		globalMu.Unlock()
		return
	}
	resetCounters()
	b := newBatcher(endpoint, flushInterval, flushThreshold, &http.Client{Timeout: requestTimeout, CheckRedirect: refuseRedirect})
	b.version = version
	global = b
	globalMu.Unlock()

	b.append(queuedEvent{event: NewEvent(AppStart, version, 0, false), at: time.Now()})
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Hostname() == "" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	if blockedIP(ip) {
		return false
	}
	return schemeAllowsHost(u.Scheme, u.Hostname(), ip)
}

func blockedIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
}

func schemeAllowsHost(scheme, host string, ip net.IP) bool {
	switch scheme {
	case "https":
		return true
	case "http":
		return host == "localhost" || (ip != nil && ip.IsLoopback())
	}
	return false
}

func Emit(event Event) {
	globalMu.Lock()
	b := global
	globalMu.Unlock()
	if b == nil {
		return
	}
	b.append(queuedEvent{event: normalizedEvent(event), at: time.Now()})
}

func Close(ctx context.Context) {
	globalMu.Lock()
	b := global
	global = nil
	globalMu.Unlock()
	if b == nil {
		return
	}

	uptime := int64(time.Since(b.started).Seconds())
	stopEvent := queuedEvent{event: NewEvent(AppStop, b.appVersion(), uptime, false), at: time.Now()}
	b.seal(&stopEvent)
	drainCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	b.close(drainCtx)
}

func Stats() Snapshot {
	return Snapshot{
		Exported: counters.exported.Load(),
		Dropped:  counters.dropped.Load(),
		Rejected: counters.rejected.Load(),
	}
}

type queuedEvent struct {
	event Event
	at    time.Time
}

type batcher struct {
	endpoint  string
	client    *http.Client
	interval  time.Duration
	threshold int
	started   time.Time
	version   string

	mu     sync.Mutex
	buffer []queuedEvent
	sealed bool

	flushCh chan struct{}
	stopCh  chan struct{}
	doneCh  chan struct{}
	stop    sync.Once
}

func newBatcher(endpoint string, interval time.Duration, threshold int, client *http.Client) *batcher {
	b := &batcher{
		endpoint:  strings.TrimRight(endpoint, "/") + "/v1/logs",
		client:    client,
		interval:  interval,
		threshold: threshold,
		started:   time.Now(),
		version:   "unknown",
		buffer:    make([]queuedEvent, 0, maxBufferedEvents),
		flushCh:   make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}
	go b.run()
	return b
}

func (b *batcher) append(event queuedEvent) {
	b.mu.Lock()
	if b.sealed {
		b.mu.Unlock()
		counters.dropped.Add(1)
		return
	}
	if len(b.buffer) == maxBufferedEvents {
		b.mu.Unlock()
		counters.dropped.Add(1)
		return
	}
	b.buffer = append(b.buffer, event)
	shouldFlush := len(b.buffer) >= b.threshold
	b.mu.Unlock()

	if shouldFlush {
		select {
		case b.flushCh <- struct{}{}:
		default:
		}
	}
}

func (b *batcher) run() {
	defer func() {
		if recover() != nil {
			b.dropBuffered()
		}
		close(b.doneCh)
	}()
	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			b.flush()
		case <-b.flushCh:
			b.flush()
		case <-b.stopCh:
			b.flush()
			return
		}
	}
}

func (b *batcher) close(ctx context.Context) {
	b.seal(nil)
	b.stop.Do(func() { close(b.stopCh) })
	select {
	case <-b.doneCh:
	case <-ctx.Done():
	}
}

func (b *batcher) seal(final *queuedEvent) {
	b.mu.Lock()
	if b.sealed {
		b.mu.Unlock()
		return
	}
	if final != nil {
		if len(b.buffer) == maxBufferedEvents {
			counters.dropped.Add(1)
		} else {
			b.buffer = append(b.buffer, *final)
		}
	}
	b.sealed = true
	b.mu.Unlock()
}

func (b *batcher) flush() {
	b.mu.Lock()
	batch := b.buffer
	b.buffer = make([]queuedEvent, 0, maxBufferedEvents)
	b.mu.Unlock()
	if len(batch) == 0 {
		return
	}
	defer func() {
		if recover() != nil {
			counters.dropped.Add(uint64(len(batch)))
		}
	}()

	responseBody, ok := b.postBatch(batch)
	if !ok {
		counters.dropped.Add(uint64(len(batch)))
		return
	}

	rejected := rejectedCount(responseBody)
	if rejected > uint64(len(batch)) {
		rejected = uint64(len(batch))
	}
	counters.rejected.Add(rejected)
	counters.exported.Add(uint64(len(batch)) - rejected)
}

func (b *batcher) postBatch(batch []queuedEvent) ([]byte, bool) {
	body, err := marshalPayload(batch)
	if err != nil || len(body) > maxRequestBytes {
		return nil, false
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, b.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if readErr != nil || resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, false
	}
	return responseBody, true
}

func (b *batcher) dropBuffered() {
	b.mu.Lock()
	n := len(b.buffer)
	b.buffer = nil
	b.mu.Unlock()
	counters.dropped.Add(uint64(n))
}

func (b *batcher) appVersion() string {
	return b.version
}

type otlpPayload struct {
	ResourceLogs []resourceLogs `json:"resourceLogs"`
}

type resourceLogs struct {
	Resource  resource    `json:"resource"`
	ScopeLogs []scopeLogs `json:"scopeLogs"`
}

type resource struct {
	Attributes []attribute `json:"attributes"`
}

type scopeLogs struct {
	Scope      scope       `json:"scope"`
	LogRecords []logRecord `json:"logRecords"`
}

type scope struct {
	Name string `json:"name"`
}

type logRecord struct {
	TimeUnixNano   string      `json:"timeUnixNano"`
	SeverityNumber int         `json:"severityNumber"`
	Attributes     []attribute `json:"attributes"`
}

type attribute struct {
	Key   string   `json:"key"`
	Value anyValue `json:"value"`
}

type anyValue struct {
	StringValue *string `json:"stringValue,omitempty"`
	IntValue    *string `json:"intValue,omitempty"`
	BoolValue   *bool   `json:"boolValue,omitempty"`
}

func marshalPayload(batch []queuedEvent) ([]byte, error) {
	groups := make([]resourceLogs, 0, 1)
	groupIndex := make(map[string]int)
	for _, queued := range batch {
		version := queued.event.appVersion
		index, ok := groupIndex[version]
		if !ok {
			index = len(groups)
			groupIndex[version] = index
			groups = append(groups, resourceLogs{
				Resource: resource{Attributes: []attribute{
					stringAttribute("service.name", serviceName),
					stringAttribute("service.version", version),
				}},
				ScopeLogs: []scopeLogs{{Scope: scope{Name: serviceName}}},
			})
		}
		e := queued.event
		groups[index].ScopeLogs[0].LogRecords = append(groups[index].ScopeLogs[0].LogRecords, logRecord{
			TimeUnixNano:   strconv.FormatInt(queued.at.UnixNano(), 10),
			SeverityNumber: 9,
			Attributes: []attribute{
				stringAttribute("event", eventString(e.event)),
				stringAttribute("app.version", e.appVersion),
				stringAttribute("os", e.os),
				intAttribute("uptime_s", e.uptimeS),
				boolAttribute("daemon.healthy", e.daemonHealthy),
			},
		})
	}
	return json.Marshal(otlpPayload{ResourceLogs: groups})
}

func stringAttribute(key, value string) attribute {
	return attribute{Key: key, Value: anyValue{StringValue: &value}}
}

func intAttribute(key string, value int64) attribute {
	encoded := strconv.FormatInt(value, 10)
	return attribute{Key: key, Value: anyValue{IntValue: &encoded}}
}

func boolAttribute(key string, value bool) attribute {
	return attribute{Key: key, Value: anyValue{BoolValue: &value}}
}

func rejectedCount(body []byte) uint64 {
	if len(body) == 0 {
		return 0
	}
	var response struct {
		PartialSuccess struct {
			Rejected json.RawMessage `json:"rejectedLogRecords"`
		} `json:"partialSuccess"`
	}
	if json.Unmarshal(body, &response) != nil || len(response.PartialSuccess.Rejected) == 0 {
		return 0
	}
	var text string
	if json.Unmarshal(response.PartialSuccess.Rejected, &text) == nil {
		value, _ := strconv.ParseUint(text, 10, 64)
		return value
	}
	var value uint64
	_ = json.Unmarshal(response.PartialSuccess.Rejected, &value)
	return value
}

func eventString(name EventName) string {
	switch name {
	case AppStart:
		return "app_start"
	case AppStop:
		return "app_stop"
	case DaemonAdopted:
		return "daemon_adopted"
	case DaemonSpawned:
		return "daemon_spawned"
	case DaemonUnhealthy:
		return "daemon_unhealthy"
	case UpdateCheck:
		return "update_check"
	default:
		return "other"
	}
}

func normalizedEventName(name EventName) EventName {
	switch name {
	case AppStart, AppStop, DaemonAdopted, DaemonSpawned, DaemonUnhealthy, UpdateCheck:
		return name
	default:
		return Other
	}
}

func normalizedEvent(event Event) Event {
	event.event = normalizedEventName(event.event)
	event.appVersion = validVersion(event.appVersion)
	event.os = runtime.GOOS
	if event.uptimeS < 0 {
		event.uptimeS = 0
	}
	return event
}

func validVersion(version string) string {
	if len(version) == 0 || len(version) > 64 {
		return "unknown"
	}
	if version[0] == 'v' {
		version = version[1:]
	}
	parts := strings.SplitN(version, "+", 2)
	coreAndPre := strings.SplitN(parts[0], "-", 2)
	core := strings.Split(coreAndPre[0], ".")
	if len(core) != 3 {
		return "unknown"
	}
	for _, part := range core {
		if !digits(part) {
			return "unknown"
		}
	}
	for _, suffix := range append(coreAndPre[1:], parts[1:]...) {
		if !validSuffix(suffix) {
			return "unknown"
		}
	}
	return version
}

func isSuffixRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-'
}

func validSuffix(suffix string) bool {
	if suffix == "" {
		return false
	}
	for _, r := range suffix {
		if !isSuffixRune(r) {
			return false
		}
	}
	return true
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func resetCounters() {
	counters.exported.Store(0)
	counters.dropped.Store(0)
	counters.rejected.Store(0)
}
