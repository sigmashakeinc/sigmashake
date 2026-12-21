package main

import (
	"github.com/sigmashakeinc/ssg-desktop/internal/attention"
	"github.com/sigmashakeinc/ssg-desktop/internal/launcher"
	"github.com/sigmashakeinc/ssg-desktop/internal/tray"
)

type dockBadge interface {
	Set(n int)
	Close()
}

var newDockBadge = func(logf func(string)) dockBadge { return launcher.New(logf) }

type badgedCounter struct {
	tray  *tray.State
	badge dockBadge
}

var (
	_ attention.PendingCountSetter     = badgedCounter{}
	_ attention.PendingBreakdownSetter = badgedCounter{}
)

func (c badgedCounter) SetPendingCount(n int) {
	c.tray.SetPendingCount(n)
	c.badge.Set(n)
}

func (c badgedCounter) SetPendingBreakdown(parts []attention.SourcePending) {
	c.tray.SetPendingBreakdown(parts)
}
