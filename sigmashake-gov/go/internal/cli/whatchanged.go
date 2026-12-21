package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/spf13/cobra"
)

func newWhatchangedCmd() *cobra.Command {
	var (
		jsonOut bool
		verbose bool
		latest  bool
		cwd     string
	)
	cmd := &cobra.Command{
		Use:   "whatchanged",
		Short: "Audit log of every file SSG has created or modified",
		Long: `Re-reads .sigmashake/install-manifest.json and prints a human-readable
audit of every file SSG has touched in this project. Never writes.

  ssg whatchanged            — all entries, newest first
  ssg whatchanged --latest   — most-recent entry per path only
  ssg whatchanged --verbose  — include line-level diff
  ssg whatchanged --json     — machine-readable output`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runWhatchanged(cwd, jsonOut, verbose, latest)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVarP(&verbose, "verbose", "v", false, "show diff detail per entry")
	f.BoolVar(&latest, "latest", false, "show only the most-recent op per path")
	f.StringVar(&cwd, "cwd", "", "target project dir (default: current directory)")
	return cmd
}

type installManifest struct {
	SchemaVersion int             `json:"schemaVersion"`
	ProjectRoot   string          `json:"projectRoot"`
	InitializedAt string          `json:"initializedAt"`
	Entries       []manifestEntry `json:"entries"`
}

type manifestEntry struct {
	Timestamp  string    `json:"timestamp"`
	SSGVersion string    `json:"ssgVersion"`
	Source     string    `json:"source"`
	Summary    string    `json:"summary"`
	Diff       entryDiff `json:"diff"`
}

type entryDiff struct {
	Kind      string `json:"kind"`
	Path      string `json:"path"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Unchanged bool   `json:"unchanged"`
}

const (
	cBold   = "\x1b[1m"
	cDim    = "\x1b[2m"
	cCyan   = "\x1b[36m"
	cGreen  = "\x1b[32m"
	cYellow = "\x1b[33m"
	cRed    = "\x1b[31m"
	cReset  = "\x1b[0m"
)

func runWhatchanged(projectDir string, jsonOut, verbose, latest bool) error {
	if projectDir == "" {
		var err error
		projectDir, err = os.Getwd()
		if err != nil {
			return err
		}
	}

	manifestPath := filepath.Join(projectDir, ".sigmashake", "install-manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			whatchangedPrintNoManifest(jsonOut)
			return nil
		}
		return fmt.Errorf("whatchanged: read manifest: %w", err)
	}

	var manifest installManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("whatchanged: parse manifest: %w", err)
	}

	entries := sortNewestFirst(manifest.Entries)
	if latest {
		entries = newestPerPath(entries)
	}

	if jsonOut {
		out := manifest
		out.Entries = entries
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	fmt.Fprintln(os.Stdout)
	fmt.Fprintf(os.Stdout, "%sSSG install manifest%s  %s(every file SSG has touched here)%s\n", cBold, cReset, cDim, cReset)
	fmt.Fprintf(os.Stdout, "%sproject:%s      %s\n", cDim, cReset, manifest.ProjectRoot)
	fmt.Fprintf(os.Stdout, "%sfirst init:%s   %s\n", cDim, cReset, manifest.InitializedAt)
	fmt.Fprintf(os.Stdout, "%sentries:%s      %d\n\n", cDim, cReset, len(manifest.Entries))

	if len(entries) == 0 {
		fmt.Fprintf(os.Stdout, "%sNo entries — manifest is empty. Run `ssg init` to scaffold.%s\n\n", cDim, cReset)
		return nil
	}

	for _, e := range entries {
		whatchangedPrintEntry(e, verbose)
	}

	fmt.Fprintf(os.Stdout, "%sFull diff: %s%sssg whatchanged --verbose%s\n", cDim, cReset, cCyan, cReset)
	fmt.Fprintf(os.Stdout, "%sRecent only: %s%sssg whatchanged --latest%s\n", cDim, cReset, cCyan, cReset)
	fmt.Fprintf(os.Stdout, "%sJSON: %s%sssg whatchanged --json%s\n\n", cDim, cReset, cCyan, cReset)
	return nil
}

func whatchangedPrintNoManifest(jsonOut bool) {
	if jsonOut {
		out := installManifest{
			SchemaVersion: 1,
			Entries:       []manifestEntry{},
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return
	}
	fmt.Fprintf(os.Stdout, "\n%sNo install-manifest.json yet — SSG has not touched any files in this project.%s\n", cDim, cReset)
	fmt.Fprintf(os.Stdout, "Run %sssg init%s to scaffold rules + adapters.\n\n", cCyan, cReset)
}

func whatchangedPrintEntry(e manifestEntry, verbose bool) {
	var tag string
	switch e.Diff.Kind {
	case "create":
		tag = cGreen + "create" + cReset
	case "delete":
		tag = cRed + "delete" + cReset
	default:
		tag = cYellow + "modify" + cReset
	}
	fmt.Fprintf(os.Stdout, "%s  %s%s%s\n", tag, cBold, e.Diff.Path, cReset)
	fmt.Fprintf(os.Stdout, "        %s%s  ssg %s  via %s%s\n", cDim, e.Timestamp, e.SSGVersion, e.Source, cReset)
	fmt.Fprintf(os.Stdout, "        %s\n", e.Summary)
	if !e.Diff.Unchanged {
		if verbose {
			fmt.Fprintf(os.Stdout, "        %s(+%d / -%d lines)%s\n", cDim, e.Diff.Added, e.Diff.Removed, cReset)
		} else {
			fmt.Fprintf(os.Stdout, "        %s+%d / -%d lines (run with --verbose to see the diff)%s\n", cDim, e.Diff.Added, e.Diff.Removed, cReset)
		}
	}
	fmt.Fprintln(os.Stdout)
}

func latestPerPath(entries []manifestEntry) []manifestEntry {
	seen := map[string]bool{}
	var out []manifestEntry
	for i := len(entries) - 1; i >= 0; i-- {
		p := entries[i].Diff.Path
		if !seen[p] {
			seen[p] = true
			out = append(out, entries[i])
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func manifestTime(ts string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return time.Time{}
	}
	return t
}

func sortNewestFirst(entries []manifestEntry) []manifestEntry {
	out := make([]manifestEntry, len(entries))
	for i := range entries {
		out[len(entries)-1-i] = entries[i]
	}
	sort.SliceStable(out, func(a, b int) bool {
		return manifestTime(out[a].Timestamp).After(manifestTime(out[b].Timestamp))
	})
	return out
}

func newestPerPath(newestFirst []manifestEntry) []manifestEntry {
	seen := map[string]bool{}
	var out []manifestEntry
	for _, e := range newestFirst {
		if !seen[e.Diff.Path] {
			seen[e.Diff.Path] = true
			out = append(out, e)
		}
	}
	return out
}
