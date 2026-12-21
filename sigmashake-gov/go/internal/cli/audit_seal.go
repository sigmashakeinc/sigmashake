package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

const auditSealTipLossPhrase = "acknowledge audit tip loss"

const auditSealMaxRaces = 5

type auditSealResult struct {
	Sealed              int    `json:"sealed"`
	TipLossAcknowledged bool   `json:"tip_loss_acknowledged"`
	Error               string `json:"error,omitempty"`
}

func newAuditSealCmd() *cobra.Command {
	var (
		jsonOut bool
		ackTip  bool
		dbPath  string
	)
	cmd := &cobra.Command{
		Use:   "seal",
		Short: "Seal the audit rows that wait for the chain sealer",
		Long: "Seal every audit row that has no chain position yet, the way the daemon's sealer does.\n" +
			"It is safe to run next to the daemon.\n\n" +
			"--acknowledge-tip-loss accepts that the row the signed chain tip names is gone: the\n" +
			"signed tip moves back to the last present sealed row and the signed tip_lost counter\n" +
			"goes up. It needs an interactive terminal and a typed phrase.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return auditRunSeal(c, dbPath, jsonOut, ackTip)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&ackTip, "acknowledge-tip-loss", false, "accept a lost chain tip row (terminal only)")
	f.StringVar(&dbPath, "db", "", "path to audit SQLite database (default: ~/.sigmashake/rules.db)")
	return cmd
}

func auditRunSeal(c *cobra.Command, dbPathArg string, jsonOut, ackTip bool) error {
	if ackTip {
		if !auditKeyStdinIsTTY() {
			return &auditKeyExitError{code: 2, msg: "audit seal: --acknowledge-tip-loss refused: it needs an interactive terminal"}
		}
		fmt.Fprintf(c.ErrOrStderr(), "This accepts that audit rows at the end of the chain are gone; verify keeps reporting the loss.\nType %q to continue: ", auditSealTipLossPhrase)
		line, _ := bufio.NewReader(c.InOrStdin()).ReadString('\n')
		if strings.TrimSpace(line) != auditSealTipLossPhrase {
			return &auditKeyExitError{code: 2, msg: "audit seal: the phrase did not match; nothing changed"}
		}
	}
	dbPath := auditVerifyResolveDBPath(dbPathArg)
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("audit seal: audit database not found: %s", dbPath)
	}
	loadCtx, cancel := auditKeyCtx(c)
	l, err := auditKeyManager().LoadOnly(loadCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("audit seal: load keyring: %w", err)
	}
	db.SetAuditKeyring(l.Keyring())
	db.SetAuditSigner(auditSealSigner{s: l.SealSigner()})

	d, err := db.Open(dbPath)
	if err != nil {
		return fmt.Errorf("audit seal: open audit database: %w", err)
	}
	defer d.Close()

	ctx := c.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	var res auditSealResult
	finish := func(runErr error) error {
		if runErr != nil {
			res.Error = runErr.Error()
		}
		if jsonOut {
			b, _ := json.MarshalIndent(res, "", "  ")
			fmt.Fprintln(c.OutOrStdout(), string(b))
		} else {
			fmt.Fprintf(c.OutOrStdout(), "Sealed %d audit rows.\n", res.Sealed)
		}
		return runErr
	}

	if ackTip {
		err := auditSealRetry(func() error { return d.AcknowledgeTipLoss(ctx) })
		switch {
		case err == nil:
			res.TipLossAcknowledged = true
		case errors.Is(err, db.ErrNoTipLoss):
			fmt.Fprintln(c.ErrOrStderr(), "note: the chain tip row is present; nothing to acknowledge")
		default:
			return finish(fmt.Errorf("audit seal: acknowledge tip loss: %w", err))
		}
	}
	races := 0
	for {
		n, err := d.SealPending(ctx, db.AuditSealMaxBatch)
		res.Sealed += n
		if db.IsAuditChainRace(err) {
			if races++; races > auditSealMaxRaces {
				return finish(fmt.Errorf("audit seal: %w", err))
			}
			continue
		}
		switch {
		case errors.Is(err, db.ErrChainTipMissing):
			return finish(fmt.Errorf("audit seal: the chain tip row is missing; run `ssg audit seal --acknowledge-tip-loss` in a terminal to continue: %w", err))
		case errors.Is(err, db.ErrScrubPending):
			return finish(fmt.Errorf("audit seal: the one-time input scrub has not finished; start the daemon and run this again: %w", err))
		case err != nil:
			return finish(fmt.Errorf("audit seal: %w", err))
		case n == 0:
			return finish(nil)
		}
	}
}

func auditSealRetry(op func() error) error {
	var err error
	for i := 0; i <= auditSealMaxRaces; i++ {
		if err = op(); !db.IsAuditChainRace(err) {
			return err
		}
	}
	return err
}
