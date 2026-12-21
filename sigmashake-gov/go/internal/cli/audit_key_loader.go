package cli

import (
	"context"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/auditkeys"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

var auditKeyLoadOnly = func(ctx context.Context) (*auditcrypt.Loaded, error) {
	return auditkeys.NewManager().LoadOnly(ctx)
}

func auditKeyLoaderWanted(cmd *cobra.Command) bool {
	if cmd == nil {
		return true
	}
	for cmd.HasParent() && cmd.Parent().HasParent() {
		cmd = cmd.Parent()
	}
	if !cmd.HasParent() {
		return true
	}
	name := cmd.Name()
	return !(strings.HasPrefix(name, "hook") || name == "eval" || name == "probe")
}

type auditSealSigner struct{ s auditcrypt.SealSigner }

func (a auditSealSigner) Sign(msg []byte) []byte { return a.s.Sign(msg) }
func (a auditSealSigner) KeyID() string          { return a.s.KeyID }

func installAuditKeyLoader(root *cobra.Command, args []string) {
	cmd, _, _ := root.Find(args)
	if !auditKeyLoaderWanted(cmd) {
		return
	}
	db.SetAuditKeyLoader(func(ctx context.Context) (*auditcrypt.Keyring, error) {
		l, err := auditKeyLoadOnly(ctx)
		if err != nil {
			return nil, err
		}
		if s := l.SealSigner(); s.Sign != nil {
			db.SetAuditSigner(auditSealSigner{s: s})
		}
		return l.Keyring(), nil
	})
}
