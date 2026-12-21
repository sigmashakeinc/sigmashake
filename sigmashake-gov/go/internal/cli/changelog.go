package cli

import (
	"encoding/json"
	"fmt"
	"os"

	govchangelog "github.com/sigmashakeinc/ssg-go/internal/changelog"
	"github.com/spf13/cobra"
)

func newChangelogCmd() *cobra.Command {
	var (
		jsonOut bool
		limit   int
	)
	cmd := &cobra.Command{
		Use:   "changelog",
		Short: "Show recent release notes",
		Long: `Show recent entries from the shipped CHANGELOG.md.

  ssg changelog
  ssg changelog --limit 3
  ssg changelog --json`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runChangelog(jsonOut, limit)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.IntVar(&limit, "limit", govchangelog.DefaultLimit, "max entries to show (0 = all)")
	return cmd
}

func runChangelog(jsonOut bool, limit int) error {
	if limit < 0 {
		return fmt.Errorf("invalid --limit value %d. Use 0 or a positive integer", limit)
	}
	entries, err := govchangelog.Recent(limit)
	if err != nil {
		return err
	}
	if jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Entries []govchangelog.Entry `json:"entries"`
		}{Entries: entries})
	}

	for i, entry := range entries {
		if i > 0 {
			fmt.Fprintln(os.Stdout)
		}
		changelogPrintEntry(entry)
	}
	return nil
}

func changelogPrintEntry(entry govchangelog.Entry) {
	fmt.Fprintf(os.Stdout, "## [%s] - %s\n\n", entry.Version, entry.Date)
	if entry.Body != "" {
		fmt.Fprintln(os.Stdout, entry.Body)
		if len(entry.Sections) > 0 {
			fmt.Fprintln(os.Stdout)
		}
	}
	for _, section := range entry.Sections {
		fmt.Fprintf(os.Stdout, "### %s\n", section.Title)
		if section.Body != "" {
			fmt.Fprintln(os.Stdout, section.Body)
		}
		fmt.Fprintln(os.Stdout)
	}
}
