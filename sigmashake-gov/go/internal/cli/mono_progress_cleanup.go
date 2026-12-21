package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/monoprogress"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	monoCleanupOffEnv      = "SSG_MONO_RUN_CLEANUP"
	monoCleanupRunLog      = "diskd-run.log"
	monoCleanupLogFile     = "diskd-run-cleanup.log"
	monoCleanupMissingMark = "diskd-run-cleanup.missing"
)

var monoRunCleanup = startMonoRunCleanup

var monoCleanupSelf = os.Executable

func monoCleanupStamp() string { return time.Now().UTC().Format(time.RFC3339) }

func monoCleanupHome() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return config.Dir()
}

func monoCleanupRunLogOpen(runID string) (*os.File, error) {
	dir := monoprogress.RunDir(runID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, monoCleanupRunLog), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}

func monoCleanupMissingOnce() {
	if err := os.MkdirAll(config.Dir(), 0o700); err != nil {
		return
	}
	mark, err := os.OpenFile(config.Path(monoCleanupMissingMark), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_ = mark.Close()
	logf, err := os.OpenFile(config.Path(monoCleanupLogFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer logf.Close()
	fmt.Fprintf(logf, "%s diskd is not installed: the run cleanup is off\n", monoCleanupStamp())
}

func startMonoRunCleanup(runID string) {
	if os.Getenv(monoCleanupOffEnv) == "0" {
		return
	}
	bin, err := exec.LookPath("diskd")
	if err != nil {
		monoCleanupMissingOnce()
		return
	}
	logf, err := monoCleanupRunLogOpen(runID)
	if err != nil {
		return
	}
	defer logf.Close()
	self, err := monoCleanupSelf()
	if err != nil {
		fmt.Fprintf(logf, "%s cannot find the ssg binary for the cleanup of %s: %v\n", monoCleanupStamp(), runID, err)
		return
	}
	cmd := exec.Command(self, "mono", "cleanup-run", "--run", runID, "--diskd", bin)
	cmd.Dir = monoCleanupHome()
	cmd.Stdout = logf
	cmd.Stderr = logf
	serveDetach(cmd)
	winhide.Hide(cmd)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(logf, "%s cannot start the cleanup of %s: %v\n", monoCleanupStamp(), runID, err)
		return
	}
	fmt.Fprintf(logf, "%s started the cleanup of %s (pid %d, diskd %s)\n", monoCleanupStamp(), runID, cmd.Process.Pid, bin)
	_ = cmd.Process.Release()
}

func monoCleanupWait(runID, bin string, out, errOut io.Writer) {
	cmd := exec.Command(bin, "run", "--run", runID)
	cmd.Dir = monoCleanupHome()
	cmd.Stdout = out
	cmd.Stderr = errOut
	winhide.Hide(cmd)
	code := 0
	if err := cmd.Run(); err != nil {
		code = -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			fmt.Fprintf(out, "%s cannot run diskd for %s: %v\n", monoCleanupStamp(), runID, err)
		}
	}
	fmt.Fprintf(out, "%s diskd run --run %s exit code %d\n", monoCleanupStamp(), runID, code)
}

func newMonoCleanupRunCmd() *cobra.Command {
	var runID, bin string
	cmd := &cobra.Command{
		Use:    "cleanup-run --run <work-id> --diskd <path>",
		Short:  "Internal: run the diskd cleanup of a /mono run and log its exit code",
		Hidden: true,
		Args:   monoProgressNoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if !monoprogress.RunIDRegexp.MatchString(runID) {
				return &monoProgressUsageError{"--run must look like run-YYYYMMDDThhmm-<6 hex>"}
			}
			if bin == "" {
				return &monoProgressUsageError{"--diskd is required"}
			}
			monoCleanupWait(runID, bin, c.OutOrStdout(), c.ErrOrStderr())
			return nil
		},
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &monoProgressUsageError{err.Error()}
	})
	cmd.Flags().StringVar(&runID, "run", "", "run id (required)")
	cmd.Flags().StringVar(&bin, "diskd", "", "path of the diskd binary (required)")
	return cmd
}
