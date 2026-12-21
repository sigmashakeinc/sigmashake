package server

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/spaota"
)

const spaOTAPollInterval = 60 * time.Second

type spaOTAPoller struct {
	hub      *SSEHub
	interval time.Duration
	stopCh   chan struct{}
	stopOnce sync.Once
}

func newSpaOTAPoller(hub *SSEHub) *spaOTAPoller {
	return &spaOTAPoller{
		hub:      hub,
		interval: spaOTAPollInterval,
		stopCh:   make(chan struct{}),
	}
}

func (p *spaOTAPoller) Start() {
	go p.run()
}

func (p *spaOTAPoller) Stop() {
	p.stopOnce.Do(func() { close(p.stopCh) })
}

func (p *spaOTAPoller) run() {
	p.tick()
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
			p.tick()
		}
	}
}

func (p *spaOTAPoller) tick() {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	version, digest, applied, err := spaota.ApplyIfNewer(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[serve] spaota: apply check: %v (keeping current SPA)\n", err)
		return
	}
	if !applied || p.hub == nil {
		return
	}
	p.hub.Broadcast("spa-updated", map[string]any{
		"version": version,
		"digest":  digest,
	})
}
