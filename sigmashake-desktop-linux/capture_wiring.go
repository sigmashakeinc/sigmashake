package main

import (
	"context"

	"github.com/sigmashakeinc/ssg-desktop/internal/capturereq"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
)

var (
	captureHome = daemon.SigmashakeHome
	captureRun  = capturereq.Run
	captureLog  = daemon.LogLinePublic
)

func startCaptureResponder(ctx context.Context) {
	dir := capturereq.Dir(captureHome())
	run, lg := captureRun, captureLog
	go run(ctx, dir, capturereq.DefaultInterval, lg)
}
