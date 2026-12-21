package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/auditkeys"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

var auditKeyManager = auditkeys.NewManager

const auditKeyOpTimeout = 30 * time.Second

func auditKeyConfigPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	return filepath.Join(config.ProjectRoot(), ".sigmashake", "config.toml")
}

type auditKeySeal struct {
	Kid         string `json:"kid"`
	Fingerprint string `json:"fingerprint"`
	Active      bool   `json:"active"`
}

//goperf:ignore GP001 wire key order
type auditKeyStatus struct {
	Protection        string           `json:"protection"`
	ProtectionWhy     string           `json:"protection_why"`
	KeyfilePresent    bool             `json:"keyfile_present"`
	KeyfileMode       string           `json:"keyfile_mode,omitempty"`
	Encryption        string           `json:"encryption"`
	Provider          string           `json:"provider,omitempty"`
	KEKReachable      bool             `json:"kek_reachable"`
	KEKReason         string           `json:"kek_reason,omitempty"`
	ActiveKid         string           `json:"active_kid,omitempty"`
	Kids              []string         `json:"kids"`
	SealKeys          []auditKeySeal   `json:"seal_keys"`
	RowsPerKid        map[string]int64 `json:"rows_per_kid"`
	PlaintextRows     int64            `json:"plaintext_rows"`
	UndecryptableRows int64            `json:"undecryptable_rows"`
}

func auditKeyCtx(c *cobra.Command) (context.Context, context.CancelFunc) {
	base := c.Context()
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(base, auditKeyOpTimeout)
}

func newAuditKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "key",
		Short: "Inspect and rotate the audit input protection keys",
		Long: "Inspect and rotate the keys that protect the stored input of audit rows.\n\n" +
			"  status        show protection, key store reachability, key ids and row counts\n" +
			"  rotate        add a new data key and make it active (old rows still open)\n" +
			"  rotate-seal   add a new audit-seal key and retire the old one\n" +
			"  rotate-kek    move the key-encryption key to a new one, optionally in another store\n" +
			"  prune <kid>   remove a data key that no row uses (never the active key)\n" +
			"  decrypt       turn protection off and write sealed inputs back as plaintext (terminal only)\n" +
			"  encrypt       record protection as on again; the daemon seals old rows",
	}
	cmd.AddCommand(newAuditKeyStatusCmd(), newAuditKeyRotateCmd(), newAuditKeyRotateSealCmd(), newAuditKeyRotateKEKCmd(),
		newAuditKeyPruneCmd(), newAuditKeyDecryptCmd(), newAuditKeyEncryptCmd())
	return cmd
}

func newAuditKeyStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show audit protection, key store reachability, key ids and row counts",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			ctx, cancel := auditKeyCtx(c)
			defer cancel()
			st, err := auditKeyCollectStatus(ctx, auditKeyManager())
			if err != nil {
				return fmt.Errorf("audit key status: %w", err)
			}
			return auditKeyPrintStatus(c.OutOrStdout(), st, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newAuditKeyRotateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rotate",
		Short: "Add a new data key and make it active; old rows still open",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			m := auditKeyManager()
			ctx, cancel := auditKeyCtx(c)
			defer cancel()
			kid, err := auditcrypt.RotateDEK(ctx, m.Path, m.Resolver())
			if err != nil {
				return fmt.Errorf("audit key rotate: %w", err)
			}
			fmt.Fprintf(c.OutOrStdout(), "Active data key is now %s. Restart a running daemon or serve to seal new rows under it.\n", kid)
			return nil
		},
	}
}

func newAuditKeyRotateSealCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rotate-seal",
		Short: "Add a new audit-seal key and retire the old one (its public key stays for verify)",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			m := auditKeyManager()
			ctx, cancel := auditKeyCtx(c)
			defer cancel()
			kid, err := auditcrypt.RotateSeal(ctx, m.Path, m.Resolver())
			if err != nil {
				return fmt.Errorf("audit key rotate-seal: %w", err)
			}
			fmt.Fprintf(c.OutOrStdout(), "Active audit-seal key is now %s. Record its fingerprint off-box. Restart a running daemon or serve to sign with it.\n", kid)
			return nil
		},
	}
}

func newAuditKeyRotateKEKCmd() *cobra.Command {
	var provider string
	cmd := &cobra.Command{
		Use:   "rotate-kek",
		Short: "Move the keyring under a new key-encryption key, optionally in another key store",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			m := auditKeyManager()
			ctx, cancel := auditKeyCtx(c)
			defer cancel()
			target := strings.TrimSpace(provider)
			if target == "" {
				pub, err := auditcrypt.ReadPublic(m.Path)
				if err != nil {
					return fmt.Errorf("audit key rotate-kek: %w", err)
				}
				target = pub.Provider
			}
			if target != "file" && target != "keychain" {
				return fmt.Errorf("audit key rotate-kek: unknown provider %q (use file or keychain)", target)
			}
			store, err := m.Resolver()(target)
			if err != nil {
				return fmt.Errorf("audit key rotate-kek: %w", err)
			}
			err = auditcrypt.RewrapKEK(ctx, m.Path, m.Resolver(), store)
			switch {
			case errors.Is(err, auditcrypt.ErrOldKEKRemains):
				fmt.Fprintln(c.ErrOrStderr(), "warning: the old key-encryption key could not be deleted from its store; delete it by hand")
			case err != nil:
				return fmt.Errorf("audit key rotate-kek: %w", err)
			}
			fmt.Fprintf(c.OutOrStdout(), "Keyring is now under a new key-encryption key in the %s store.\n", target)
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "key store for the new key-encryption key: file or keychain (default: the current one)")
	return cmd
}

func auditKeyCollectStatus(ctx context.Context, m *auditkeys.Manager) (auditKeyStatus, error) {
	st := auditKeyStatus{Kids: []string{}, SealKeys: []auditKeySeal{}, RowsPerKid: map[string]int64{}, Encryption: "none"}
	cfg := auditKeyConfigPath()

	pub, err := auditcrypt.ReadPublic(m.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		pub = nil
	case err != nil:
		return st, fmt.Errorf("keyring file unreadable or invalid")
	}

	on := auditkeys.ProtectionEnabled(cfg)
	st.Protection, st.ProtectionWhy = "off", "default"
	if on {
		st.Protection, st.ProtectionWhy = "on", "config"
		if auditkeys.ProtectionEnabled("") {
			st.ProtectionWhy = "default"
		}
	}
	if pub != nil {
		st.KeyfilePresent, st.Provider, st.Encryption = true, pub.Provider, pub.Encryption
		if fi, serr := os.Stat(m.Path); serr == nil {
			st.KeyfileMode = fmt.Sprintf("%04o", fi.Mode().Perm())
		}
		if pub.Encryption == auditcrypt.EncryptionOff {
			st.Protection, st.ProtectionWhy = "off", "keyfile"
		}
		st.ActiveKid, st.Kids = pub.ActiveDEK, pub.DEKKids
		for kid := range pub.SealKeys {
			st.SealKeys = append(st.SealKeys, auditKeySeal{Kid: kid, Fingerprint: kid, Active: kid == pub.SealActive})
		}
		sort.Slice(st.SealKeys, func(i, j int) bool { return st.SealKeys[i].Kid < st.SealKeys[j].Kid })
		st.KEKReachable, st.KEKReason = auditKeyProbeKEK(ctx, m, pub)
	} else {
		st.KEKReason = "no_keyfile"
	}

	dbPath := auditVerifyResolveDBPath("")
	if _, serr := os.Stat(dbPath); serr != nil {
		return st, nil
	}
	d, err := db.OpenReadOnly(dbPath)
	if err != nil {
		return st, fmt.Errorf("open audit database: %w", err)
	}
	defer d.Close()
	return st, auditKeyCountRows(ctx, d, &st)
}

func auditKeyProbeKEK(ctx context.Context, m *auditkeys.Manager, pub *auditcrypt.Public) (bool, string) {
	store, err := m.Resolver()(pub.Provider)
	if err != nil || store == nil {
		return false, "unavailable_or_locked"
	}
	kek, err := store.Get(ctx, pub.Account)
	for i := range kek {
		kek[i] = 0
	}
	switch {
	case err == nil:
		return true, ""
	case errors.Is(err, auditcrypt.ErrKEKNotFound):
		return false, "not_found"
	case errors.Is(err, auditcrypt.ErrKEKUnavailable):
		return false, "unavailable_or_locked"
	default:
		return false, "error"
	}
}

func auditKeyCountRows(ctx context.Context, d *db.DB, st *auditKeyStatus) error {
	var known int64
	for _, kid := range st.Kids {
		n, err := d.CountSensitiveRowsByKid(ctx, kid)
		if err != nil {
			return fmt.Errorf("count rows: %w", err)
		}
		st.RowsPerKid[kid] = n
		known += n
	}
	cipher, err := d.CountCiphertextRows(ctx)
	if err != nil {
		return fmt.Errorf("count rows: %w", err)
	}
	if st.UndecryptableRows = cipher - known; st.UndecryptableRows < 0 {
		st.UndecryptableRows = 0
	}
	if st.PlaintextRows, err = d.CountPlaintextSensitiveRows(ctx); err != nil {
		return fmt.Errorf("count rows: %w", err)
	}
	return nil
}

func auditKeyPrintStatus(w io.Writer, st auditKeyStatus, jsonOut bool) error {
	if jsonOut {
		b, err := json.MarshalIndent(st, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(b))
		return err
	}
	fmt.Fprintf(w, "protection:          %s (%s)\n", st.Protection, st.ProtectionWhy)
	fmt.Fprintf(w, "keyfile:             present=%t mode=%s encryption=%s\n", st.KeyfilePresent, st.KeyfileMode, st.Encryption)
	fmt.Fprintf(w, "key store:           %s reachable=%t %s\n", st.Provider, st.KEKReachable, st.KEKReason)
	fmt.Fprintf(w, "active data key:     %s\n", st.ActiveKid)
	for _, kid := range st.Kids {
		fmt.Fprintf(w, "  data key %s: %d rows\n", kid, st.RowsPerKid[kid])
	}
	for _, s := range st.SealKeys {
		fmt.Fprintf(w, "  seal key %s active=%t\n", s.Fingerprint, s.Active)
	}
	fmt.Fprintf(w, "plaintext rows:      %d\n", st.PlaintextRows)
	_, err := fmt.Fprintf(w, "undecryptable rows:  %d\n", st.UndecryptableRows)
	return err
}
