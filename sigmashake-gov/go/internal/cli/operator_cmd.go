package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/operators"
	"github.com/spf13/cobra"
)

var operatorNow = time.Now

var operatorWarnf = func(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
}

const operatorAuditWait = 5 * time.Second

func recordOperatorAdmin(action, id string) {
	d, err := db.Open(config.DBPath())
	if err != nil {
		operatorWarnf("warning: operator audit row not written: %v", err)
		return
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), operatorAuditWait)
	defer cancel()
	err = d.InsertOperatorAccess(ctx, db.OperatorAccess{
		TS:          operatorNow().UnixMilli(),
		PrincipalID: "cli",
		Role:        "owner",
		Method:      "CLI",
		Pattern:     "ssg operator " + action + " " + id,
		Class:       "operator_admin",
		Decision:    "allow",
	})
	if err != nil {
		operatorWarnf("warning: operator audit row not written: %v", err)
	}
}

func newOperatorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "operator",
		Short: "Manage named dashboard operators (add, list, revoke, rotate, set-role)",
		Long: "A named operator is a dashboard credential with a role: viewer, auditor,\n" +
			"operator or admin. The command writes operators.json in the data directory.\n" +
			"It makes no network call. A token is shown one time, by add and rotate.\n" +
			"A governed agent cannot run this command.",
	}
	cmd.AddCommand(newOperatorAddCmd(), newOperatorListCmd(), newOperatorRevokeCmd(), newOperatorRotateCmd(), newOperatorSetRoleCmd())
	return cmd
}

func newOperatorSetRoleCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-role <id> <viewer|auditor|operator|admin>",
		Short: "Change the role of a named operator (its token stays the same)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := parseOperatorRole(args[1])
			if err != nil {
				return err
			}
			if err := operators.SetRole(operators.DefaultPath(), args[0], r); err != nil {
				return operatorError(err, args[0])
			}
			recordOperatorAdmin("set-role", args[0]+" "+string(r))
			fmt.Fprintf(cmd.OutOrStdout(), "Operator %s now has the role %s.\n", args[0], r)
			return nil
		},
	}
}

func newOperatorAddCmd() *cobra.Command {
	var role string
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "add <name> --role <viewer|auditor|operator|admin> [--ttl <duration>]",
		Short: "Add a named operator and print its token one time",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := parseOperatorRole(role)
			if err != nil {
				return err
			}
			if err := checkOperatorTTL(ttl); err != nil {
				return err
			}
			op, token, err := operators.Mint(operators.DefaultPath(), args[0], r, ttl, operatorNow())
			if err != nil {
				return operatorError(err, "")
			}
			recordOperatorAdmin("add", op.ID)
			printOperatorToken(cmd.OutOrStdout(), "added", op, token)
			return nil
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "Role: viewer, auditor, operator or admin (required)")
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "Token life, for example 720h (default 720h, 30 days)")
	return cmd
}

func newOperatorListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the named operators (never prints a token or a hash)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			list, err := operators.List(operators.DefaultPath())
			if err != nil {
				return operatorError(err, "")
			}
			printOperatorList(cmd.OutOrStdout(), list, operatorNow())
			return nil
		},
	}
}

func newOperatorRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke a named operator (its token stops at once)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := operators.Revoke(operators.DefaultPath(), args[0], operatorNow()); err != nil {
				return operatorError(err, args[0])
			}
			recordOperatorAdmin("revoke", args[0])
			fmt.Fprintf(cmd.OutOrStdout(), "Operator %s revoked.\n", args[0])
			return nil
		},
	}
}

func newOperatorRotateCmd() *cobra.Command {
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "rotate <id> [--ttl <duration>]",
		Short: "Give a named operator a new token and print it one time",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkOperatorTTL(ttl); err != nil {
				return err
			}
			op, token, err := operators.Rotate(operators.DefaultPath(), args[0], ttl, operatorNow())
			if err != nil {
				return operatorError(err, args[0])
			}
			recordOperatorAdmin("rotate", op.ID)
			printOperatorToken(cmd.OutOrStdout(), "rotated", op, token)
			return nil
		},
	}
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "Token life, for example 720h (default 720h, 30 days)")
	return cmd
}

func parseOperatorRole(s string) (operators.Role, error) {
	r, ok := operators.ParseRole(s)
	if !ok {
		return "", fmt.Errorf("role %q is not valid: use viewer, auditor, operator or admin", s)
	}
	return r, nil
}

func checkOperatorTTL(ttl time.Duration) error {
	if ttl < 0 {
		return errors.New("--ttl must not be negative")
	}
	if ttl > operators.MaxTTL {
		return errors.New("--ttl must not be more than 365 days (8760h)")
	}
	return nil
}

func operatorError(err error, id string) error {
	switch {
	case errors.Is(err, operators.ErrNotFound):
		return fmt.Errorf("no operator has id %q (run `ssg operator list`)", id)
	case errors.Is(err, operators.ErrRevoked):
		return fmt.Errorf("operator %q is revoked and cannot be rotated: add a new operator", id)
	case errors.Is(err, operators.ErrNameTaken):
		return errors.New("an active operator has this name: revoke it first or use another name")
	case errors.Is(err, operators.ErrBadName):
		return errors.New("name must have 1 to 64 characters, no control character and no bidi format character")
	}
	return fmt.Errorf("operator store: %w", err)
}

func printOperatorToken(out io.Writer, verb string, op operators.Operator, token string) {
	fmt.Fprintf(out, "Operator %s %s: id %s, role %s, expires %s.\n",
		op.Name, verb, op.ID, op.Role, formatOperatorTime(op.ExpiresAt))
	fmt.Fprintln(out, "This token is shown one time. Copy it now: it cannot be shown again.")
	fmt.Fprintln(out, token)
}

func printOperatorList(out io.Writer, list []operators.Operator, now time.Time) {
	if len(list) == 0 {
		fmt.Fprintln(out, "No named operators.")
		return
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tROLE\tSOURCE\tCREATED\tEXPIRES\tSTATUS")
	for _, op := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", op.ID, op.Name, op.Role, op.Source,
			formatOperatorTime(op.CreatedAt), formatOperatorTime(op.ExpiresAt), operatorStatus(op, now))
	}
	_ = tw.Flush()
}

func operatorStatus(op operators.Operator, now time.Time) string {
	switch {
	case op.RevokedAt != nil:
		return "revoked"
	case now.UnixMilli() >= op.ExpiresAt:
		return "expired"
	}
	return "active"
}

func formatOperatorTime(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}
