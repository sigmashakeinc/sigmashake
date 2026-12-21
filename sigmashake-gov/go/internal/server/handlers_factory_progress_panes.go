package server

import (
	"os"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/monoprogress"
)

const (
	factoryProgressMissTTL = 30 * time.Second
	factoryProgressMissMax = 256
)

type factoryProgressBinder struct {
	sp  *chatSpawner
	now func() time.Time

	mu   sync.Mutex
	miss map[string]time.Time
}

var factoryProgressSpawners sync.Map

func (r *Router) factoryProgressBinder() *factoryProgressBinder {
	if v, ok := factoryProgressSpawners.Load(r); ok {
		return v.(*factoryProgressBinder)
	}
	v, _ := factoryProgressSpawners.LoadOrStore(r, &factoryProgressBinder{sp: newChatSpawner(r), now: time.Now})
	return v.(*factoryProgressBinder)
}

func (r *Router) factoryProgressSpawner() *chatSpawner {
	return r.factoryProgressBinder().sp
}

func (b *factoryProgressBinder) transcript(paneID, agentSID string) string {
	now := b.now()
	b.mu.Lock()
	at, missed := b.miss[agentSID]
	b.mu.Unlock()
	if missed && now.Sub(at) < factoryProgressMissTTL {
		return ""
	}
	path, ok := b.sp.TranscriptPath(paneID)
	if ok && path != "" {
		if _, err := os.Stat(path); err == nil {
			if missed {
				b.mu.Lock()
				delete(b.miss, agentSID)
				b.mu.Unlock()
			}
			return path
		}
	}
	b.mu.Lock()
	if b.miss == nil || len(b.miss) >= factoryProgressMissMax {
		b.miss = map[string]time.Time{}
	}
	b.miss[agentSID] = now
	b.mu.Unlock()
	return ""
}

func (r *Router) factoryProgressPanes() []monoprogress.Pane {
	if r.termHub == nil {
		return nil
	}
	b := r.factoryProgressBinder()
	panes := []monoprogress.Pane{}
	for _, s := range r.termHub.List() {
		sid := s.AgentSessionIDSnapshot()
		pn := monoprogress.Pane{SessionID: s.ID, AgentSessionID: sid}
		if sid != "" {
			pn.TranscriptPath = b.transcript(s.ID, sid)
		}
		panes = append(panes, pn)
		if len(panes) >= monoprogress.MaxPanes {
			break
		}
	}
	return panes
}
