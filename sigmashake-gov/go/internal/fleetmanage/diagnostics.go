package fleetmanage

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/fleetpublish"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

var diagMaxGz = 256 << 10

const (
	diagMaxLines      = 500
	diagDefaultLines  = 200
	diagMaxLineLen    = 2000
	diagTailReadBytes = 512 << 10
)

var diagLogPath = func() string { return config.DaemonLogPath() }

type diagPattern struct {
	name string
	re   *regexp.Regexp
}

var diagStrict = []diagPattern{
	{"jwt_prefix", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}`)},
	{"ssg_service_key_prefix", regexp.MustCompile(`ssg_sa_[A-Za-z0-9_-]+`)},
}

var diagLoose = []diagPattern{
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`)},
	{"credential_assignment", regexp.MustCompile(`(?i)(token|secret|passw(or)?d|api[_-]?key)["']?\s*[:=]\s*["']?[^\s"',;]{8,}`)},
}

func secretPatternsIn(text string, loose bool) []string {
	set := map[string]bool{}
	for _, f := range fleetpublish.ScanSecrets("", []byte(text)) {
		set[f.Pattern] = true
	}
	for _, p := range diagStrict {
		if p.re.MatchString(text) {
			set[p.name] = true
		}
	}
	if loose {
		for _, p := range diagLoose {
			if p.re.MatchString(text) {
				set[p.name] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func redactLine(line string) string {
	if names := secretPatternsIn(line, true); len(names) > 0 {
		return "[redacted:" + strings.Join(names, ",") + "]"
	}
	if len(line) > diagMaxLineLen {
		return line[:diagMaxLineLen] + "...[clipped]"
	}
	return line
}

func tailLines(path string, n int) []string {
	if n <= 0 || path == "" {
		return []string{}
	}
	raw, start, ok := tailLinesRead(path)
	if !ok {
		return []string{}
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if start > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = redactLine(l)
	}
	return out
}

func tailLinesRead(path string) (raw []byte, start int64, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, 0, false
	}
	if fi.Size() > diagTailReadBytes {
		start = fi.Size() - diagTailReadBytes
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, 0, false
	}
	raw, err = io.ReadAll(io.LimitReader(f, diagTailReadBytes))
	if err != nil {
		return nil, 0, false
	}
	return raw, start, true
}

func manageStateBlock(env *Env) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if m := Current(); m != nil {
		for _, r := range m.recs {
			if rep := r.Report(); len(rep) > 0 && string(rep) != "null" {
				out[r.Kind()] = rep
			}
		}
		if raw, err := json.Marshal(m.trustBlock()); err == nil {
			out["trust"] = raw
		}
		return out
	}
	if st, err := LoadState(env.StateDir); err == nil {
		for k, v := range st.Reports {
			out[k] = v
		}
	}
	return out
}

type diagReport struct {
	SSGVersion       string                     `json:"ssg_version"`
	OS               string                     `json:"os"`
	Arch             string                     `json:"arch"`
	InstallMethod    string                     `json:"install_method"`
	DaemonUptimeS    int64                      `json:"daemon_uptime_s"`
	RuleCount        int                        `json:"rule_count"`
	KernelIDsPresent []string                   `json:"kernel_ids_present"`
	ManageState      map[string]json.RawMessage `json:"manage_state"`
	LogTail          []string                   `json:"log_tail"`
}

func diagBase(ctx context.Context, env *Env) diagReport {
	h := currentHost()
	rep := diagReport{
		SSGVersion:       h.Version,
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		InstallMethod:    DetectInstallMethod(h.ExecPath),
		KernelIDsPresent: []string{},
		ManageState:      manageStateBlock(env),
		LogTail:          []string{},
	}
	if !h.StartedAt.IsZero() {
		rep.DaemonUptimeS = int64(time.Since(h.StartedAt).Seconds())
	}
	diagBaseRules(ctx, env, &rep)
	return rep
}

func diagBaseRules(ctx context.Context, env *Env, rep *diagReport) {
	if env.DB == nil {
		return
	}
	rows, err := env.DB.ListRules(ctx)
	if err != nil {
		return
	}
	rep.RuleCount = len(rows)
	enabled := map[string]bool{}
	for _, row := range rows {
		if row.Enabled != 0 {
			enabled[row.ID] = true
		}
	}
	kernel, kerr := rulesync.KernelDBRules()
	if kerr != nil {
		return
	}
	for _, k := range kernel {
		if enabled[k.ID] {
			rep.KernelIDsPresent = append(rep.KernelIDsPresent, k.ID)
		}
	}
	sort.Strings(rep.KernelIDsPresent)
}

func gzipJSON(rep diagReport) ([]byte, []byte, error) {
	raw, err := json.Marshal(rep)
	if err != nil {
		return nil, nil, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return nil, nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, nil, err
	}
	return raw, buf.Bytes(), nil
}

func BuildDiagnostics(ctx context.Context, env *Env, logLines int) (gzB64 string, lines int, err error) {
	if logLines < 0 || logLines > diagMaxLines {
		return "", 0, errors.New("bad_args")
	}
	rep := diagBase(ctx, env)
	tail := tailLines(diagLogPath(), logLines)
	for {
		rep.LogTail = tail
		raw, gz, err := gzipJSON(rep)
		if err != nil {
			return "", 0, errors.New("diagnostics_encode_failed")
		}
		if len(secretPatternsIn(string(raw), false)) > 0 {
			return "", 0, errors.New("secret_detected")
		}
		if len(gz) <= diagMaxGz {
			return base64.StdEncoding.EncodeToString(gz), len(tail), nil
		}
		if len(tail) == 0 {
			return "", 0, errors.New("too_large")
		}
		tail = tail[(len(tail)+1)/2:]
	}
}
