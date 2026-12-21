package cli

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditexport"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/spf13/cobra"
)

const (
	auditExportMCPDefaultLimit = 1000
	auditExportMCPMaxLimit     = 10000
)

func newAuditExportCmd() *cobra.Command {
	var since, until, format, out, session, decision string
	var sign bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export the local audit log as JSON Lines or CSV",
		Long: "Export the local audit log as JSON Lines (default) or CSV. Rows stream in time order.\n" +
			"Secrets in the stored input are masked again on export. In CSV, encoding/csv drops a bare\n" +
			"CR inside a cell; use JSON Lines when the input must stay byte-exact.\n\n" +
			"--since and --until take an RFC 3339 time (2026-06-14T02:00:00Z), a date (2026-06-14),\n" +
			"or a duration back from now (90m, 24h, 7d). --decision takes allow, deny, ask\n" +
			"(and log, shadow, force). A deny is stored as block.\n\n" +
			"With --out, ssg writes the file with mode 0600 through a temp file and a rename.\n" +
			"Without --out, ssg writes to stdout.",
		Example: "  ssg audit export --since 7d --format csv --out audit-week.csv\n" +
			"  ssg audit export --decision deny --session sess-123 > denies.jsonl",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(c *cobra.Command, _ []string) error {
			return runAuditExportWith(c, since, until, format, out, session, decision, sign)
		},
	}
	f := cmd.Flags()
	f.StringVar(&since, "since", "", "start time: RFC 3339, a date, or a duration (24h, 7d)")
	f.StringVar(&until, "until", "", "end time: same formats as --since")
	f.StringVar(&format, "format", "jsonl", "output format: jsonl or csv")
	f.StringVar(&out, "out", "", "write to this file (mode 0600) instead of stdout")
	f.StringVar(&session, "session", "", "only rows of this session id")
	f.StringVar(&decision, "decision", "", "only this decision: allow, deny, ask, log, shadow, force")
	f.BoolVar(&sign, "sign", false, "sign the export with the local Ed25519 key; needs --out; writes <out>.sig.json")
	return cmd
}

func runAuditExport(c *cobra.Command, since, until, format, outPath, session, decision string) error {
	return runAuditExportWith(c, since, until, format, outPath, session, decision, false)
}

func runAuditExportWith(c *cobra.Command, since, until, format, outPath, session, decision string, sign bool) error {
	signKey, err := auditExportLoadSignKey(sign, outPath)
	if err != nil {
		return err
	}
	opts, err := auditexport.BuildOptions(since, until, format, session, decision, time.Now(), server.MaskAuditSecrets)
	if err != nil {
		return fmt.Errorf("ssg audit export: %w", err)
	}

	q, closeDB, err := auditExportOpenQuerier()
	if err != nil {
		return err
	}
	defer closeDB()

	ctx := c.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	var undecryptable int64
	write := func(w io.Writer) (int64, error) {
		res, err := auditexport.ExportResult(ctx, q, w, opts)
		undecryptable = res.Undecryptable
		return res.Written, err
	}

	if outPath == "" || outPath == "-" {
		err = auditExportToStdout(c, write)
	} else {
		err = auditExportToOutPath(c, outPath, sign, signKey, write)
	}
	if err != nil {
		return err
	}
	if undecryptable > 0 {
		return fmt.Errorf("ssg audit export: %d rows could not be decrypted (key unavailable); see `ssg audit key status`", undecryptable)
	}
	return nil
}

func auditExportLoadSignKey(sign bool, outPath string) (ed25519.PrivateKey, error) {
	if !sign {
		return nil, nil
	}
	signKey, err := auditExportSignPrepare(outPath)
	if err != nil {
		return nil, fmt.Errorf("ssg audit export: %w", err)
	}
	return signKey, nil
}

func auditExportOpenQuerier() (auditexport.Querier, func(), error) {
	dbPath := config.DBPath()
	if _, statErr := os.Stat(dbPath); statErr != nil {
		return nil, func() {}, nil
	}
	database, openErr := db.OpenReadOnly(dbPath)
	if openErr != nil {
		return nil, func() {}, fmt.Errorf("ssg audit export: open audit database: %w", openErr)
	}
	return database.SQLDB(), func() { _ = database.Close() }, nil
}

func auditExportToStdout(c *cobra.Command, write func(io.Writer) (int64, error)) error {
	bw := bufio.NewWriterSize(c.OutOrStdout(), 64<<10)
	_, err := write(bw)
	if ferr := bw.Flush(); err == nil {
		err = ferr
	}
	if err != nil {
		return fmt.Errorf("ssg audit export: %w", err)
	}
	return nil
}

func auditExportToOutPath(c *cobra.Command, outPath string, sign bool, signKey ed25519.PrivateKey, write func(io.Writer) (int64, error)) error {
	if sign {
		n, err := auditExportSignedToFile(outPath, signKey, write)
		if err != nil {
			return fmt.Errorf("ssg audit export: %w", err)
		}
		fmt.Fprintf(c.ErrOrStderr(), "Exported %d rows to %s and signed to %s\n", n, outPath, auditSigPath(outPath))
		return nil
	}

	n, err := auditExportToFile(outPath, write)
	if err != nil {
		return fmt.Errorf("ssg audit export: %w", err)
	}
	fmt.Fprintf(c.ErrOrStderr(), "Exported %d rows to %s\n", n, outPath)
	return nil
}

func auditExportToFile(path string, write func(io.Writer) (int64, error)) (n int64, err error) {
	tmpName, n, err := auditExportWriteTemp(path, write)
	if err != nil {
		return n, err
	}
	if err = os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return n, fmt.Errorf("rename: %w", err)
	}
	return n, nil
}

func auditExportWriteTemp(path string, write func(io.Writer) (int64, error)) (tmpName string, n int64, err error) {
	dir := filepath.Dir(path)
	if err = auditExportRejectDir(path); err != nil {
		return "", 0, err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return "", 0, fmt.Errorf("create temp file: %w", err)
	}
	name := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(name)
			tmpName = ""
		}
	}()
	if err = auditExportChmodTemp(tmp); err != nil {
		return "", 0, err
	}
	if n, err = auditExportFillTemp(tmp, write); err != nil {
		return "", n, err
	}
	return name, n, nil
}

func auditExportRejectDir(path string) error {
	if st, serr := os.Stat(path); serr == nil && st.IsDir() {
		return fmt.Errorf("--out %q is a directory", path)
	}
	return nil
}

func auditExportChmodTemp(tmp *os.File) error {
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		return fmt.Errorf("set file mode: %w", err)
	}
	return nil
}

func auditExportFillTemp(tmp *os.File, write func(io.Writer) (int64, error)) (int64, error) {
	bw := bufio.NewWriterSize(tmp, 64<<10)
	n, err := write(bw)
	if err != nil {
		return n, err
	}
	if err = bw.Flush(); err != nil {
		return n, fmt.Errorf("write: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		return n, fmt.Errorf("sync: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return n, fmt.Errorf("close: %w", err)
	}
	return n, nil
}

func mcpAuditExportTools() []mcpToolDef {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	return []mcpToolDef{{
		Name: "ssg_audit_export",
		Description: "Export the local audit log as JSON Lines or CSV, oldest first, with filters. " +
			"Secrets are masked. " +
			"Returns at most `limit` rows (default 1000, max 10000).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"since":    str("Start: RFC 3339 time, a date, or a duration back from now (24h, 7d)."),
				"until":    str("End: same formats as since."),
				"format":   map[string]any{"type": "string", "enum": []string{"jsonl", "csv"}, "description": "Output format (default jsonl)."},
				"session":  str("Only rows of this session id."),
				"decision": map[string]any{"type": "string", "enum": []string{"allow", "deny", "ask", "log", "shadow", "force"}, "description": "Only this decision."},
				"limit":    map[string]any{"type": "number", "description": "Maximum rows (default 1000, max 10000)."},
			},
			"required": []string{},
		},
	}}
}

func mcpHandleAuditExport(args json.RawMessage) mcpToolResult {
	var a struct {
		Since    string `json:"since"`
		Until    string `json:"until"`
		Format   string `json:"format"`
		Session  string `json:"session"`
		Decision string `json:"decision"`
		Limit    int64  `json:"limit"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return mcpErrorResult("Invalid arguments: " + err.Error())
		}
	}
	opts, err := auditexport.BuildOptions(a.Since, a.Until, a.Format, a.Session, a.Decision, time.Now(), server.MaskAuditSecrets)
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	opts.Limit = a.Limit
	if opts.Limit <= 0 {
		opts.Limit = auditExportMCPDefaultLimit
	}
	if opts.Limit > auditExportMCPMaxLimit {
		opts.Limit = auditExportMCPMaxLimit
	}

	dbPath := config.DBPath()
	if _, statErr := os.Stat(dbPath); statErr != nil {
		return mcpTextResult("", false)
	}
	database, err := db.OpenReadOnly(dbPath)
	if err != nil {
		return mcpErrorResult("open audit database: " + err.Error())
	}
	defer func() { _ = database.Close() }()

	var sb strings.Builder
	res, err := auditexport.ExportResult(context.Background(), database.SQLDB(), &sb, opts)
	if err != nil {
		return mcpErrorResult(err.Error())
	}
	if res.Undecryptable > 0 {
		return mcpErrorResult(fmt.Sprintf("%d rows could not be decrypted (key unavailable); see `ssg audit key status`", res.Undecryptable))
	}
	return mcpTextResult(sb.String(), false)
}
