package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

const (
	attestStatusMintPath = "/api/json/workspace/platform-parity/agent-status/credential"
	attestStatusUsePath  = "/api/json/workspace/platform-parity/agent-status"
	attestStatusFeature  = "status"
	attestStatusRowsMax  = 100
	attestStatusMaxBody  = 1 << 20
)

var attestStatusOSNames = []string{"darwin", "linux", "win32"}

type attestStatusFlags struct {
	os       string
	rows     string
	evidence bool
	json     bool
}

type attestStatusGradeOut struct {
	Status        string `json:"status"`
	Expected      int    `json:"expected"`
	Pass          int    `json:"pass"`
	StalePass     int    `json:"stalePass"`
	Partial       int    `json:"partial"`
	Fail          int    `json:"fail"`
	Unrecorded    int    `json:"unrecorded"`
	NotApplicable int    `json:"notApplicable"`
}

type attestStatusRowOut struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	Attestation   string `json:"attestation"`
	Origin        string `json:"origin"`
	LastCheckedAt int64  `json:"lastCheckedAt"`
	Stale         bool   `json:"stale"`
}

type attestStatusChecksOut struct {
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Errored int `json:"errored"`
}

type attestStatusEntryOut struct {
	ID           string                 `json:"id"`
	FeatureID    string                 `json:"featureId"`
	OS           string                 `json:"os"`
	Status       string                 `json:"status"`
	DecidedAt    int64                  `json:"decidedAt,omitempty"`
	RC           int                    `json:"rc"`
	ServerChecks *attestStatusChecksOut `json:"serverChecks,omitempty"`
}

type attestStatusOut struct {
	OK          bool                    `json:"ok"`
	OS          string                  `json:"os"`
	GeneratedAt int64                   `json:"generatedAt"`
	Store       string                  `json:"store"`
	Grade       attestStatusGradeOut    `json:"grade"`
	Rows        []attestStatusRowOut    `json:"rows"`
	Entries     *[]attestStatusEntryOut `json:"entries,omitempty"`
}

func newAttestStatusCmd() *cobra.Command {
	var f attestStatusFlags
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Read the parity results of one operating system, with no token",
		Long: `ssg attest status [--os <os>] [--rows <id,id,...>] [--evidence] [--json]

Read the platform-parity results of one operating system. The command only
reads. It records no cell and no entry.

The server counts the rows with the same code that grades the parity of each
operating system. The command prints the grade, and one line for each row that
is not pass.

The command needs no token and reads no file of secrets. The server finds the
calling process through the operating system. It gives this process a short
credential. The credential lives 15 minutes, works one time, and is valid on one
read route only. The command keeps it in memory and never prints it.

Grade: expected, pass, stalePass, partial, fail, unrecorded and notApplicable.
A pass cell is stale when it is older than 7 days. The --rows flag limits the
rows that are printed. The grade always counts all rows.

With --evidence the command also prints the entries of the evidence queue for
that operating system: id, featureId, status, decidedAt, rc and the counts of
the server checks. It never prints a log, a log path, a command text, a note or
the name of a person.

Output: text, or one JSON line with --json. The JSON line has ok, os,
generatedAt, store, grade, rows and, with --evidence, entries.
Exit code 0: the results are printed. Exit code 1: the server refused. Exit code
2: the command did not reach the server, or an argument is wrong.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runAttestStatus(cmd.Context(), cmd.OutOrStdout(), f)
		},
	}
	cmd.Flags().StringVar(&f.os, "os", "", "the operating system: darwin, linux or win32 (default: this host)")
	cmd.Flags().StringVar(&f.rows, "rows", "", "print only these rows (ids with commas); the grade still counts all rows")
	cmd.Flags().BoolVar(&f.evidence, "evidence", false, "also print the entries of the evidence queue for this operating system")
	cmd.Flags().BoolVar(&f.json, "json", false, "print one JSON line, not text")
	return cmd
}

func attestStatusOSOK(osKey string) bool {
	for _, k := range attestStatusOSNames {
		if k == osKey {
			return true
		}
	}
	return false
}

func attestStatusQuery(f attestStatusFlags) (url.Values, string) {
	osKey := f.os
	if osKey == "" {
		osKey = attestEvidenceOS()
	}
	if !attestStatusOSOK(osKey) {
		return nil, "The operating system is darwin, linux or win32."
	}
	q := url.Values{}
	q.Set("os", osKey)
	if f.rows != "" {
		ids := strings.Split(f.rows, ",")
		if len(ids) > attestStatusRowsMax {
			return nil, "Give at most 100 row ids."
		}
		for _, id := range ids {
			if !attestFeatureOK(id) {
				return nil, "A row id has a bad shape. Use lower-case letters, digits, '.', '_' and '-', with commas between the ids."
			}
		}
		q.Set("rows", f.rows)
	}
	if f.evidence {
		q.Set("evidence", "1")
	}
	return q, ""
}

func attestGet(ctx context.Context, client *http.Client, path string, query url.Values, credential string) (int, []byte, error) {
	target := "http://127.0.0.1" + path
	if len(query) > 0 {
		target = target + "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, err
	}
	if credential != "" {
		req.Header.Set(attestCLIHeader, credential)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, attestStatusMaxBody))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, b, nil
}

func runAttestStatus(ctx context.Context, out io.Writer, f attestStatusFlags) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !attestAvailable {
		return attestRefuseOut(out, "attest_not_in_build", attestExitUnreachable, "")
	}
	query, why := attestStatusQuery(f)
	if why != "" {
		return attestRefuseOut(out, "attest_bad_query", attestExitUnreachable, why)
	}
	client := attestNewClient()
	defer client.CloseIdleConnections()

	mintBody, _ := json.Marshal(map[string]string{"featureId": attestStatusFeature})
	credential, err := attestMint(ctx, out, client, attestStatusMintPath, mintBody)
	if err != nil {
		return err
	}
	status, reply, err := attestGet(ctx, client, attestStatusUsePath, query, credential)
	credential = ""
	if err != nil {
		return attestRefuseOut(out, "unreachable", attestExitUnreachable, "")
	}
	if status != http.StatusOK {
		return attestRefuseFromReply(out, status, reply)
	}
	var r attestStatusOut
	if json.Unmarshal(reply, &r) != nil || !r.OK {
		return attestRefuseOut(out, "attest_bad_reply", attestExitRefused, "")
	}
	r = attestStatusClean(r)
	if f.json {
		b, _ := json.Marshal(r)
		_, _ = fmt.Fprintln(out, string(b))
		return nil
	}
	attestStatusText(out, r)
	return nil
}

func attestStatusClean(r attestStatusOut) attestStatusOut {
	r.OS, r.Store, r.Grade.Status = attestClean(r.OS), attestClean(r.Store), attestClean(r.Grade.Status)
	rows := make([]attestStatusRowOut, 0, len(r.Rows))
	for _, row := range r.Rows {
		row.ID, row.Status = attestClean(row.ID), attestClean(row.Status)
		row.Attestation, row.Origin = attestClean(row.Attestation), attestClean(row.Origin)
		rows = append(rows, row)
	}
	r.Rows = rows
	if r.Entries != nil {
		entries := make([]attestStatusEntryOut, 0, len(*r.Entries))
		for _, e := range *r.Entries {
			e.ID, e.FeatureID = attestClean(e.ID), attestClean(e.FeatureID)
			e.OS, e.Status = attestClean(e.OS), attestClean(e.Status)
			entries = append(entries, e)
		}
		r.Entries = &entries
	}
	return r
}

func attestStatusIDs(rows []attestStatusRowOut, want func(attestStatusRowOut) bool) string {
	var ids []string
	for _, row := range rows {
		if want(row) {
			ids = append(ids, row.ID)
		}
	}
	return strings.Join(ids, ", ")
}

func attestStatusEntryLine(e attestStatusEntryOut) string {
	line := fmt.Sprintf("evidence %s  %s  %s  rc %d", e.ID, e.FeatureID, e.Status, e.RC)
	if e.ServerChecks == nil {
		return line
	}
	return fmt.Sprintf("%s  checks %d/%d/%d", line, e.ServerChecks.Passed, e.ServerChecks.Failed, e.ServerChecks.Errored)
}

func attestStatusText(out io.Writer, r attestStatusOut) {
	g := r.Grade
	_, _ = fmt.Fprintf(out, "os %s  store %s  status %s\n", r.OS, r.Store, g.Status)
	_, _ = fmt.Fprintf(out, "expected %d  pass %d  stale-pass %d  partial %d  fail %d  unrecorded %d  not-applicable %d\n",
		g.Expected, g.Pass, g.StalePass, g.Partial, g.Fail, g.Unrecorded, g.NotApplicable)
	lines := []struct {
		name string
		want func(attestStatusRowOut) bool
	}{
		{"fail", func(w attestStatusRowOut) bool { return w.Status == "fail" }},
		{"partial", func(w attestStatusRowOut) bool { return w.Status == "partial" }},
		{"unrecorded", func(w attestStatusRowOut) bool { return w.Status == "unrecorded" }},
		{"stale-pass", func(w attestStatusRowOut) bool { return w.Status == "pass" && w.Stale }},
	}
	for _, l := range lines {
		if ids := attestStatusIDs(r.Rows, l.want); ids != "" {
			_, _ = fmt.Fprintf(out, "%s: %s\n", l.name, ids)
		}
	}
	if r.Entries == nil {
		return
	}
	for _, e := range *r.Entries {
		_, _ = fmt.Fprintln(out, attestStatusEntryLine(e))
	}
}
