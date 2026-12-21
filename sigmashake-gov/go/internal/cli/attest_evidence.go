package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

const (
	attestEvidenceMintPath = "/api/json/workspace/platform-parity/agent-evidence/credential"
	attestEvidenceUsePath  = "/api/json/workspace/platform-parity/agent-evidence"

	attestEvidenceCommandMax = 512
	attestEvidenceNoteMax    = 300
	attestEvidenceLogMax     = int64(1) << 30
	attestEvidenceGitTimeout = 5 * time.Second
)

var attestGitHead = func(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, attestEvidenceGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func attestEvidenceOS() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

type attestEvidenceOut struct {
	OK         bool   `json:"ok"`
	EvidenceID string `json:"evidenceId"`
	FeatureID  string `json:"featureId"`
	OS         string `json:"os"`
	Status     string `json:"status"`
	Next       string `json:"next"`

	Checks *attestChecksIn `json:"checks,omitempty"`
}

type attestEvidenceFlags struct {
	command string
	log     string
	sha     string
	note    string
	rc      int

	rcSet        bool
	serverChecks bool
}

func newAttestEvidenceCmd() *cobra.Command {
	var f attestEvidenceFlags
	cmd := &cobra.Command{
		Use:   "evidence <featureId>",
		Short: "Send evidence for a parity row that has no automatic check",
		Long: `ssg attest evidence <featureId> --command <text> --rc <code> --log <file> [--sha <git sha>] [--note <text>] [--server-checks]

Send the evidence of a check that you ran for one platform-parity row that the
server cannot check itself (a manual row, or a row that needs a person).

The server puts the entry in a queue as pending. The entry changes no parity
cell. A person looks at the queue in the browser and approves or rejects it.
Nothing becomes pass without that person.

You give the command that you ran, its exit code, and the log file of the run.
The command hashes the log file itself and sends the hash, not the file. The
git sha is the one of the current folder, unless you give --sha.

The server refuses a row that has an automatic check (use ssg attest <featureId>
for it), a row of another operating system, a second entry for the same row and
git sha that is still pending or approved.

A row that has server checks needs the flag --server-checks. The server then
runs the read-only checks of the row on its own side, before it queues the entry.
The checks cover only the server half of the row: the person still decides. If
all checks pass, the entry is queued with the results. If one check fails, the
server refuses (server_checks_failed) and queues nothing. If one check cannot
finish, the server refuses (server_checks_error) and queues nothing. A row that
has server checks and no flag gets server_checks_required.

The command needs no token and reads no file of secrets. It gets a short
credential from the server for this one row, uses it once and never prints it.

Output: one JSON line with ok, evidenceId, featureId, os, status and next. With
--server-checks it also has checks: runId, passed, failed, errored, resultSha256
and items (name, verdict, status, failures).
Exit code 0: the entry is queued. Exit code 1: the server refused. Exit code 2:
the command did not reach the server, or an argument is wrong.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f.rcSet = cmd.Flags().Changed("rc")
			return runAttestEvidence(cmd.Context(), cmd.OutOrStdout(), args[0], f)
		},
	}
	cmd.Flags().StringVar(&f.command, "command", "", "the command that you ran (at most 512 bytes)")
	cmd.Flags().IntVar(&f.rc, "rc", 0, "the exit code of that command (-255 to 255)")
	cmd.Flags().StringVar(&f.log, "log", "", "the log file of the run; the command hashes it")
	cmd.Flags().StringVar(&f.sha, "sha", "", "the git sha of the code that you checked (default: the sha of the current folder)")
	cmd.Flags().StringVar(&f.note, "note", "", "a short note for the reader (at most 300 bytes)")
	cmd.Flags().BoolVar(&f.serverChecks, "server-checks", false, "let the server run the read-only checks of the row before it queues the entry")
	return cmd
}

func attestEvidenceSafeText(s string, max int) bool {
	if len(s) > max || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

func attestEvidenceHex(s string, min, max int) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func attestHashLog(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	if fi.Size() > attestEvidenceLogMax {
		return "", errors.New("file too large")
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, attestEvidenceLogMax+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func attestEvidenceCheckArgs(featureID string, f attestEvidenceFlags) (code, next string) {
	switch {
	case !attestFeatureOK(featureID):
		return "attest_bad_feature_id", "The feature id has a bad shape. Use lower-case letters, digits, '.', '_' and '-'."
	case f.command == "" || !attestEvidenceSafeText(f.command, attestEvidenceCommandMax):
		return "evidence_bad_command", "Give --command with the text of the command: 1 to 512 bytes, no control character."
	case !f.rcSet || f.rc < -255 || f.rc > 255:
		return "evidence_bad_rc", "Give --rc with the exit code of the command: a number from -255 to 255."
	case f.log == "":
		return "evidence_bad_log", "Give --log with the path of the log file of the run."
	case !attestEvidenceSafeText(f.note, attestEvidenceNoteMax):
		return "evidence_bad_note", "The note is at most 300 bytes, with no control character."
	}
	return "", ""
}

func attestEvidenceSha(ctx context.Context, f attestEvidenceFlags) (sha, code, next string) {
	sha = strings.ToLower(strings.TrimSpace(f.sha))
	if sha == "" {
		head, err := attestGitHead(ctx)
		if err != nil {
			return "", "evidence_bad_git_sha", "The git sha of the current folder is not known. Run in a git folder, or give --sha."
		}
		sha = strings.ToLower(strings.TrimSpace(head))
	}
	if !attestEvidenceHex(sha, 7, 64) {
		return "", "evidence_bad_git_sha", "The git sha is 7 to 64 hex digits."
	}
	return sha, "", ""
}

func attestEvidencePrint(out io.Writer, useReply []byte) error {
	var r struct {
		OK         bool   `json:"ok"`
		EvidenceID string `json:"evidenceId"`
		FeatureID  string `json:"featureId"`
		OS         string `json:"os"`
		Status     string `json:"status"`

		Checks *attestChecksIn `json:"checks"`
	}
	if json.Unmarshal(useReply, &r) != nil || !r.OK {
		return attestRefuseOut(out, "attest_bad_reply", attestExitRefused, "")
	}
	res := attestEvidenceOut{
		OK:         true,
		EvidenceID: attestClean(r.EvidenceID),
		FeatureID:  attestClean(r.FeatureID),
		OS:         attestClean(r.OS),
		Status:     attestClean(r.Status),
		Next:       "The entry is pending. A person must approve it. It changes no parity cell.",
		Checks:     attestCleanChecks(r.Checks),
	}
	b, _ := json.Marshal(res)
	_, _ = fmt.Fprintln(out, string(b))
	return nil
}

func attestEvidenceUseBody(featureID, logHash, sha string, f attestEvidenceFlags) []byte {
	fields := map[string]any{
		"featureId": featureID,
		"os":        attestEvidenceOS(),
		"command":   f.command,
		"rc":        f.rc,
		"logSha256": logHash,
		"gitSha":    sha,
		"note":      f.note,
	}
	if f.serverChecks {
		fields["serverChecks"] = true
	}
	b, _ := json.Marshal(fields)
	return b
}

func runAttestEvidence(ctx context.Context, out io.Writer, featureID string, f attestEvidenceFlags) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !attestAvailable {
		return attestRefuseOut(out, "attest_not_in_build", attestExitUnreachable, "")
	}
	bad := func(code, next string) error {
		return attestRefuseOut(out, code, attestExitUnreachable, next)
	}
	if code, next := attestEvidenceCheckArgs(featureID, f); code != "" {
		return bad(code, next)
	}
	logHash, err := attestHashLog(f.log)
	if err != nil {
		return bad("evidence_bad_log", "The log file cannot be read as a regular file. Check the path.")
	}
	sha, code, next := attestEvidenceSha(ctx, f)
	if code != "" {
		return bad(code, next)
	}

	client := attestNewClient()
	defer client.CloseIdleConnections()

	mintBody, _ := json.Marshal(map[string]string{"featureId": featureID})
	credential, err := attestMint(ctx, out, client, attestEvidenceMintPath, mintBody)
	if err != nil {
		return err
	}

	useBody := attestEvidenceUseBody(featureID, logHash, sha, f)
	status, useReply, err := attestPost(ctx, client, attestEvidenceUsePath, credential, useBody)
	credential = ""
	if err != nil {
		return attestRefuseOut(out, "unreachable", attestExitUnreachable, "")
	}
	if status != http.StatusAccepted && status != http.StatusOK {
		return attestRefuseFromReply(out, status, useReply)
	}
	return attestEvidencePrint(out, useReply)
}
