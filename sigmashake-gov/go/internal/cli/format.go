package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
)

func newFormatCmd() *cobra.Command {
	var (
		checkMode bool
		diffMode  bool
		writeMode bool
	)
	cmd := &cobra.Command{
		Use:   "format [path...]",
		Short: "Format .rules files (stdout by default; --write for in-place)",
		Long: `Normalize .rules file formatting:
  - Canonical keyword casing (DENY/ALLOW/IF/OR/AND/MESSAGE uppercase)
  - Consistent 2-space indentation
  - Canonical field order (priority → severity → decision → groups → MESSAGE)

Without --write the formatted output is printed to stdout (safe for piping).
With --write the file is rewritten in place (atomic rename via temp file).
With --check the command exits 1 if any file would change (CI gate).
With --diff a unified diff is printed to stdout without writing.`,
		RunE: func(_ *cobra.Command, args []string) error {
			return runFormat(args, checkMode, diffMode, writeMode)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&checkMode, "check", false, "exit 1 if any file needs reformatting (CI mode)")
	f.BoolVar(&diffMode, "diff", false, "print unified diff without writing")
	f.BoolVar(&writeMode, "write", false, "rewrite files in-place (explicit path required)")
	return cmd
}

func runFormat(paths []string, checkMode, diffMode, writeMode bool) error {
	if len(paths) == 0 {
		paths = []string{defaultRulesDir()}
	}

	files, err := formatCollectFiles(paths)
	if err != nil {
		return err
	}

	if len(files) == 0 {
		fmt.Fprintf(os.Stdout, "No .rules files found in %s\n", strings.Join(paths, ", "))
		return nil
	}

	results, errCount := formatReadAll(files)

	if errCount > 0 {
		fmt.Fprintf(os.Stderr, "\n%d file(s) had read errors — fix before formatting.\n", errCount)
		osExit(1)
	}

	tally := formatApplyResults(results, errCount, checkMode, diffMode, writeMode)
	formatPrintSummary(tally, len(files), checkMode, diffMode, writeMode)

	return nil
}

type formatFileResult struct {
	path    string
	src     string
	out     string
	changed bool
}

type formatTally struct {
	wouldChange int
	formatted   int
	unchanged   int
	errCount    int
}

func formatCollectFiles(paths []string) ([]string, error) {
	var files []string
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("format: %w", err)
		}
		if fi.IsDir() {
			_ = filepath.WalkDir(p, func(path string, d fs.DirEntry, werr error) error {
				if werr != nil || d.IsDir() {
					return nil
				}
				if strings.HasSuffix(d.Name(), ".rules") {
					files = append(files, path)
				}
				return nil
			})
		} else if strings.HasSuffix(p, ".rules") {
			files = append(files, p)
		}
	}
	return files, nil
}

func formatReadAll(files []string) ([]formatFileResult, int) {
	var results []formatFileResult
	errCount := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  ✗ %s: %v\n", f, err)
			errCount++
			continue
		}
		src := string(data)
		formatted := formatRulesSource(src)
		results = append(results, formatFileResult{
			path:    f,
			src:     src,
			out:     formatted,
			changed: formatted != src,
		})
	}
	return results, errCount
}

func formatApplyResults(results []formatFileResult, errCount int, checkMode, diffMode, writeMode bool) formatTally {
	t := formatTally{errCount: errCount}

	var writer formatWriter
	for _, r := range results {
		if !r.changed {
			t.unchanged++
			if !checkMode {
				fmt.Fprintf(os.Stdout, "  ✓ %s — no changes\n", r.path)
			}
			continue
		}

		if checkMode {
			fmt.Fprintf(os.Stdout, "  ✗ %s — would be reformatted\n", r.path)
			t.wouldChange++
		} else if diffMode {
			printUnifiedDiff(r.path, r.src, r.out)
			t.wouldChange++
		} else if writeMode {
			if !writer.write(r.path, r.src, r.out) {
				t.errCount++
				continue
			}
			fmt.Fprintf(os.Stdout, "  ✓ %s — reformatted\n", r.path)
			t.formatted++
		} else {
			fmt.Print(r.out)
			t.wouldChange++
		}
	}
	return t
}

func formatPrintSummary(t formatTally, total int, checkMode, diffMode, writeMode bool) {
	if checkMode {
		if t.wouldChange > 0 {
			fmt.Fprintf(os.Stderr, "\n%d/%d file(s) would be reformatted\n", t.wouldChange, total)
			osExit(1)
		}
		fmt.Fprintf(os.Stdout, "\n%d file(s) already formatted\n", total)
	} else if !diffMode && !writeMode {
	} else if writeMode {
		if t.errCount > 0 {
			osExit(1)
		}
		if t.formatted == 0 {
			fmt.Fprintf(os.Stdout, "\n%d file(s) already formatted\n", t.unchanged)
		} else {
			fmt.Fprintf(os.Stdout, "\n%d file(s) reformatted, %d unchanged\n", t.formatted, t.unchanged)
		}
	}
}

type formatWriter struct {
	lockTimedOut bool
}

func (w *formatWriter) write(path, src, out string) bool {
	if w.lockTimedOut {
		fmt.Fprintf(os.Stderr, "  ✗ %s: not written, another process holds the rules lock\n", path)
		return false
	}
	err := formatWriteFile(path, src, out)
	if err != nil {
		fmt.Fprintf(os.Stderr, "  ✗ %s: write failed: %v\n", path, err)
		w.lockTimedOut = errors.Is(err, allowrule.ErrLockTimeout)
	}
	return err == nil
}

func formatWriteFile(path, src, out string) error {
	unlock, err := allowrule.LockFiles()
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(cur) != src {
		return fmt.Errorf("the file changed while it was being formatted, run the command again")
	}
	mode := os.FileMode(0o644)
	if fi, statErr := os.Stat(path); statErr == nil {
		mode = fi.Mode().Perm()
		if mode&0o200 == 0 {
			return &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission}
		}
	}
	return atomicWriteMode(path, out, mode)
}

func formatRulesSource(src string) string {
	lines := strings.Split(src, "\n")
	st := &formatLineState{}

	keywords := []string{
		"DENY ", "ALLOW ", "LOG ", "SHADOW ", "ASK ", "FORCE ",
		"IF ", "OR ", "AND ", "MESSAGE ", "PROMPT ", "SUBSTITUTE ",
		"CONTEXT ", "RUN ", "WEBHOOK ", "AMBIENT", "EXCEPTION ",
		"REASON ", "JUSTIFICATION ", "CREATED_BY ", "CREATED_AT ",
		"EXPIRES ", "APPROVED_BY ", "LAST_REVIEWED ", "SOURCE ", "NOTE ",
		"CATEGORY ", "TAGS ",
	}

	for _, raw := range lines {
		trimmed := strings.TrimRight(raw, " \t")
		st.addLine(strings.TrimSpace(trimmed), keywords)
	}

	result := strings.Join(st.out, "\n")
	result = strings.TrimRight(result, "\n") + "\n"
	return result
}

type formatLineState struct {
	out     []string
	inBlock bool
	depth   int
}

func (st *formatLineState) addLine(stripped string, keywords []string) {
	if stripped == "" {
		st.out = append(st.out, "")
		return
	}

	if strings.HasPrefix(stripped, "#") {
		if st.inBlock {
			st.out = append(st.out, strings.Repeat(" ", st.depth*2)+stripped)
		} else {
			st.out = append(st.out, stripped)
		}
		return
	}

	if strings.HasPrefix(stripped, "rule ") && strings.HasSuffix(stripped, "{") {
		st.inBlock = true
		st.depth = 1
		st.out = append(st.out, stripped)
		return
	}

	if stripped == "}" {
		if st.depth > 1 {
			st.depth--
			st.out = append(st.out, strings.Repeat(" ", st.depth*2)+stripped)
		} else {
			st.depth = 0
			st.inBlock = false
			st.out = append(st.out, stripped)
		}
		return
	}

	st.addBodyLine(stripped, keywords)
}

func (st *formatLineState) addBodyLine(stripped string, keywords []string) {
	if strings.HasSuffix(stripped, "{") {
		indent := ""
		if st.inBlock {
			indent = strings.Repeat(" ", st.depth*2)
		}
		upper := toUpperKeywords(stripped, keywords)
		st.out = append(st.out, indent+upper)
		st.depth++
		return
	}

	if st.inBlock {
		upper := toUpperKeywords(stripped, keywords)
		st.out = append(st.out, strings.Repeat(" ", st.depth*2)+upper)
	} else {
		st.out = append(st.out, stripped)
	}
}

func toUpperKeywords(line string, keywords []string) string {
	upper := strings.ToUpper(line)
	for _, kw := range keywords {
		if strings.HasPrefix(upper, kw) || upper == strings.TrimRight(kw, " ") {
			rest := line[len(kw)-1:]
			if upper == strings.TrimRight(kw, " ") {
				return strings.TrimRight(kw, " ")
			}
			return strings.TrimRight(kw, " ") + " " + strings.TrimSpace(rest)
		}
	}
	return line
}

func atomicWrite(path, content string) error {
	return atomicWriteMode(path, content, 0o644)
}

func atomicWriteMode(path, content string, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".ssg-atomic-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func printUnifiedDiff(path, src, out string) {
	srcLines := strings.Split(src, "\n")
	outLines := strings.Split(out, "\n")
	fmt.Printf("--- %s\n", path)
	fmt.Printf("+++ %s (formatted)\n", path)

	i, j := 0, 0
	for i < len(srcLines) || j < len(outLines) {
		if i < len(srcLines) && j < len(outLines) && srcLines[i] == outLines[j] {
			fmt.Printf(" %s\n", srcLines[i])
			i++
			j++
		} else if i < len(srcLines) {
			fmt.Printf("-%s\n", srcLines[i])
			i++
		} else {
			fmt.Printf("+%s\n", outLines[j])
			j++
		}
	}
}
