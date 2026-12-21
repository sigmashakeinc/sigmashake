package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/remote"
	"github.com/spf13/cobra"
)

var (
	remoteDiscover  = remote.Discover
	remoteRenderQR  = remote.RenderQR
	remoteDialProbe = func(addr string) error {
		c, err := net.DialTimeout("tcp", addr, 1500*time.Millisecond)
		if err != nil {
			return err
		}
		return c.Close()
	}
)

func newRemoteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remote",
		Short: "Opt-in remote control over Tailscale (pair, revoke, status)",
		Long: "Remote mode lets a native app on your Tailscale tailnet control governed\n" +
			"terminal sessions and Claude Code cloud sessions on this host.\n" +
			"`ssg serve` starts a second listener on port 5601 when remote mode is on.\n" +
			"The listener binds only to the Tailscale IPv4 address of this host.\n" +
			"Turn remote mode on with `ssg remote enable` or with SSG_REMOTE=1.",
	}
	cmd.AddCommand(newRemoteEnableCmd(true))
	cmd.AddCommand(newRemoteEnableCmd(false))
	cmd.AddCommand(newRemotePairCmd())
	cmd.AddCommand(newRemoteRevokeCmd())
	cmd.AddCommand(newRemoteStatusCmd())
	cmd.AddCommand(newRemotePeerCmd())
	return cmd
}

func newRemotePeerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "peer",
		Short: "Manage paired peer hosts (add, list, remove)",
		Long: "A paired peer is another host on your tailnet that runs `ssg remote enable`.\n" +
			"Its pair link (from `ssg remote pair` on that host) is stored with mode 0600.\n" +
			"The token is never printed.",
	}
	cmd.AddCommand(newRemotePeerAddCmd())
	cmd.AddCommand(newRemotePeerListCmd())
	cmd.AddCommand(newRemotePeerRemoveCmd())
	return cmd
}

func peerLinkArg(cmd *cobra.Command, arg string) (string, error) {
	if arg != "-" {
		return arg, nil
	}
	sc := bufio.NewScanner(cmd.InOrStdin())
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return "", err
		}
		return "", errors.New("no pair link on stdin")
	}
	return strings.TrimSpace(sc.Text()), nil
}

func newRemotePeerAddCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "add <link|->",
		Short: "Store the pair link of another host",
		Long:  "Pass the link as the argument, or `-` to read it from stdin. Prefer `-` so that the token is not in the process list.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			link, err := peerLinkArg(cmd, args[0])
			if err != nil {
				return fmt.Errorf("remote peer add: %w", err)
			}
			p, err := remote.AddPeerFromLink(link, name)
			if errors.Is(err, remote.ErrBadPeerName) {
				return fmt.Errorf("remote peer add: %w (pass --name <name>)", err)
			}
			if err != nil {
				return fmt.Errorf("remote peer add: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Paired peer %s at %s\n", p.Name, p.BaseURL)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name for the peer (default: from the link or the host)")
	return cmd
}

func newRemotePeerListCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List paired peers (never prints tokens)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			peers, err := remote.ListPeers()
			if err != nil {
				return fmt.Errorf("remote peer list: %w", err)
			}
			out := cmd.OutOrStdout()
			if asJSON {
				type row struct {
					Name         string `json:"name"`
					BaseURL      string `json:"base_url"`
					AddedAt      int64  `json:"added_at"`
					TokenPresent bool   `json:"token_present"`
				}
				rows := make([]row, 0, len(peers))
				for _, p := range peers {
					rows = append(rows, row{p.Name, p.BaseURL, p.AddedAt, p.Token != ""})
				}
				raw, err := json.MarshalIndent(rows, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(out, string(raw))
				return nil
			}
			if len(peers) == 0 {
				fmt.Fprintln(out, "No paired peers. Add one with `ssg remote peer add <link>`.")
				return nil
			}
			for _, p := range peers {
				fmt.Fprintf(out, "%s  %s  token: %s\n", p.Name, p.BaseURL, presence(p.Token != ""))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

func newRemotePeerRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name>",
		Short: "Forget a paired peer",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			removed, err := remote.RemovePeer(args[0])
			if err != nil {
				return fmt.Errorf("remote peer remove: %w", err)
			}
			if !removed {
				return fmt.Errorf("remote peer remove: no paired peer named %q", args[0])
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed peer %s\n", args[0])
			return nil
		},
	}
}

func newRemoteEnableCmd(on bool) *cobra.Command {
	use, short := "disable", "Turn remote mode off (removes the persisted setting)"
	if on {
		use, short = "enable", "Turn remote mode on (persisted; restart `ssg serve` to apply)"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := remote.SetEnabled(on); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if on {
				fmt.Fprintln(out, "Remote mode is on. Restart `ssg serve` to start the listener on port "+strconv.Itoa(remote.Port)+".")
				fmt.Fprintln(out, "Next step: `ssg remote pair`.")
				return nil
			}
			fmt.Fprintln(out, "Remote mode setting removed. Open remote terminal attachments close within a few seconds. Restart `ssg serve` to stop the listener.")
			if remote.Enabled() {
				fmt.Fprintln(out, "Note: SSG_REMOTE=1 is still set in the environment.")
			}
			return nil
		},
	}
}

func newRemotePairCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "pair",
		Short: "Print the pair link and a QR code for the iOS app",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info, err := remoteDiscover()
			if err != nil {
				return fmt.Errorf("remote pair: %w (start Tailscale and sign in)", err)
			}
			tok, err := remote.EnsureToken()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			link := remote.PairLink(info.BaseURL(), tok, info.Label())
			fmt.Fprintln(out, "Pair link (treat it like a password):")
			fmt.Fprintln(out, link)
			if err := remoteRenderQR(link, out); err != nil {
				if errors.Is(err, remote.ErrNoQR) {
					fmt.Fprintln(out, "Hint: install qrencode (for example `brew install qrencode`) to show a QR code.")
				} else {
					fmt.Fprintf(out, "Hint: the QR code failed (%v). Use the link above.\n", err)
				}
			}
			if !remote.Enabled() {
				fmt.Fprintln(out, "Remote mode is off. Run `ssg remote enable` and restart `ssg serve`.")
			}
			return nil
		},
	}
}

func newRemoteRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke",
		Short: "Rotate the remote token (every paired device is signed out)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := remote.RotateToken(); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Remote token rotated. Paired devices are signed out, and their open terminal attachments close within a few seconds. Run `ssg remote pair` to pair again.")
			return nil
		},
	}
}

func newRemoteStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show remote mode state (never prints the token)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "enabled: %s\n", yesNo(remote.Enabled()))
			fmt.Fprintf(out, "token:   %s (%s)\n", presence(remote.ReadToken() != ""), remote.TokenPath())
			info, err := remoteDiscover()
			if err != nil {
				fmt.Fprintf(out, "tailnet: none (%v)\n", err)
				fmt.Fprintln(out, "listener: not reachable (no tailnet address)")
				return nil
			}
			fmt.Fprintf(out, "tailnet: %s\n", info.IPv4)
			fmt.Fprintf(out, "url:     %s\n", info.BaseURL())
			if err := remoteDialProbe(net.JoinHostPort(info.IPv4, strconv.Itoa(remote.Port))); err != nil {
				fmt.Fprintln(out, "listener: not reachable (restart `ssg serve` after `ssg remote enable`)")
			} else {
				fmt.Fprintln(out, "listener: reachable")
			}
			return nil
		},
	}
}

func presence(b bool) string {
	if b {
		return "present"
	}
	return "absent"
}
