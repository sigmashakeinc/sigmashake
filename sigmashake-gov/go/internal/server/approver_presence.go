package server

import (
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const approverQuietCooldown = 10 * time.Minute

const approverPollWindow = 30 * time.Second

var discordApproversActive atomic.Int32

var discordStartPending atomic.Int32

type approverPresence struct {
	mu           sync.Mutex
	unansweredAt time.Time
	decidedAt    time.Time
	polledAt     time.Time
	pollStart    time.Time
	activeAt     atomic.Int64
}

const presenceHeader = "X-SSG-Visible"

func isDashboardActivity(req *http.Request, plugin browserPluginPrincipal) bool {
	return plugin.ID == "" &&
		strings.HasPrefix(req.URL.Path, "/api/") &&
		req.Header.Get("Sec-Fetch-Site") != "" &&
		req.Header.Get(presenceHeader) == "1"
}

func (a *approverPresence) noteActivity(now time.Time) {
	a.activeAt.Store(now.UnixNano())
}

func (a *approverPresence) activity() time.Time {
	if ns := a.activeAt.Load(); ns != 0 {
		return time.Unix(0, ns)
	}
	return time.Time{}
}

func (a *approverPresence) notePoll(now time.Time) {
	a.mu.Lock()
	if now.Sub(a.polledAt) > approverPollWindow {
		a.pollStart = now
	}
	a.polledAt = now
	a.mu.Unlock()
}

func (a *approverPresence) poller(now time.Time) (bool, time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.polledAt.IsZero() || now.Sub(a.polledAt) > approverPollWindow {
		return false, time.Time{}
	}
	return true, a.pollStart
}

func (a *approverPresence) noteUnanswered(now time.Time) {
	a.mu.Lock()
	a.unansweredAt = now
	a.mu.Unlock()
}

func (a *approverPresence) noteDecision(now time.Time) {
	a.mu.Lock()
	a.decidedAt = now
	a.mu.Unlock()
}

func (a *approverPresence) live(now time.Time, surfaces int, lastConnect time.Time) bool {
	if surfaces <= 0 {
		return false
	}
	a.mu.Lock()
	unanswered, decided := a.unansweredAt, a.decidedAt
	a.mu.Unlock()
	if unanswered.IsZero() {
		return true
	}
	if decided.After(unanswered) || lastConnect.After(unanswered) {
		return true
	}
	return now.Sub(unanswered) >= approverQuietCooldown
}

var slackApproverConfigured = func() bool {
	return slackConfigActive(evalModeDashboardConfigPath())
}

var slackConfigCache struct {
	mu     sync.Mutex
	valid  bool
	key    slackConfigKey
	active bool
}

type slackConfigKey struct {
	path    string
	mtimeNs int64
	size    int64
	env     string
}

var slackConfigReads atomic.Int64

func slackConfigEnvKey() string {
	var b strings.Builder
	for _, name := range []string{"SSG_SLACK_BOT_TOKEN", "SSG_SLACK_CHANNEL", "SSG_NOTIFY_PLATFORMS"} {
		v, ok := os.LookupEnv(name)
		if ok {
			b.WriteString("1:")
		} else {
			b.WriteString("0:")
		}
		b.WriteString(v)
		b.WriteByte(0)
	}
	return b.String()
}

func slackConfigActive(path string) bool {
	key := slackConfigKey{path: path, size: -1, env: slackConfigEnvKey()}
	if fi, err := os.Stat(path); err == nil {
		key.mtimeNs = fi.ModTime().UnixNano()
		key.size = fi.Size()
	}
	slackConfigCache.mu.Lock()
	defer slackConfigCache.mu.Unlock()
	if slackConfigCache.valid && slackConfigCache.key == key {
		return slackConfigCache.active
	}
	slackConfigReads.Add(1)
	active := notifSlackActive(notifReadFileState(path))
	slackConfigCache.valid, slackConfigCache.key, slackConfigCache.active = true, key, active
	return active
}

func (r *Router) approverLive(now time.Time) bool {
	if r.dashboardApproverLive(now) {
		return true
	}
	return slackApproverConfigured()
}

func (r *Router) dashboardApproverLive(now time.Time) bool {
	surfaces := int(discordApproversActive.Load()) + int(discordStartPending.Load())
	var lastConnect time.Time
	if r.hub != nil {
		surfaces += r.hub.ClientCount()
		lastConnect = r.hub.LastConnectAt()
	}
	if live, since := r.approvers.poller(now); live {
		surfaces++
		if since.After(lastConnect) {
			lastConnect = since
		}
	}
	if act := r.approvers.activity(); act.After(lastConnect) {
		lastConnect = act
	}
	return r.approvers.live(now, surfaces, lastConnect)
}
