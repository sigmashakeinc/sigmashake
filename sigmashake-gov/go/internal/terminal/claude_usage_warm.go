package terminal

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/ccusage"
)

const claudeUsageWarmInterval = time.Minute

const claudeUsageWarmStopWait = 2 * time.Second

const claudeUsageWarmMinAccounts = 2

func warmClaudeUsage(configDir string) {
	_ = ccusage.ForConfigDir(configDir).Detail()
}

type UsageWarmLoop struct {
	store    func() *ClaudeAccountStore
	warm     func(configDir string)
	interval time.Duration
	stopWait time.Duration

	mu     sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func NewUsageWarmLoop() *UsageWarmLoop {
	return &UsageWarmLoop{store: ActiveClaudeAccountStore, warm: warmClaudeUsage, interval: claudeUsageWarmInterval}
}

func (l *UsageWarmLoop) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	l.mu.Lock()
	l.cancel = cancel
	l.mu.Unlock()
	l.wg.Add(1)
	go l.run(ctx)
}

func (l *UsageWarmLoop) Stop() {
	l.mu.Lock()
	if l.cancel != nil {
		l.cancel()
	}
	l.mu.Unlock()
	done := make(chan struct{})
	go func() {
		l.wg.Wait()
		close(done)
	}()
	wait := l.stopWait
	if wait <= 0 {
		wait = claudeUsageWarmStopWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (l *UsageWarmLoop) run(ctx context.Context) {
	defer l.wg.Done()
	l.safeRunOnce(ctx)
	t := time.NewTicker(l.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.safeRunOnce(ctx)
		}
	}
}

func (l *UsageWarmLoop) safeRunOnce(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[terminal/claude-usage-warm] internal error: %v", r)
		}
	}()
	l.RunOnce(ctx)
}

func (l *UsageWarmLoop) RunOnce(ctx context.Context) {
	store := l.store()
	accts, err := store.List()
	if err != nil {
		log.Printf("[terminal/claude-usage-warm] cannot read the accounts: %v", err)
		return
	}
	var dirs []string
	for _, a := range accts {
		if !a.Enabled || !store.Identity(a).SignedIn {
			continue
		}
		if dir, ok := store.accountDir(a); ok {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) < claudeUsageWarmMinAccounts {
		return
	}
	for _, dir := range dirs {
		if ctx.Err() != nil {
			return
		}
		l.warm(dir)
	}
}
