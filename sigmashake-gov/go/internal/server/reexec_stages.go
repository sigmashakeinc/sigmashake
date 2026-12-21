package server

import (
	"os"
	"strconv"
	"strings"
)

const envReexecStagesMS = "SSG_REEXEC_STAGES_MS"

const (
	stagesMaxEntries = 32
	stagesMaxName    = 24
)

func parseReexecStages(raw string) map[string]int64 {
	var out map[string]int64
	for _, item := range strings.Split(raw, ",") {
		name, val, ok := strings.Cut(strings.TrimSpace(item), "=")
		if !ok || !validStageName(name) {
			continue
		}
		ms, err := strconv.ParseInt(val, 10, 64)
		if err != nil || ms < 0 || ms > 1<<40 {
			continue
		}
		if out == nil {
			out = make(map[string]int64)
		}
		if _, dup := out[name]; !dup && len(out) >= stagesMaxEntries {
			break
		}
		out[name] = ms
	}
	return out
}

func validStageName(n string) bool {
	if n == "" || len(n) > stagesMaxName {
		return false
	}
	for i := 0; i < len(n); i++ {
		c := n[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

var reexecStagesPeek map[string]int64

func init() {
	reexecStagesPeek = parseReexecStages(os.Getenv(envReexecStagesMS))
	_ = os.Unsetenv(envReexecStagesMS)
}

func takeReexecStages() map[string]int64 {
	m := reexecStagesPeek
	reexecStagesPeek = nil
	return m
}
