package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/diskauto"
)

const diskAuditTool = "terminal.disk-cleanup"

var (
	diskHome     = config.Home
	diskNow      = time.Now
	diskGoverned = termAcceptGoverned
)

var errDiskHumanOnly = errors.New("only a human can start a disk cleanup that deletes files: " +
	"run this command in a terminal outside an agent session")

const diskLockedLine = "another disk cleanup run holds the lock; nothing to do"

func newDiskCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "disk",
		Short: "Free disk space: remove rebuildable caches and stale worktrees (status, run, auto)",
		Long: "ssg disk frees disk space on this machine. It removes rebuildable caches and\n" +
			"stale git worktrees. It archives a stale worktree that holds work before it\n" +
			"removes it. A worktree that a process, a live board claim, or an SS Terminal\n" +
			"session uses stays.\n\n" +
			"  ssg disk status         show the switch, the last run, and the next run\n" +
			"  ssg disk run            show what a run would remove (a dry run)\n" +
			"  ssg disk run --apply    run now and remove\n" +
			"  ssg disk auto on|off    turn the automatic cleanup on or off\n\n" +
			"The automatic cleanup is off by default. While it is on, `ssg serve` runs\n" +
			"`ssg disk tick` every 5 minutes at low priority. The engine then decides:\n" +
			"a routine pass about every 60 minutes, or an emergency pass when a volume\n" +
			"is below its free-space floor.",
	}
	cmd.AddCommand(newDiskStatusCmd(), newDiskRunCmd(), newDiskTickCmd(), newDiskAutoCmd())
	return cmd
}

func diskVolumePaths(home string) []string {
	root := string(filepath.Separator)
	if v := filepath.VolumeName(home); v != "" {
		root = v + string(filepath.Separator)
	}
	return []string{home, root}
}

func diskBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTP"[exp])
}

func diskWriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func diskYesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func diskOnOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func diskCurrentStatus() diskauto.Status {
	home := diskHome()
	low, err := diskauto.LowSpace(diskVolumePaths(home))
	if err != nil {
		low = false
	}
	return diskauto.BuildStatus(diskauto.StatusInput{Home: home, LowSpace: low, Now: diskNow()})
}

func diskPrintStatus(w io.Writer, st diskauto.Status) {
	fmt.Fprintf(w, "Auto cleanup:    %s\n", diskOnOff(st.Enabled))
	fmt.Fprintf(w, "Low disk space:  %s\n", diskYesNo(st.LowSpace))
	if st.LastRun == nil {
		fmt.Fprintln(w, "Last run:        none")
	} else {
		r := st.LastRun
		fmt.Fprintf(w, "Last run:        %s (%s), freed %s, removed %d, archived %d, errors %d\n",
			r.At.Local().Format(time.RFC3339), r.Mode, diskBytes(r.FreedBytes), r.Removed, r.Archived, r.Errors)
		if r.FreedByClass == nil {
			fmt.Fprintln(w, "  freed by class: n/a")
		}
		for _, name := range slices.Sorted(maps.Keys(r.FreedByClass)) {
			fmt.Fprintf(w, "  freed by %s: %s\n", name, diskBytes(r.FreedByClass[name]))
		}
	}
	if st.NextRunAt == nil {
		fmt.Fprintln(w, "Next routine:    n/a")
	} else {
		fmt.Fprintf(w, "Next routine:    %s\n", st.NextRunAt.Local().Format(time.RFC3339))
	}
	fmt.Fprintf(w, "Engine version:  %s\n", st.Version)
	if !st.Supported {
		fmt.Fprintln(w, "This operating system is not supported.")
	}
	if st.Suggest {
		fmt.Fprintln(w, "A volume is below its floor. Run `ssg disk auto on` to turn on the automatic cleanup.")
	}
}

func newDiskStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the cleanup switch, the last run, and the next run",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st := diskCurrentStatus()
			if jsonOut {
				return diskWriteJSON(cmd.OutOrStdout(), st)
			}
			diskPrintStatus(cmd.OutOrStdout(), st)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func diskOptions(apply bool, repos []string, log io.Writer) diskauto.Options {
	return diskauto.Options{Home: diskHome(), Apply: apply, Repos: repos, Log: log}
}

func diskPrintReport(w io.Writer, rep diskauto.Report, jsonOut, apply bool) error {
	if jsonOut {
		return diskWriteJSON(w, rep)
	}
	verb := "would remove"
	if apply {
		verb = "removed"
	}
	_, err := fmt.Fprintf(w, "Mode %s: %s %d, archived %d, kept %d, errors %d, freed %s, %d ms\n",
		rep.Mode, verb, rep.Removed, rep.Archived, rep.Kept, rep.Errors, diskBytes(rep.FreedBytes), rep.DurationMs)
	return err
}

func newDiskRunCmd() *cobra.Command {
	var (
		jsonOut bool
		apply   bool
		repos   []string
	)
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run one cleanup now (a dry run unless --apply)",
		Long: "ssg disk run runs one cleanup pass now. It ignores the automatic switch and\n" +
			"the schedule. It is a dry run: it shows what it would remove and removes\n" +
			"nothing. Give --apply to remove. Give --repo (more than once) to judge the\n" +
			"linked worktrees of more git repos. It also keeps the worktrees that the SS\n" +
			"Terminal windows use, as serve saved them in the last 10 minutes. A holds\n" +
			"file that is corrupt stops the run.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if apply && diskGoverned() {
				return errDiskHumanOnly
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			rep, err := diskauto.Run(ctx, diskOptions(apply, repos, cmd.ErrOrStderr()))
			if err != nil {
				return fmt.Errorf("disk run: %w", err)
			}
			return diskPrintReport(cmd.OutOrStdout(), rep, jsonOut, apply)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&apply, "apply", false, "remove for real (default: dry run)")
	f.StringArrayVar(&repos, "repo", nil, "also judge the linked worktrees of this git repo (repeatable)")
	return cmd
}

func newDiskTickCmd() *cobra.Command {
	var (
		jsonOut bool
		repos   []string
	)
	cmd := &cobra.Command{
		Use:   "tick",
		Short: "Run one automatic tick (`ssg serve` starts it)",
		Long: "ssg disk tick runs one automatic tick. It reads the switch first: with the\n" +
			"switch off, or a switch file that it cannot read, it does nothing. With the\n" +
			"switch on, the engine decides: a routine pass, an emergency pass, or nothing.\n" +
			"`ssg serve` starts this command every 5 minutes while the switch is on. The\n" +
			"engine runs the full routine pass about every 60 minutes, or an emergency\n" +
			"pass when a volume is below its free-space floor.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			rep, err := diskauto.Tick(ctx, diskOptions(true, repos, cmd.ErrOrStderr()))
			if errors.Is(err, diskauto.ErrLocked) {
				if jsonOut {
					return diskWriteJSON(cmd.OutOrStdout(), map[string]string{"mode": "locked"})
				}
				fmt.Fprintln(cmd.OutOrStdout(), diskLockedLine)
				return nil
			}
			if err != nil {
				return fmt.Errorf("disk tick: %w", err)
			}
			return diskPrintReport(cmd.OutOrStdout(), rep, jsonOut, true)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.StringArrayVar(&repos, "repo", nil, "also judge the linked worktrees of this git repo (repeatable)")
	return cmd
}

func newDiskAutoCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "auto on|off|status",
		Short:     "Turn the automatic cleanup on or off, or show its state",
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{"on", "off", "status"},
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			home := diskHome()
			if args[0] == "status" {
				sw, err := diskauto.ReadSwitch(home)
				if err != nil {
					fmt.Fprintf(out, "Auto cleanup: off (the switch file is bad: %v)\n", err)
					return nil
				}
				fmt.Fprintf(out, "Auto cleanup: %s\n", diskOnOff(sw.Enabled))
				return nil
			}
			want := args[0] == "on"
			if want && diskGoverned() {
				return errDiskHumanOnly
			}
			return diskSetAuto(cmd, home, want)
		},
	}
}

func diskSetAuto(cmd *cobra.Command, home string, want bool) error {
	out := cmd.OutOrStdout()
	old, readErr := diskauto.ReadSwitch(home)
	if readErr == nil && old.Enabled == want {
		fmt.Fprintf(out, "Auto cleanup is already %s.\n", diskOnOff(want))
		return nil
	}
	now := diskNow().UTC()
	if err := diskauto.WriteSwitch(home, diskauto.Switch{Enabled: want, UpdatedAt: now}); err != nil {
		return fmt.Errorf("save the switch: %w", err)
	}
	fmt.Fprintf(out, "Auto cleanup is %s.\n", diskOnOff(want))
	if old.Enabled != want {
		if err := diskWriteAudit(old.Enabled, want, now); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "warning: the audit row was not written: %v\n", err)
		}
	}
	return nil
}

type diskAuditInput struct {
	Old    bool      `json:"old"`
	New    bool      `json:"new"`
	Source string    `json:"source"`
	At     time.Time `json:"at"`
}

func diskWriteAudit(oldV, newV bool, at time.Time) error {
	database, err := postEvalOpenDB(config.DBPath())
	if err != nil {
		return err
	}
	defer database.Close()
	input, _ := json.Marshal(diskAuditInput{Old: oldV, New: newV, Source: "cli", At: at})
	zero := int64(0)
	source, client := "cli", "ssg-disk"
	return database.LogAudit(context.Background(), db.AuditEntry{
		ID:             evalRandomUUID(),
		Tool:           diskAuditTool,
		Input:          string(input),
		Decision:       "log",
		Timestamp:      at.Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	})
}
