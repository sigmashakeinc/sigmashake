package main

import (
	"github.com/sigmashakeinc/ssg-desktop/internal/attention"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/dupinstall"
)

const duplicateNoticeID = "duplicate-install"

var (
	dupScan = func() []dupinstall.Found { return dupinstall.Scan(dupinstall.DefaultEnv()) }

	dupShouldNotify = func(found []dupinstall.Found) bool {
		return dupinstall.ShouldNotify(daemon.SigmashakeHome(), found)
	}

	dupNotifier = func() attention.Notifier {
		return newProductionNotifier(attention.NotifierOptions{Log: wireLog})
	}
)

type dupDeps struct {
	scan         func() []dupinstall.Found
	shouldNotify func([]dupinstall.Found) bool
	notifier     func() attention.Notifier
	log          func(string)
}

func currentDupDeps() dupDeps {
	return dupDeps{scan: dupScan, shouldNotify: dupShouldNotify, notifier: dupNotifier, log: wireLog}
}

func (a *App) checkDuplicateInstalls(d dupDeps) {
	found := d.scan()
	if len(found) == 0 {
		return
	}
	body := dupinstall.NoticeBody(found)
	d.log("duplicate-install: " + body)
	if d.shouldNotify(found) {
		d.notifier().Notify(duplicateNoticeID, "SigmaShake Desktop", body)
	}
}
