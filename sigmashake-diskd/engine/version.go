package engine

import (
	"runtime/debug"
	"strings"
)

var version = ""

var (
	stampRevision string
	stampTime     string
	stampModified string
)

var readBuildInfo = debug.ReadBuildInfo

type BuildVCS struct {
	Revision, Time string
	Modified       bool
	Known          bool
}

func VCS() BuildVCS {
	if v := goToolVCS(); v.Known {
		return v
	}
	if stampRevision == "" {
		return BuildVCS{}
	}
	return BuildVCS{Revision: stampRevision, Time: stampTime, Modified: stampModified == "true", Known: true}
}

func goToolVCS() BuildVCS {
	info, ok := readBuildInfo()
	if !ok {
		return BuildVCS{}
	}
	var v BuildVCS
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			v.Revision, v.Known = s.Value, true
		case "vcs.time":
			v.Time = s.Value
		case "vcs.modified":
			v.Modified = s.Value == "true"
		}
	}
	return v
}

func Version() string {
	if version != "" {
		return version
	}
	v := VCS()
	if !v.Known {
		return "dev"
	}
	out := v.Revision
	if len(out) > 12 {
		out = out[:12]
	}
	if v.Modified {
		out += "+modified"
	}
	return strings.TrimSpace(out)
}
