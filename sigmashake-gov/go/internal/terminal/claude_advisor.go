package terminal

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	claudeAdvisorFlag    = "--advisor"
	defaultClaudeAdvisor = "opus"
	envClaudeAdvisor     = "SSG_CLAUDE_ADVISOR"
)

var claudeAdvisorMinVersion = [3]int{2, 1, 325}

var claudeThirdPartyEnv = []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"}

var claudeAdvisorRe = lazyRe(`^[a-z0-9][a-z0-9.-]{0,63}$`)

var claudeVersionRe = lazyRe(`^(\d+)\.(\d+)\.(\d+)`)

func ValidClaudeAdvisor(v string) bool { return claudeAdvisorRe().MatchString(v) }

func (s ClaudeAccountSettings) AdvisorValue() string {
	if s.Advisor == nil {
		return defaultClaudeAdvisor
	}
	if *s.Advisor == "" || ValidClaudeAdvisor(*s.Advisor) {
		return *s.Advisor
	}
	return ""
}

func (s ClaudeAccountSettings) validateAdvisor() error {
	if s.Advisor == nil || *s.Advisor == "" || ValidClaudeAdvisor(*s.Advisor) {
		return nil
	}
	return fmt.Errorf("%w: advisor must be empty (off) or a model name of lowercase letters, digits, dots and dashes (1-64 characters)", ErrClaudeAccountInvalid)
}

var advisorWarnOnce sync.Once

func normalizeStoredAdvisor(s *ClaudeAccountSettings) {
	if s.validateAdvisor() == nil {
		return
	}
	advisorWarnOnce.Do(func() {
		log.Printf("[terminal] the stored claude advisor is not a valid model name: it is treated as off (no %s flag)", claudeAdvisorFlag)
	})
	off := ""
	s.Advisor = &off
}

var claudeAdvisorSource = func() string {
	st, err := ActiveClaudeAccountStore().Settings()
	if err != nil {
		return ""
	}
	return st.AdvisorValue()
}

var claudeVersionProbe = func() (string, error) {
	path, err := lookPath("claude")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), claudeHelpTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	winhide.Hide(cmd)
	cmd.WaitDelay = claudeHelpWaitDelay
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if len(out) > 0 {
		return string(out), nil
	}
	return "", err
}

const (
	claudeAdvisorTTL        = 10 * time.Minute
	claudeAdvisorRetryAfter = 5 * time.Minute
)

type advisorProbeState struct {
	known, result, probing, failed, warned bool
	stamp, failedAt                        time.Time
}

var (
	claudeAdvisorMu    sync.Mutex
	claudeAdvisorState advisorProbeState
	claudeAdvisorNow   = time.Now
)

func parseClaudeVersion(out string) ([3]int, bool) {
	m := claudeVersionRe().FindStringSubmatch(strings.TrimSpace(out))
	if m == nil {
		return [3]int{}, false
	}
	var v [3]int
	for i := range v {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [3]int{}, false
		}
		v[i] = n
	}
	return v, true
}

func claudeVersionAtLeast(v, floor [3]int) bool {
	for i := range v {
		if v[i] != floor[i] {
			return v[i] > floor[i]
		}
	}
	return true
}

func WarmClaudeAdvisorProbe() { ClaudeAdvisorSupported() }

func ClaudeAdvisorSupported() bool {
	switch os.Getenv(envClaudeAdvisor) {
	case "1":
		return true
	case "0":
		return false
	}
	claudeAdvisorMu.Lock()
	st := &claudeAdvisorState
	now := claudeAdvisorNow()
	stale := !st.known || now.Sub(st.stamp) >= claudeAdvisorTTL
	backoff := st.failed && now.Sub(st.failedAt) < claudeAdvisorRetryAfter
	start := stale && !st.probing && !backoff
	if start {
		st.probing = true
	}
	answer := st.known && st.result
	claudeAdvisorMu.Unlock()
	if start {
		go runClaudeAdvisorProbe()
	}
	return answer
}

func failClaudeAdvisorProbe(reason any) {
	claudeAdvisorMu.Lock()
	defer claudeAdvisorMu.Unlock()
	st := &claudeAdvisorState
	st.probing = false
	st.failed, st.failedAt = true, claudeAdvisorNow()
	log.Printf("[terminal] claude advisor probe panicked (%v): launching without %s, next probe in %s", reason, claudeAdvisorFlag, claudeAdvisorRetryAfter)
}

func runClaudeAdvisorProbe() {
	defer func() {
		if r := recover(); r != nil {
			failClaudeAdvisorProbe(r)
		}
	}()
	out, err := claudeVersionProbe()
	v, ok := parseClaudeVersion(out)
	if errors.Is(err, exec.ErrNotFound) {
		ok = false
	}
	claudeAdvisorMu.Lock()
	defer claudeAdvisorMu.Unlock()
	st := &claudeAdvisorState
	st.probing = false
	now := claudeAdvisorNow()
	if !ok {
		st.failed, st.failedAt = true, now
		if !st.warned {
			st.warned = true
			log.Printf("[terminal] claude --version gave no version (%v): launching without %s until a probe succeeds, next probe in %s", err, claudeAdvisorFlag, claudeAdvisorRetryAfter)
		}
		return
	}
	st.known, st.failed, st.stamp = true, false, now
	st.result = claudeVersionAtLeast(v, claudeAdvisorMinVersion)
	if !st.result {
		log.Printf("[terminal] claude %d.%d.%d is older than %d.%d.%d: sessions start without %s",
			v[0], v[1], v[2], claudeAdvisorMinVersion[0], claudeAdvisorMinVersion[1], claudeAdvisorMinVersion[2], claudeAdvisorFlag)
	}
}

func claudeThirdPartyProvider() bool {
	for _, k := range claudeThirdPartyEnv {
		switch strings.ToLower(os.Getenv(k)) {
		case "", "0", "false", "no", "off":
		default:
			return true
		}
	}
	return false
}

func claudeLaunchWithAdvisor(launch string) string {
	if strings.Contains(launch, claudeAdvisorFlag) || claudeThirdPartyProvider() {
		return launch
	}
	v := claudeAdvisorSource()
	if v == "" || !ValidClaudeAdvisor(v) || !ClaudeAdvisorSupported() {
		return launch
	}
	prog, rest, found := strings.Cut(launch, " ")
	if !found {
		return prog + " " + claudeAdvisorFlag + " " + v
	}
	return prog + " " + claudeAdvisorFlag + " " + v + " " + rest
}
