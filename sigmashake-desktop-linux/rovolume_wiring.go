package main

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/sigmashakeinc/ssg-desktop/internal/rovolume"
)

var (
	roCheck = func() rovolume.Result {
		exe, _ := os.Executable()
		return rovolume.Check(exe, rovolume.DefaultDeps())
	}
	roErr    = func(s string) { fmt.Fprintln(os.Stderr, s) }
	roDialog = showHelperDialog
)

func enforceReadOnlyVolume() {
	r := roCheck()
	if !r.Blocked {
		return
	}
	roErr("[SigmaShakeDesktop] " + r.Message)
	roDialog("SigmaShake Desktop", r.Message)
	exitFn(1)
}

var (
	dialogLookPath = exec.LookPath
	dialogRun      = func(name string, args ...string) error { return exec.Command(name, args...).Run() }
)

func showHelperDialog(title, text string) bool {
	if p, err := dialogLookPath("zenity"); err == nil {
		return dialogRun(p, "--error", "--no-markup", "--title", title, "--text", text) == nil
	}
	if p, err := dialogLookPath("kdialog"); err == nil {
		return dialogRun(p, "--title", title, "--error", text) == nil
	}
	return false
}
