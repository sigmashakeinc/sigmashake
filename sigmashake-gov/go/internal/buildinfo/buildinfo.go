package buildinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"regexp"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type Info struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	CommitUnix int64  `json:"commitUnix"`
}

func (i Info) Line() string {
	b, _ := json.Marshal(i)
	return string(b)
}

var readBuildInfo = debug.ReadBuildInfo

var versionShaRe = regexp.MustCompile(`[+.]([0-9a-f]{10,40})$`)

func Resolve(version, ldflagUnix string) Info {
	revision, vcsTime := vcsSettings()
	return Info{
		Version:    version,
		Commit:     commitOf(revision, version),
		CommitUnix: commitUnixOf(ldflagUnix, vcsTime),
	}
}

func vcsSettings() (revision, vcsTime string) {
	bi, ok := readBuildInfo()
	if !ok || bi == nil {
		return "", ""
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.time":
			vcsTime = s.Value
		}
	}
	return revision, vcsTime
}

func commitOf(revision, version string) string {
	if revision != "" {
		return revision
	}
	if m := versionShaRe.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return ""
}

func commitUnixOf(ldflagUnix, vcsTime string) int64 {
	if n, err := strconv.ParseInt(ldflagUnix, 10, 64); err == nil && n > 0 {
		return n
	}
	if t, err := time.Parse(time.RFC3339, vcsTime); err == nil && t.Unix() > 0 {
		return t.Unix()
	}
	return 0
}

func ParseOutput(out []byte) (Info, bool) {
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var info Info
		if err := json.Unmarshal(line, &info); err != nil {
			return Info{}, false
		}
		return info, true
	}
	return Info{}, false
}

func Probe(binary string, timeout time.Duration) Info {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--build-info")
	winhide.Hide(cmd)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return Info{}
	}
	info, _ := ParseOutput(out)
	return info
}

func Decide(liveUnix, targetUnix int64) (allow bool, reason string) {
	switch {
	case liveUnix <= 0 && targetUnix <= 0:
		return true, "warn: live and target have no build time; the downgrade guard cannot compare"
	case liveUnix <= 0:
		return true, "warn: live has no build time; the downgrade guard cannot compare"
	case targetUnix <= 0:
		return false, "target has no build time; it predates the downgrade guard"
	case targetUnix < liveUnix:
		return false, "target is older than live (" + strconv.FormatInt(targetUnix, 10) +
			" < " + strconv.FormatInt(liveUnix, 10) + ")"
	}
	return true, ""
}
