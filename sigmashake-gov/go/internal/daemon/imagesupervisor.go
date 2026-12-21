package daemon

import (
	"errors"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type supervisorKind int

const (
	supervisorNone supervisorKind = iota
	supervisorSame
	supervisorOther
)

const (
	ImageSystemdUnit  = "sigmashake-daemon.service"
	ImageLaunchdLabel = "com.sigmashake.daemon"
)

var (
	imageGOOS          = runtime.GOOS
	imageReadFile      = os.ReadFile
	imageGetenv        = os.Getenv
	imageUnitMainPID   = systemdUnitMainPID
	imageLaunchdPID    = launchdJobPID
	imageUnitExecStart = systemdUnitExecStart
	imageSupervisorFn  = imageSupervisor
)

var imagePlistProgramRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?s)<key>ProgramArguments</key>\s*<array>\s*<string>([^<]*)</string>`)
})

func imageSupervisor(path string) (supervisorKind, string) {
	switch imageGOOS {
	case "linux":
		return linuxSupervisor(path)
	case "darwin":
		return darwinSupervisor(path)
	}
	return supervisorNone, ""
}

func linuxSupervisor(path string) (supervisorKind, string) {
	raw, err := imageReadFile("/proc/self/cgroup")
	if err != nil || !cgroupHasUnit(string(raw), ImageSystemdUnit) {
		return supervisorNone, ""
	}
	if pid, err := imageUnitMainPID(ImageSystemdUnit); err != nil || pid != os.Getpid() {
		return supervisorNone, ""
	}
	start, err := imageUnitExecStart(ImageSystemdUnit)
	if err != nil {
		return supervisorOther, "cannot read the ExecStart of " + ImageSystemdUnit + ": " + err.Error()
	}
	return startPathVerdict(ImageSystemdUnit, start, path)
}

func darwinSupervisor(path string) (supervisorKind, string) {
	if imageGetenv("XPC_SERVICE_NAME") != ImageLaunchdLabel {
		return supervisorNone, ""
	}
	pid, err := imageLaunchdPID(ImageLaunchdLabel)
	if err != nil {
		return supervisorOther, "cannot read the pid of " + ImageLaunchdLabel + ": " + err.Error()
	}
	if pid != os.Getpid() {
		return supervisorNone, ""
	}
	plist := filepath.Join(config.Home(), "Library", "LaunchAgents", ImageLaunchdLabel+".plist")
	text, err := imageReadFile(plist)
	if err != nil {
		return supervisorOther, "cannot read the plist " + plist
	}
	return startPathVerdict(ImageLaunchdLabel, parsePlistProgram(string(text)), path)
}

func startPathVerdict(supervisor, start, path string) (supervisorKind, string) {
	if start == "" {
		return supervisorOther, "the start path of " + supervisor + " cannot be read"
	}
	if !sameImagePath(start, path) {
		return supervisorOther, supervisor + " starts " + start + ", not " + path
	}
	return supervisorSame, supervisor
}

func cgroupHasUnit(cgroup, unit string) bool {
	for _, line := range strings.Split(cgroup, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		for _, comp := range strings.Split(parts[2], "/") {
			if comp == unit {
				return true
			}
		}
	}
	return false
}

var imageShowExecStartRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`\{\s*path=(.*?)\s+;`)
})

func parseShowExecStart(show string) string {
	m := imageShowExecStartRe().FindStringSubmatch(show)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func systemdUnitExecStart(unit string) (string, error) {
	cmd := exec.Command("systemctl", "--user", "show", "-p", "ExecStart", "--value", unit)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return parseShowExecStart(string(out)), nil
}

func parsePlistProgram(plist string) string {
	m := imagePlistProgramRe().FindStringSubmatch(plist)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(m[1]))
}

func sameImagePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

var imageLaunchdPidRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?m)^\tpid = (\d+)[ \t]*$`)
})

func parseLaunchctlPID(out string) (int, bool) {
	m := imageLaunchdPidRe().FindStringSubmatch(out)
	if m == nil {
		return 0, false
	}
	pid, err := strconv.Atoi(m[1])
	return pid, err == nil
}

func launchdJobPID(label string) (int, error) {
	cmd := exec.Command("launchctl", "print", "gui/"+strconv.Itoa(os.Getuid())+"/"+label)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	pid, ok := parseLaunchctlPID(string(out))
	if !ok {
		return 0, errors.New("launchctl print has no pid line")
	}
	return pid, nil
}

func systemdUnitMainPID(unit string) (int, error) {
	cmd := exec.Command("systemctl", "--user", "show", "-p", "MainPID", "--value", unit)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}
