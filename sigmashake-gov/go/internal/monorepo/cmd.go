package monorepo

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/monorepo/check"
	"github.com/sigmashakeinc/ssg-go/internal/monorepo/toolchain"
)

func NewCmd(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mono",
		Short: "Create and grow a monorepo with the SigmaShake layout and agent workflow",
		Long: "Create a monorepo with the same layout, tech stack, and agent workflow\n" +
			"as the SigmaShake monorepo. It works on Linux, macOS, and Windows.\n\n" +
			"  ssg mono new <dir>            create a new repo\n" +
			"  ssg mono add <kind> <name>    add a project to the repo\n" +
			"  ssg mono kinds                list the project kinds\n" +
			"  ssg mono doctor               check the workflow tools, and install them with --install\n" +
			"  ssg mono check [dir...]       score the AI-native readiness and the certification of projects\n" +
			"  ssg mono progress             record one /mono phase or gate event for the Factory Board",
	}
	cmd.AddCommand(newNewCmd(deps), newAddCmd(deps), newKindsCmd(),
		toolchain.NewDoctorCmd(), check.NewCmd())
	return cmd
}

func newNewCmd(deps Deps) *cobra.Command {
	var opts NewOptions
	cmd := &cobra.Command{
		Use:   "new <dir>",
		Short: "Create a new monorepo in an empty directory",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Dir = args[0]
			return NewRepo(templateFS, deps, opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Name, "name", "", "display name of the repo (default: the directory name)")
	f.StringVar(&opts.Module, "module", "", "Go module prefix (default: example.com/<repo slug>)")
	f.BoolVar(&opts.NoGit, "no-git", false, "do not run `git init`")
	f.BoolVar(&opts.NoInit, "no-init", false, "do not run `ssg init` to wire the agent hooks")
	return cmd
}

func newAddCmd(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "add <kind> <name>",
		Short: "Add a project to the current monorepo",
		Long: "Add a project to the monorepo that holds the current directory.\n" +
			"Run `ssg mono kinds` for the list of kinds.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			return AddProject(templateFS, deps, AddOptions{Start: cwd, Kind: args[0], Name: args[1]},
				cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

func newKindsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "kinds",
		Short: "List the project kinds",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if asJSON {
				b, err := json.MarshalIndent(Kinds(), "", "  ")
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(out, string(b))
				return err
			}
			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tTITLE\tTOOLS\tDESCRIPTION")
			for _, k := range Kinds() {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", k.ID, k.Title, strings.Join(k.Tools, ", "), k.Description)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the kinds as JSON")
	return cmd
}
