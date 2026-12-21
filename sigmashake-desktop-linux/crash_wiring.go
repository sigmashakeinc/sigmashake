package main

import (
	"github.com/sigmashakeinc/ssg-desktop/internal/crashlog"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
)

var (
	crashDir     = daemon.SigmashakeHome
	crashSweep   = crashlog.Sweep
	crashInstall = crashlog.Install
	crashLog     = daemon.LogLinePublic
)

func armCrashCapture() {
	dir := crashDir()
	report, err := crashSweep(dir, daemon.RedactLogLine)
	switch {
	case err != nil:
		crashLog("crash capture: the sweep of the earlier record failed: " + err.Error())
	case report != nil:
		crashLog(report.SweepMessage())
	}
	if err := crashInstall(dir); err != nil {
		crashLog("crash capture: not armed: " + err.Error())
	}
}
