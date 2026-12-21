package originwatch

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/procgroup"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type Runner func(ctx context.Context, repo string, args ...string) (string, error)

var noPromptEnv = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GCM_INTERACTIVE=never",
	"SSH_ASKPASS_REQUIRE=never",
	"GIT_ASKPASS=",
}

var repoEnvKeys = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"}

func gitEnv(environ []string) []string {
	env := make([]string, 0, len(environ)+len(noPromptEnv))
	for _, kv := range environ {
		if !isRepoEnv(kv) {
			env = append(env, kv)
		}
	}
	return append(env, noPromptEnv...)
}

func isRepoEnv(kv string) bool {
	for _, key := range repoEnvKeys {
		if strings.HasPrefix(kv, key+"=") {
			return true
		}
	}
	return false
}

const processWaitDelay = time.Second

func NewGitRunner(bin string) Runner {
	return func(ctx context.Context, repo string, args ...string) (string, error) {
		full := append([]string{"-C", repo}, args...)
		cmd := exec.CommandContext(ctx, bin, full...)
		winhide.Hide(cmd)
		procgroup.KillGroupOnCancel(cmd)
		cmd.Env = gitEnv(os.Environ())
		cmd.WaitDelay = processWaitDelay
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", fmt.Errorf("git %s: %w", args[0], ctxErr)
			}
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				return "", fmt.Errorf("git %s: %w", args[0], err)
			}
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, firstLine(msg))
		}
		return stdout.String(), nil
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func validSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func parseRevParse(out string) (string, bool) {
	sha := strings.TrimSpace(out)
	return sha, validSHA(sha)
}

func parseLsRemote(out string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == "refs/heads/main" && validSHA(f[0]) {
			return f[0], true
		}
	}
	return "", false
}
