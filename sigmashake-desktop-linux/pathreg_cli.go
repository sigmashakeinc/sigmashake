package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/ssg-desktop/internal/pathreg"
)

var (
	pathEnable  = pathreg.Enable
	pathDisable = pathreg.Disable
	pathStatus  = pathreg.Status
	pathRefresh = pathreg.Refresh
)

func pathRegCLI(args []string, stdout, stderr io.Writer) (code int, handled bool) {
	for _, a := range args {
		switch a {
		case "--register-path":
			return pathRegEnable(stdout, stderr), true
		case "--unregister-path":
			return pathRegDisable(stdout, stderr), true
		case "--path-status":
			return pathRegStatus(stdout), true
		}
	}
	return 0, false
}

func pathRegEnable(stdout, stderr io.Writer) int {
	st, err := pathEnable()
	if err != nil {
		fmt.Fprintf(stderr, "[SigmaShakeDesktop] cannot register ssg on the PATH: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "ssg is registered: %s -> %s\n", st.Link, st.Target)
	if !st.OnPath {
		fmt.Fprintf(stdout, "The directory %s is not in your PATH yet. Add it to your PATH, then open a new terminal.\n", filepath.Dir(st.Link))
	}
	return 0
}

func pathRegDisable(stdout, stderr io.Writer) int {
	removed, err := pathDisable()
	if err != nil {
		fmt.Fprintf(stderr, "[SigmaShakeDesktop] cannot unregister ssg: %v\n", err)
		return 1
	}
	if removed {
		fmt.Fprintln(stdout, "ssg is unregistered. The link is removed.")
	} else {
		fmt.Fprintln(stdout, "Nothing to remove. This app has no ssg link that it created.")
	}
	return 0
}

func pathRegStatus(stdout io.Writer) int {
	st := pathStatus()
	fmt.Fprintf(stdout, "enabled=%v linked=%v on_path=%v link=%s target=%s\n",
		st.Enabled, st.Linked, st.OnPath, st.Link, st.Target)
	return 0
}

func runPathRegCLI(args []string) bool {
	code, handled := pathRegCLI(args, os.Stdout, os.Stderr)
	if !handled {
		return false
	}
	exitFn(code)
	return true
}

func refreshPathRegistration(refresh func() (bool, error), logf func(string)) {
	changed, err := refresh()
	if err != nil {
		logf("path registration: " + err.Error())
		return
	}
	if changed {
		logf("path registration: the ssg link now points at this install")
	}
}
