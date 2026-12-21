package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

const (
	attestCLIMintPath    = "/api/json/workspace/platform-parity/agent-attest/credential"
	attestCLIUsePath     = "/api/json/workspace/platform-parity/agent-attest"
	attestCLIHeader      = "X-SSG-Attest-Credential"
	attestCLIDialTimeout = 3 * time.Second
	attestCLICallTimeout = 11 * time.Minute
	attestCLIMaxBody     = 64 << 10

	attestExitRefused     = 1
	attestExitUnreachable = 2
)

type attestExitError struct {
	code int
	msg  string
}

func (e *attestExitError) Error() string { return e.msg }

func (e *attestExitError) SSGExitCode() int { return e.code }

var attestDial = func(ctx context.Context) (net.Conn, error) {
	return config.DialDaemon(config.AttestSocketPath(), attestCLIDialTimeout)
}

var attestAvailable = attestBuildAvailable

type attestVerdictOut struct {
	OK          bool            `json:"ok"`
	FeatureID   string          `json:"featureId"`
	OS          string          `json:"os"`
	Status      string          `json:"status"`
	Attestation string          `json:"attestation"`
	AuditID     string          `json:"auditId"`
	Origin      string          `json:"origin"`
	Checks      *attestChecksIn `json:"checks,omitempty"`
}

type attestRefusalOut struct {
	OK     bool            `json:"ok"`
	Code   string          `json:"code"`
	Next   string          `json:"next"`
	Checks *attestChecksIn `json:"checks,omitempty"`
}

func newAttestCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "attest <featureId>",
		Short: "Ask the local server to check one parity row and record the verdict",
		Long: `ssg attest <featureId>

Ask the local SigmaShake server to check one platform-parity row.

The server runs the check itself on this host and records the verdict. You do
not give a verdict, a status or an evidence text.

The command needs no token and reads no file of secrets. The server finds the
calling process through the operating system. It gives this process a short
credential for this one row. The credential lives 15 minutes, works one time,
and is valid on one route only. The command keeps it in memory and never prints it.

The server refuses a row that has no automatic check and a row of another
operating system.

Output: one JSON line with ok, featureId, os, status, attestation, auditId and
origin. The attestation is "auto": the verdict comes from the same check as a
normal parity run. The origin "agent" and the auditId show that this command
made the cell.
Exit code 0: the verdict is recorded. Exit code 1: the server refused. Exit code
2: the command did not reach the server, or this build has no agent attest.

A row with no automatic check: use ssg attest evidence to send what you did to a
queue that a person approves.

A row that has server checks gives the code partial_checks. The server checks
cover only the server half of such a row, so this command does not record it.
Use ssg attest evidence for it.

To read the results, use ssg attest status. It prints the grade of the parity rows
of one operating system and the state of the evidence queue. It needs no token
and it changes nothing.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAttest(cmd.Context(), cmd.OutOrStdout(), args[0])
		},
	}
	cmd.AddCommand(newAttestEvidenceCmd())
	cmd.AddCommand(newAttestStatusCmd())
	return cmd
}

func attestFeatureOK(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !attestFeatureByteOK(i, id[i]) {
			return false
		}
	}
	return true
}

func attestFeatureByteOK(i int, c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	case i > 0 && (c == '.' || c == '_' || c == '-'):
		return true
	}
	return false
}

func attestCodeOK(code string) bool {
	if code == "" || len(code) > 60 {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

const attestFlagsNext = "Check the flags: --command, --rc, --log, --sha and --note have size limits."

const attestUnidentified = "The server cannot identify this process on this host. The path is closed."

var attestNextTexts = map[string]string{
	"no_probe":                "This row has no automatic check. The server cannot verify it.",
	"wrong_os":                "This row belongs to another operating system. Run the command on that host.",
	"attest_cooldown":         "The server checked this row a short time ago. Wait and run the command again.",
	"attest_unavailable":      attestUnidentified,
	"attest_bind_unsupported": attestUnidentified,
	"attest_bind_unproven":    attestUnidentified,
	"attest_unknown_feature":  "The feature id is not in the parity catalog. Check the id.",
	"unreachable":             "Start the local server with ssg serve, then run the command again.",
	"has_probe":               "This row has an automatic check. Run ssg attest <featureId> without the word evidence.",
	"evidence_duplicate":      "An entry for this row and git sha is already pending or approved. Wait for the decision.",
	"evidence_queue_full":     "The queue is full. A person must decide the pending entries first.",
	"evidence_process_cap":    "This process has too many pending entries. Wait for a person to decide them.",
	"attest_busy":             "The server is busy with other checks. Wait and run the command again.",
	"partial_checks":          "The server checks only the server half of this row. Send what you did with ssg attest evidence, and a person approves it.",
	"server_checks_disabled":  "The server checks are switched off on this host. Evidence for this row needs them. The owner of the host must switch them on.",
	"server_checks_invalid":   "The server refuses the check data of this row. Report the row id.",
	"server_checks_error":     "At least one server check could not finish. Nothing was recorded. Wait and run the command again.",
	"server_checks_failed":    "At least one server check failed. Nothing was queued. Fix the cause and run the command again.",
	"server_checks_required":  "This row has server checks. The server must run them. Run ssg attest evidence again with the flag --server-checks.",
	"no_server_checks":        "This row has no server checks.",
	"evidence_body_too_large": attestFlagsNext,
	"evidence_bad_command":    attestFlagsNext,
	"evidence_bad_rc":         attestFlagsNext,
	"evidence_bad_log_hash":   attestFlagsNext,
	"evidence_bad_git_sha":    attestFlagsNext,
	"evidence_bad_note":       attestFlagsNext,
	"evidence_bad_log":        attestFlagsNext,
	"attest_bad_body":         attestFlagsNext,
	"attest_bad_query":        "Check the flags: --os is darwin, linux or win32, and --rows has at most 100 row ids with commas between them.",
	"attest_not_in_build":     "Agent attest is not available in this build of ssg. Use the build that your team runs for parity checks.",
	"yielded_to_manual":       "A newer manual attestation is in the store. The check was not stored. Review the manual cell.",
}

func attestNext(code string) string {
	if t, ok := attestNextTexts[code]; ok {
		return t
	}
	return "The server refused the call. The code names the reason."
}

func attestNewClient() *http.Client {
	return &http.Client{
		Timeout: attestCLICallTimeout,
		Transport: &http.Transport{
			DialContext: func(c context.Context, _, _ string) (net.Conn, error) { return attestDial(c) },
		},
	}
}

func attestMint(ctx context.Context, out io.Writer, client *http.Client, path string, body []byte) (string, error) {
	status, reply, err := attestPost(ctx, client, path, "", body)
	if err != nil {
		return "", attestRefuseOut(out, "unreachable", attestExitUnreachable, "")
	}
	if status != http.StatusOK {
		return "", attestRefuseFromReply(out, status, reply)
	}
	var minted struct {
		Credential string `json:"credential"`
	}
	if json.Unmarshal(reply, &minted) != nil || minted.Credential == "" {
		return "", attestRefuseOut(out, "attest_bad_reply", attestExitRefused, "")
	}
	return minted.Credential, nil
}

func runAttest(ctx context.Context, out io.Writer, featureID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !attestAvailable {
		return attestRefuseOut(out, "attest_not_in_build", attestExitUnreachable, "")
	}
	if !attestFeatureOK(featureID) {
		return attestRefuseOut(out, "attest_bad_feature_id", attestExitUnreachable, "The feature id has a bad shape. Use lower-case letters, digits, '.', '_' and '-'.")
	}
	client := attestNewClient()
	defer client.CloseIdleConnections()

	body, _ := json.Marshal(map[string]string{"featureId": featureID})
	credential, err := attestMint(ctx, out, client, attestCLIMintPath, body)
	if err != nil {
		return err
	}

	status, useReply, err := attestPost(ctx, client, attestCLIUsePath, credential, body)
	credential = ""
	if err != nil {
		return attestRefuseOut(out, "unreachable", attestExitUnreachable, "")
	}
	if status != http.StatusOK {
		return attestRefuseFromReply(out, status, useReply)
	}
	var v attestVerdictOut
	if json.Unmarshal(useReply, &v) != nil || !v.OK {
		return attestRefuseOut(out, "attest_bad_reply", attestExitRefused, "")
	}
	v.FeatureID, v.OS, v.Status, v.Attestation, v.AuditID, v.Origin =
		attestClean(v.FeatureID), attestClean(v.OS), attestClean(v.Status), attestClean(v.Attestation), attestClean(v.AuditID), attestClean(v.Origin)
	v.Checks = attestCleanChecks(v.Checks)
	b, _ := json.Marshal(v)
	_, _ = fmt.Fprintln(out, string(b))
	return nil
}

func attestClean(s string) string {
	if len(s) > 80 {
		s = s[:80]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func attestPost(ctx context.Context, client *http.Client, path, credential string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1"+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if credential != "" {
		req.Header.Set(attestCLIHeader, credential)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, attestCLIMaxBody))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, b, nil
}

func attestRefuseFromReply(out io.Writer, status int, reply []byte) error {
	var r struct {
		Code   string          `json:"code"`
		Checks *attestChecksIn `json:"checks"`
	}
	_ = json.Unmarshal(reply, &r)
	code := r.Code
	if !attestCodeOK(code) {
		code = fmt.Sprintf("http_%d", status)
	}
	return attestRefuseOutChecks(out, code, attestExitRefused, "", attestCleanChecks(r.Checks))
}

func attestRefuseOut(out io.Writer, code string, exit int, next string) error {
	return attestRefuseOutChecks(out, code, exit, next, nil)
}

func attestRefuseOutChecks(out io.Writer, code string, exit int, next string, checks *attestChecksIn) error {
	if next == "" {
		next = attestNext(code)
	}
	b, _ := json.Marshal(attestRefusalOut{OK: false, Code: code, Next: next, Checks: checks})
	_, _ = fmt.Fprintln(out, string(b))
	return &attestExitError{code: exit}
}
