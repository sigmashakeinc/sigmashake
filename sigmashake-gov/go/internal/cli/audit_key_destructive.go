package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/auditkeys"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

const auditKeyDecryptPhrase = "decrypt audit input"

const auditKeyDecryptMaxPasses = 8

var auditKeyStdinIsTTY = func() bool {
	fd := os.Stdin.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

type auditKeyExitError struct {
	code int
	msg  string
}

func (e *auditKeyExitError) Error() string    { return e.msg }
func (e *auditKeyExitError) SSGExitCode() int { return e.code }

func newAuditKeyPruneCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "prune <kid>",
		Short: "Remove a data key that no stored row uses (never the active key; no force)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			m := auditKeyManager()
			ctx, cancel := auditKeyCtx(c)
			defer cancel()
			kid := strings.TrimSpace(args[0])
			dbPath := auditVerifyResolveDBPath("")
			referenced := func(k string) (int64, error) {
				if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
					return 0, nil
				}
				d, err := db.OpenReadOnly(dbPath)
				if err != nil {
					return 0, fmt.Errorf("open audit database: %w", err)
				}
				defer d.Close()
				return d.CountSensitiveRowsByKid(ctx, k)
			}
			if err := auditcrypt.PruneDEK(ctx, m.Path, kid, referenced); err != nil {
				return fmt.Errorf("audit key prune: %w", err)
			}
			fmt.Fprintf(c.OutOrStdout(), "Data key %s removed. Ciphertext sealed under it can never be opened again.\n", kid)
			return nil
		},
	}
}

func newAuditKeyDecryptCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "decrypt",
		Short: "Turn input protection off and write every sealed audit input back as plaintext (terminal only)",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if !auditKeyStdinIsTTY() {
				return &auditKeyExitError{code: 2, msg: "audit key decrypt: refused: it needs an interactive terminal"}
			}
			fmt.Fprintf(c.ErrOrStderr(), "This writes every audit input to the database as readable text.\nType %q to continue: ", auditKeyDecryptPhrase)
			line, _ := bufio.NewReader(c.InOrStdin()).ReadString('\n')
			if strings.TrimSpace(line) != auditKeyDecryptPhrase {
				return &auditKeyExitError{code: 2, msg: "audit key decrypt: the phrase did not match; nothing changed"}
			}
			return auditKeyRunDecrypt(c)
		},
	}
}

func auditKeyRunDecrypt(c *cobra.Command) error {
	m := auditKeyManager()
	base := c.Context()
	if base == nil {
		base = context.Background()
	}
	loadCtx, cancel := auditKeyCtx(c)
	l, err := m.LoadOnly(loadCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("audit key decrypt: load keyring: %w", err)
	}
	if err := auditcrypt.SetEncryption(m.Path, false); err != nil {
		return fmt.Errorf("audit key decrypt: %w", err)
	}
	db.SetAuditKeyring(l.Keyring())
	db.SetAuditEncryptWrites(false)

	dbPath := auditVerifyResolveDBPath("")
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(c.OutOrStdout(), "Encryption is recorded off. There is no audit database yet.")
		return nil
	}
	d, err := db.Open(dbPath)
	if err != nil {
		return fmt.Errorf("audit key decrypt: open audit database: %w", err)
	}
	defer d.Close()
	if _, err := d.ScrubAuditInputSecrets(base, nil); err != nil {
		return fmt.Errorf("audit key decrypt: encryption is recorded off; input scrub: %w", err)
	}

	var audit, approvals int64
	for i := 0; i < auditKeyDecryptMaxPasses; i++ {
		res, err := d.EncryptSensitivePass(base, nil)
		audit += res.AuditRewritten
		approvals += res.ApprovalsRewritten
		if err != nil {
			return fmt.Errorf("audit key decrypt: encryption is recorded off; %d audit and %d approval rows converted before: %w", audit, approvals, err)
		}
		if res.AuditRewritten+res.ApprovalsRewritten == 0 {
			break
		}
	}
	left, err := d.CountCiphertextRows(base)
	if err != nil {
		return fmt.Errorf("audit key decrypt: %w", err)
	}
	fmt.Fprintf(c.OutOrStdout(), "Encryption is recorded off. Decrypted %d audit rows and %d approval rows; %d sealed rows left.\n", audit, approvals, left)
	if left > 0 {
		return fmt.Errorf("audit key decrypt: %d rows are still sealed (their key is not in the keyring)", left)
	}
	return nil
}

func newAuditKeyEncryptCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "encrypt",
		Short: "Record input protection as on again; the daemon seals old rows within 60 s",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			m := auditKeyManager()
			if err := auditcrypt.SetEncryption(m.Path, true); err != nil {
				return fmt.Errorf("audit key encrypt: %w", err)
			}
			fmt.Fprintln(c.OutOrStdout(), "Encryption is recorded on. The daemon seals old rows within 60 s.")
			if !auditkeys.ProtectionEnabled(auditKeyConfigPath()) {
				fmt.Fprintln(c.ErrOrStderr(), "note: protection is still off in config.toml; set protection = \"on\" under [audit] so the daemon seals")
			}
			return nil
		},
	}
}
