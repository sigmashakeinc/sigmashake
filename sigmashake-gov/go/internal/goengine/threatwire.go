package goengine

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/threatintel"
)

type ThreatIntelConfig struct {
	Enabled         bool
	FeedBaseURL     string
	AuthToken       string
	RefreshInterval time.Duration
}

func (c ThreatIntelConfig) resolved() bool {
	return c.Enabled && c.FeedBaseURL != ""
}

func ThreatIntelConfigFromEnv() ThreatIntelConfig {
	enabled := os.Getenv("SSG_THREATINTEL") == "1"
	feed := strings.TrimSpace(os.Getenv("SSG_THREATINTEL_FEED_URL"))
	token := strings.TrimSpace(os.Getenv("SSG_THREATINTEL_TOKEN"))
	return ThreatIntelConfig{
		Enabled:     enabled,
		FeedBaseURL: feed,
		AuthToken:   token,
	}
}

type clientProvider struct{ c *threatintel.Client }

func (p clientProvider) Digest() *threatintel.BloomDigest { return p.c.CachedDigest() }

type ThreatIntelHandle struct {
	refresher *threatintel.Refresher
}

func (h *ThreatIntelHandle) Stop() {
	if h == nil {
		return
	}
	if h.refresher != nil {
		h.refresher.Stop()
		h.refresher = nil
	}
	SetThreatDigestProvider(nil)
}

func WireThreatIntel(ctx context.Context, cfg ThreatIntelConfig) *ThreatIntelHandle {
	if !cfg.resolved() {
		return &ThreatIntelHandle{}
	}

	client := threatintel.NewClient(threatintel.ClientConfig{
		BaseURL:   cfg.FeedBaseURL,
		AuthToken: cfg.AuthToken,
	})

	SetThreatDigestProvider(clientProvider{client})

	r := threatintel.NewRefresher(client, threatintel.RefresherConfig{
		Enabled:  true,
		HasFeed:  true,
		Interval: cfg.RefreshInterval,
	})
	r.Start(ctx)

	return &ThreatIntelHandle{refresher: r}
}
