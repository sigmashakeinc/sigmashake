package accept

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type cliError struct {
	head   string
	text   string
	status int
	cause  error
}

func (e *cliError) Error() string {
	if e.text == "" {
		return e.head
	}
	return e.head + ": " + e.text
}

func (e *cliError) Unwrap() error { return e.cause }

var (
	statusTextRe  = regexp.MustCompile(`API Error:? (\d{3})`)
	connFailRe    = regexp.MustCompile(`(?i)ECONNREFUSED|ECONNRESET|ENOTFOUND|EAI_AGAIN|ETIMEDOUT|EHOSTUNREACH|ENETUNREACH|fetch failed|unable to connect|socket hang up|connection refused`)
	stderrNoiseRe = regexp.MustCompile(`(?i)connectors are disabled`)
)

func statusOf(o cliOutput, text string) int {
	if o.ApiErrorStatus != 0 {
		return o.ApiErrorStatus
	}
	if m := statusTextRe.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func (o cliOutput) failText() string {
	if o.IsError == nil || !*o.IsError {
		return ""
	}
	t := strings.TrimSpace(o.Result)
	if o.ApiErrorStatus != 0 && !strings.Contains(t, strconv.Itoa(o.ApiErrorStatus)) {
		t = strings.TrimSpace(t + " [api_error_status=" + strconv.Itoa(o.ApiErrorStatus) + "]")
	}
	return t
}

func stderrInfo(stderr []byte) string {
	var keep []string
	for _, row := range strings.Split(string(stderr), "\n") {
		if row = strings.TrimSpace(row); row != "" && !stderrNoiseRe.MatchString(row) {
			keep = append(keep, row)
		}
	}
	return strings.Join(keep, "\n")
}

func cliFailText(stderr, stdout []byte) string {
	info := stderrInfo(stderr)
	var o cliOutput
	parsed := json.Unmarshal(stdout, &o) == nil
	if parsed {
		if t := o.failText(); t != "" {
			if info != "" && !strings.Contains(t, info) {
				t += ": " + info
			}
			return truncate(t, maxFailText)
		}
	}
	if info != "" {
		return truncate(info, maxFailText)
	}
	if parsed && strings.TrimSpace(o.Result) != "" {
		return truncate(strings.TrimSpace(o.Result), maxFailText)
	}
	if t := strings.TrimSpace(string(stdout)); t != "" {
		return truncate(t, maxFailText)
	}
	return truncate(strings.TrimSpace(string(stderr)), maxFailText)
}

func newCLIError(cause error, stderr, stdout []byte) *cliError {
	var o cliOutput
	_ = json.Unmarshal(stdout, &o)
	text := cliFailText(stderr, stdout)
	return &cliError{head: "judge: claude failed: " + cause.Error(), text: text, status: statusOf(o, text), cause: cause}
}

func (e *cliError) gatewayDown() bool {
	s := e.status
	return s == 402 || s == 429 || s >= 500 || (s == 0 && connFailRe.MatchString(e.text))
}

type timedOutError struct{ after time.Duration }

func (e *timedOutError) Error() string { return "judge: timed out after " + e.after.String() }

func gatewayFailed(err error) bool {
	var ce *cliError
	var te *timedOutError
	if err == nil {
		return false
	}
	return errors.As(err, &te) || (errors.As(err, &ce) && ce.gatewayDown())
}

var authFailWords = []string{
	"failed to authenticate", "login reached its time limit", "cannot be renewed",
	"oauth token has expired", "please run /login",
}

func authFailText(text string, status int) bool {
	if status == 401 {
		return true
	}
	t := strings.ToLower(text)
	for _, w := range authFailWords {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}

func acctName(dir string) string {
	if dir == "" {
		return "default"
	}
	return filepath.Base(dir)
}

func gatewayFailReason(err error) string {
	var ce *cliError
	var te *timedOutError
	switch {
	case errors.As(err, &te):
		return "timeout"
	case errors.As(err, &ce) && ce.status != 0:
		return "status " + strconv.Itoa(ce.status)
	}
	return "no connection"
}
