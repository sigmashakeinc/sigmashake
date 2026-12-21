package cli

import (
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/monoprogress"
)

type monoProgressUsageError struct{ msg string }

func (e *monoProgressUsageError) Error() string { return e.msg }

func (e *monoProgressUsageError) SSGExitCode() int { return 2 }

type monoProgressArgs struct {
	runID, phase, gate, verdict, goal, note string
	done                                    bool
}

func (a *monoProgressArgs) check() error {
	if !monoprogress.RunIDRegexp.MatchString(a.runID) {
		return &monoProgressUsageError{"--run must look like run-YYYYMMDDThhmm-<6 hex>"}
	}
	if monoprogress.PhaseIndex(a.phase) < 0 {
		return &monoProgressUsageError{"--phase must be one of: " + monoProgressPhaseIDs()}
	}
	if !monoprogress.ValidVerdict(a.verdict) {
		return &monoProgressUsageError{"--verdict must be pass, fail, blocked, or running"}
	}
	if (a.gate == "") != (a.verdict == "") {
		return &monoProgressUsageError{"--gate and --verdict go together: give both or neither"}
	}
	return nil
}

func monoProgressPhaseIDs() string {
	ids := make([]string, len(monoprogress.DefaultPhases))
	for i, p := range monoprogress.DefaultPhases {
		ids[i] = p.ID
	}
	return strings.Join(ids, ", ")
}

func (a *monoProgressArgs) run() error {
	if err := a.check(); err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	host, _ := os.Hostname()
	err := monoprogress.Append(a.runID, monoprogress.Event{
		Phase:             a.phase,
		Gate:              a.gate,
		Verdict:           a.verdict,
		Goal:              a.goal,
		Note:              a.note,
		Done:              a.done,
		TerminalSessionID: os.Getenv("SSG_TERMINAL_SESSION_ID"),
		AgentSessionID:    os.Getenv("CLAUDE_CODE_SESSION_ID"),
		Cwd:               cwd,
		Host:              host,
	})
	if err != nil {
		return &monoProgressUsageError{"cannot write the progress event: " + err.Error()}
	}
	if a.done {
		monoRunCleanup(a.runID)
	}
	return nil
}

func monoProgressNoArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return &monoProgressUsageError{"unexpected argument " + strconv.Quote(args[0]) + ": give every value as a flag"}
	}
	return nil
}

func newMonoProgressCmd() *cobra.Command {
	var a monoProgressArgs
	cmd := &cobra.Command{
		Use:   "progress --run <work-id> --phase <id> [--gate <name> --verdict pass|fail|blocked|running]",
		Short: "Record one /mono phase or gate event for the Factory Board",
		Args:  monoProgressNoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.run() },
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &monoProgressUsageError{err.Error()}
	})
	f := cmd.Flags()
	f.StringVar(&a.runID, "run", "", "run id: run-YYYYMMDDThhmm-<6 hex> (required)")
	f.StringVar(&a.phase, "phase", "", "phase id of the skill: 0, 1, 2, 2.5, 3, 4, 5, 5.5, 6, 7 (required)")
	f.StringVar(&a.gate, "gate", "", "gate name")
	f.StringVar(&a.verdict, "verdict", "", "gate verdict: pass, fail, blocked, running")
	f.StringVar(&a.goal, "goal", "", "goal of the run (cut at 160 characters)")
	f.StringVar(&a.note, "note", "", "short note (cut at 200 characters)")
	f.BoolVar(&a.done, "done", false, "mark the run as done")
	return cmd
}
