//go:build !linux

package server

import (
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func wsrunReadProcStart(pid int) (wsrunProcStart, bool) {
	if runtime.GOOS == "windows" {
		return wsrunProcStart{}, false
	}
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = []string{"LC_ALL=C", "PATH=/bin:/usr/bin"}
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return wsrunProcStart{}, false
	}
	text := strings.Join(strings.Fields(string(out)), " ")
	at, perr := time.ParseInLocation("Mon Jan 2 15:04:05 2006", text, time.Local)
	if perr != nil {
		return wsrunProcStart{}, false
	}
	return wsrunProcStart{Token: text, At: at}, true
}
