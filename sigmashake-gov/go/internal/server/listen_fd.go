package server

import (
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	envListenFD       = "SSG_LISTEN_FD"
	envServeBootID    = "SSG_SERVE_BOOT_ID"
	envServeReexec    = "SSG_SERVE_REEXEC"
	envReexecAtNS     = "SSG_REEXEC_AT_NS"
	envReexecBeginNS  = "SSG_REEXEC_BEGIN_NS"
	envReexecAttached = "SSG_REEXEC_ATTACHED"
)

var reexecAttachedIDs []string

var reexecHandoffEnvNames = []string{
	envListenFD,
	envServeBootID,
	envServeReexec,
	envReexecAtNS,
	envReexecBeginNS,
	envReexecAttached,
	envReexecStagesMS,
	envReexecPrewarmNS,
	envReexecWSFDs,
	envSessionHandoffNonce,
	envPluginAuthOffKey,
}

func stripReexecHandoffEnv(env []string) []string {
	out := make([]string, 0, len(env))
next:
	for _, kv := range env {
		for _, name := range reexecHandoffEnvNames {
			if strings.HasPrefix(kv, name+"=") {
				continue next
			}
		}
		out = append(out, kv)
	}
	return out
}

func StripReexecHandoffEnv(env []string) []string {
	return stripReexecHandoffEnv(env)
}

func ReexecHandoffPending() bool {
	return os.Getenv(envServeReexec) == "1" || strings.TrimSpace(os.Getenv(envListenFD)) != ""
}

func init() {
	reexecAttachedIDs = parseReexecAttached(os.Getenv(envReexecAttached))
	_ = os.Unsetenv(envReexecAttached)
}

func parseReexecAttached(raw string) []string {
	var ids []string
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func takeReexecAttached() []string {
	ids := reexecAttachedIDs
	reexecAttachedIDs = nil
	return ids
}

var reexecBeginStamp atomic.Int64

func init() {
	ns := readClearEnvNS(envReexecBeginNS)
	reexecBeginStamp.Store(ns)
	reexecBeginPeek = ns
}

func takeReexecBegin() int64 { return reexecBeginStamp.Swap(0) }

func readClearEnvNS(key string) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0
	}
	_ = os.Unsetenv(key)
	ns, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ns <= 0 {
		return 0
	}
	return ns
}

func takeReexecGap(now time.Time) (time.Duration, bool) {
	raw := strings.TrimSpace(os.Getenv(envReexecAtNS))
	if raw == "" {
		return 0, false
	}
	_ = os.Unsetenv(envReexecAtNS)
	ns, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ns <= 0 {
		return 0, false
	}
	gap := now.Sub(time.Unix(0, ns))
	if gap < 0 {
		gap = 0
	}
	return gap, true
}

func resolveServeBootID() string {
	if v := strings.TrimSpace(os.Getenv(envServeBootID)); v != "" {
		return v
	}
	return randomUUID()
}

func HasInheritedListener() bool {
	fdStr := strings.TrimSpace(os.Getenv(envListenFD))
	if fdStr == "" {
		return false
	}
	fd, err := strconv.Atoi(fdStr)
	return err == nil && fd >= 0
}
