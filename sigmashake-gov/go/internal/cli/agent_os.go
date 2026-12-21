package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

func agentOSFileIsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	fd := f.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

var agentOSStdoutIsTTY = func() bool { return agentOSFileIsTerminal(os.Stdout) }

type agentOSStorageError struct{ msg string }

func (e *agentOSStorageError) Error() string { return e.msg }

type agentOSReasonError struct{ reason string }

func (e *agentOSReasonError) Error() string { return "agent-os token mint denied" }

func agentOSMintReason(err error) string {
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "agent-os signing key unavailable"):
		return "signing key unavailable"
	case strings.HasPrefix(msg, "agent-os verifier unavailable"):
		return "verifier write failed"
	case msg == "agent-os signing key corrupt":
		return "signing key corrupt"
	case msg == "agent-os jti generation failed",
		msg == "agent-os header encoding failed",
		msg == "agent-os claims encoding failed":
		return "token signing failed"
	}
	return "mint denied"
}

func requestAgentOSToken() (string, error) {
	minted, err := config.MintAgentOSToken(time.Now())
	if err != nil {
		var we *config.AgentOSWriteError
		if errors.As(err, &we) {
			return "", &agentOSStorageError{msg: fmt.Sprintf(
				"agent-os token unavailable: cannot write %s (%s); run outside the sandbox or make %s writable",
				we.Dir, we.ErrnoName(), we.Dir)}
		}
		return "", &agentOSReasonError{reason: agentOSMintReason(err)}
	}
	return minted.Token, nil
}

func newAgentOSCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agent-os",
		Short: "Internal Agent OS credential bridge",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newAgentOSTokenCmd(), newAgentOSRotateKeyCmd())
	return cmd
}

func newAgentOSTokenCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "token",
		Short:  "Mint a short-lived Agent OS token to a pipe",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if agentOSStdoutIsTTY() {
				return errors.New("agent-os token refuses interactive terminal output; pipe stdout to the Agent OS process")
			}
			token, err := requestAgentOSToken()
			if err != nil {
				var se *agentOSStorageError
				if errors.As(err, &se) {
					return se
				}
				var re *agentOSReasonError
				if errors.As(err, &re) {
					return fmt.Errorf("agent-os token unavailable: %s", re.reason)
				}
				return errors.New("agent-os token unavailable")
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), token)
			return err
		},
	}
}

func newAgentOSRotateKeyCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "rotate-key",
		Short:  "Rotate the local Agent OS signing key",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := config.RotateAgentOSSigningKey(time.Now()); err != nil {
				return errors.New("agent-os key rotation unavailable")
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "Agent OS signing key rotated.")
			return err
		},
	}
}
