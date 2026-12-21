package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func newCompletionCmd(root *cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "completion <shell>",
		Short: "Generate shell completion scripts",
		Long: `Generate shell completion scripts for ssg.

  bash:       source <(ssg completion bash)
  zsh:        source <(ssg completion zsh)
  fish:       ssg completion fish | source
  powershell: ssg completion powershell | Out-String | Invoke-Expression

To load completions for every new shell session, add the source command to your
shell profile (~/.bashrc, ~/.zshrc, etc.).`,
		ValidArgs: []string{"bash", "zsh", "fish", "powershell"},
		Args:      cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runCompletion(root, args[0])
		},
	}
	return cmd
}

func runCompletion(root *cobra.Command, shell string) error {
	switch shell {
	case "bash":
		return root.GenBashCompletion(os.Stdout)
	case "zsh":
		return root.GenZshCompletion(os.Stdout)
	case "fish":
		return root.GenFishCompletion(os.Stdout, true)
	case "powershell":
		return root.GenPowerShellCompletionWithDesc(os.Stdout)
	default:
		return fmt.Errorf("unknown shell %q — valid: bash, zsh, fish, powershell", shell)
	}
}
