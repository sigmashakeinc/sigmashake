package main

import (
	"context"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/shutdown"
)

var installShutdownHandler = shutdown.Install

func (a *App) armSignalShutdown() (stop func()) {
	return installShutdownHandler(shutdown.Config{
		Quit:     a.quitFromSignal,
		Cleanup:  func() { a.shutdown(a.signalContext()) },
		Finished: a.shutdownDone.C(),
		Log:      daemon.LogLinePublic,
	})
}

func (a *App) signalContext() context.Context {
	if p := a.runCtx.Load(); p != nil {
		return *p
	}
	return context.Background()
}

func (a *App) quitFromSignal() {
	if p := a.runCtx.Load(); p != nil {
		quitApp(*p)
		return
	}
	a.shutdown(context.Background())
}
