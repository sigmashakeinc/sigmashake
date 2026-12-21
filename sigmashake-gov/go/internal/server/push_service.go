package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/remote"
)

const (
	pushQueueSize    = 64
	pushSendTimeout  = 15 * time.Second
	pushHostCacheTTL = 5 * time.Minute
	pushKeyGrace     = 30 * time.Second
	pushLiveTTL      = 2 * time.Second
)

var (
	pushHostInfoFn   = pushDiscoverHost
	pushStopWait     = 3 * time.Second
	pushPollInterval = 5 * time.Second
)

type pushHost struct{ Label, URL string }

func pushDiscoverHost() (pushHost, error) {
	info, err := remote.Discover()
	if err != nil {
		return pushHost{}, err
	}
	return pushHost{Label: info.Label(), URL: info.BaseURL()}, nil
}

type pushRow struct {
	ID, Title, State, Key string
	Approve               string
	Tool                  string
}

type pushJob struct {
	Key, Session, Title, State, Approve string
	Tool                                string
}

func pushApproveKind(a *attentionApprove) string {
	if a == nil {
		return ""
	}
	switch a.Kind {
	case approveSSGAsk, approveHeldOnce:
		return a.Kind
	}
	return ""
}

func pushRowsOf(sessions []attentionSession) []pushRow {
	rows := make([]pushRow, 0, len(sessions))
	for _, s := range sessions {
		rows = append(rows, pushRow{ID: s.ID, Title: s.Title, State: s.State, Key: s.AttentionKey, Approve: pushApproveKind(s.Approve), Tool: s.pushTool})
	}
	return rows
}

type pushService struct {
	store  *pushStore
	sender *apnsSender
	tick   <-chan time.Time
	jobs   chan pushJob
	now    func() time.Time

	mu      sync.Mutex
	active  map[string]time.Time
	hostVal pushHost
	hostAt  time.Time
	hostLog string
	liveAt  time.Time
	liveGen uint64
	liveVal bool
	running bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func newPushService(store *pushStore, sender *apnsSender) *pushService {
	return &pushService{store: store, sender: sender, jobs: make(chan pushJob, pushQueueSize), now: time.Now, active: map[string]time.Time{}}
}

func newProductionPushService() *pushService {
	store := newPushStore(func() string {
		if pushAPNSDir() == "" {
			return ""
		}
		return config.Path("push-devices.json")
	})
	return newPushService(store, newProductionAPNSSender())
}

func (p *pushService) observe(rows []pushRow) []pushJob {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	var jobs []pushJob
	for _, r := range rows {
		if r.Key == "" || (r.State != attnApproval && r.State != attnInput) {
			continue
		}
		if _, seen := p.active[r.Key]; !seen {
			jobs = append(jobs, pushJob{Key: r.Key, Session: r.ID, Title: r.Title, State: r.State, Approve: r.Approve, Tool: r.Tool})
		}
		p.active[r.Key] = now
	}
	for k, last := range p.active {
		if now.Sub(last) > pushKeyGrace {
			delete(p.active, k)
		}
	}
	return jobs
}

func (p *pushService) hasDevices() bool {
	gen := p.store.gen.Load()
	p.mu.Lock()
	if !p.liveAt.IsZero() && p.liveGen == gen && p.now().Sub(p.liveAt) < pushLiveTTL {
		v := p.liveVal
		p.mu.Unlock()
		return v
	}
	p.mu.Unlock()
	v := len(p.store.Live(pushGrantFP())) > 0
	p.mu.Lock()
	p.liveAt, p.liveGen, p.liveVal = p.now(), p.store.gen.Load(), v
	p.mu.Unlock()
	return v
}

func (p *pushService) notify(rows []pushRow) {
	jobs := p.observe(rows)
	if len(jobs) == 0 || !remoteEnabledFn() || !p.hasDevices() {
		return
	}
	for _, j := range jobs {
		select {
		case p.jobs <- j:
		default:
			log.Printf("[push] queue full: alert dropped")
		}
	}
}

func (p *pushService) host() (pushHost, error) {
	p.mu.Lock()
	if p.hostVal.URL != "" && p.now().Sub(p.hostAt) < pushHostCacheTTL {
		h := p.hostVal
		p.mu.Unlock()
		return h, nil
	}
	p.mu.Unlock()
	h, err := pushHostInfoFn()
	if err != nil || h.URL == "" {
		return pushHost{}, err
	}
	p.mu.Lock()
	p.hostVal, p.hostAt, p.hostLog = h, p.now(), ""
	p.mu.Unlock()
	return h, nil
}

func (p *pushService) noteNoHost(err error) {
	reason := "no URL"
	if err != nil {
		reason = err.Error()
	}
	p.mu.Lock()
	seen := p.hostLog == reason
	p.hostLog = reason
	p.mu.Unlock()
	if !seen {
		p.sender.logf("[push] no remote URL for this host: no alert sent")
	}
}

func pushCategory(approve string) string {
	switch approve {
	case approveSSGAsk:
		return "ATTN_ASK"
	case approveHeldOnce:
		return "ATTN_HELD"
	}
	return "ATTN_OPEN"
}

func pushStateWord(state string) string {
	if state == attnInput {
		return "Needs input"
	}
	return "Needs approval"
}

func pushBodyOf(j pushJob) string {
	word := pushStateWord(j.State)
	if j.Approve != approveSSGAsk && j.Approve != approveHeldOnce {
		return word
	}
	if tool := attentionClean(j.Tool, attentionLabelMax); tool != "" {
		return word + " · " + tool
	}
	return word
}

type pushMsg struct {
	APS pushMsgAPS `json:"aps"`
	SSG pushMsgSSG `json:"ssg"`
}

type pushMsgAPS struct {
	Alert    pushMsgAlert `json:"alert"`
	Category string       `json:"category"`
	ThreadID string       `json:"thread-id"`
	Sound    string       `json:"sound"`
}

type pushMsgAlert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type pushMsgSSG struct {
	HostURL string `json:"hostURL"`
	Session string `json:"session"`
	Key     string `json:"key"`
}

func pushMsgOf(h pushHost, j pushJob) pushMsg {
	label := attentionClean(h.Label, attentionLabelMax)
	title := attentionClean(j.Title, attentionSummaryMax)
	if title == "" {
		title = "Session"
	}
	return pushMsg{
		APS: pushMsgAPS{
			Alert:    pushMsgAlert{Title: attentionClean(label+" · "+title, attentionSummaryMax), Body: pushBodyOf(j)},
			Category: pushCategory(j.Approve), ThreadID: label, Sound: "default",
		},
		SSG: pushMsgSSG{HostURL: h.URL, Session: j.Session, Key: j.Key},
	}
}

func pushCollapseID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:32]
}

func (p *pushService) pushReady() (*apnsConfig, bool) {
	if !remoteEnabledFn() {
		return nil, false
	}
	return p.sender.config()
}

func (p *pushService) deliver(ctx context.Context, j pushJob) {
	cfg, ok := p.pushReady()
	if !ok {
		return
	}
	devs := p.store.Live(pushGrantFP())
	if len(devs) == 0 {
		return
	}
	host, err := p.host()
	if err != nil || host.URL == "" {
		p.noteNoHost(err)
		return
	}
	body, err := json.Marshal(pushMsgOf(host, j))
	if err != nil {
		return
	}
	collapse := pushCollapseID(j.Key)
	for _, d := range devs {
		if ctx.Err() != nil {
			return
		}
		p.sendOne(ctx, cfg, d, collapse, body)
	}
}

func (p *pushService) sendOne(ctx context.Context, cfg *apnsConfig, d pushDevice, collapse string, body []byte) {
	sendCtx, cancel := context.WithTimeout(ctx, pushSendTimeout)
	defer cancel()
	switch p.sender.send(sendCtx, cfg, d, collapse, body) {
	case apnsDropToken:
		p.store.DeleteToken(d.Token)
	}
}

func (p *pushService) Start(poll func(context.Context)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.running = cancel, true
	p.wg.Add(2)
	go func() {
		defer p.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case j := <-p.jobs:
				p.deliver(ctx, j)
			}
		}
	}()
	go func() {
		defer p.wg.Done()
		p.pollLoop(ctx, poll)
	}()
}

func (p *pushService) pollLoop(ctx context.Context, poll func(context.Context)) {
	tick := p.tick
	if tick == nil {
		t := time.NewTicker(pushPollInterval)
		defer t.Stop()
		tick = t.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			if poll == nil || !remoteEnabledFn() || !p.hasDevices() {
				continue
			}
			poll(ctx)
		}
	}
}

func (p *pushService) Running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running
}

func (p *pushService) Stop() bool {
	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return true
	}
	cancel := p.cancel
	p.running = false
	p.mu.Unlock()
	cancel()
	done := make(chan struct{})
	go func() { p.wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(pushStopWait):
		log.Printf("[push] sender still busy at shutdown (continuing)")
		return false
	}
}

type pushHolder struct {
	once sync.Once
	v    *pushService
}

func (h *pushHolder) get() *pushService {
	h.once.Do(func() { h.v = newProductionPushService() })
	return h.v
}

func (h *pushHolder) set(s *pushService) {
	h.once.Do(func() {})
	h.v = s
}

func (r *Router) pushSvc() *pushService { return r.push.get() }

func (r *Router) pushNotify(sessions []attentionSession) {
	r.pushSvc().notify(pushRowsOf(sessions))
}

func (r *Router) startPushOutsideTests() {
	if testing.Testing() {
		return
	}
	r.pushSvc().Start(func(ctx context.Context) { r.buildAttention(ctx) })
}

func (r *Router) stopPush() {
	if r != nil {
		r.pushSvc().Stop()
	}
}
