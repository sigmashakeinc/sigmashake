package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/ruleinbox"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/spf13/cobra"
)

func newRuleProposeCmd() *cobra.Command {
	var reason, run, author, target string
	var evidence []string
	cmd := &cobra.Command{
		Use:   "propose <file> --reason \"<why>\"",
		Short: "Put a rule in the rule inbox with a reason",
		Long: `Put a rule file in the rule inbox for operator approval.

The command checks the rule with the same validator as the install. It masks
secrets in the reason and the evidence. It writes <date>-<slug>.rules.staged and
a thread file into the staging dir. It never writes the rules dir and never
installs the rule.

If the same rule is staged already, the command adds your reason to the thread of
that entry and prints the entry file. If the same rule is installed already, it
writes nothing and prints "already installed: <file>".

The staging dir is the first entry of SSG_RULES_STAGING_DIRS. Else it is
shared/agent-config/staged-rules under the repo root, when that dir exists. Else it
is .sigmashake/staged-rules under the project root. In a linked git worktree the
dir is the same dir in the primary checkout, which the live serve scans. The
command prints the staged file.`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return ruleRunPropose(c, args[0], reason, evidence, run, author, target)
		},
	}
	f := cmd.Flags()
	f.StringVar(&reason, "reason", "", "why the rule is needed (required)")
	f.StringArrayVar(&evidence, "evidence", nil, "a pointer to proof, such as a command, a path or a link (repeatable)")
	f.StringVar(&run, "run", "", "the work id of the run that proposes the rule")
	f.StringVar(&author, "author", "", "the name of the agent (default \"agent\")")
	f.StringVar(&target, "target", "", "the target rules file name, for example power-safety.rules")
	return cmd
}

func ruleProposeConfig(cwd string) ruleinbox.Config {
	dir := defaultRulesDir()
	scope := []string{dir}
	if pol := rulesync.PolicyUserRulesDir(); pol != "" && pol != dir {
		scope = []string{pol, dir}
	}
	root := filepath.Dir(dir)
	if filepath.Base(dir) == "rules" && filepath.Base(root) == ".sigmashake" {
		root = filepath.Dir(root)
	}
	if root == "" || root == "." {
		root = cwd
	}
	scope = appendPrimaryRulesDir(scope, cwd, root)
	return ruleinbox.Config{
		ProjectRoot: root, RulesDir: dir, ScopeDirs: scope,
		StateDir: config.Path("rules-inbox"),
	}
}

func appendPrimaryRulesDir(scope []string, cwd, root string) []string {
	_, primary, linked := linkedWorktree(cwd)
	if !linked {
		_, primary, linked = linkedWorktree(root)
	}
	if !linked {
		return scope
	}
	rules := filepath.Join(primary, ".sigmashake", "rules")
	for _, s := range scope {
		if s == rules {
			return scope
		}
	}
	return append(scope, rules)
}

func ruleProposeStagingDir(cwd, root string) string {
	if d, ok := stagingDirFromEnv(root); ok {
		return d
	}
	wt, primary, linked := linkedWorktree(cwd)
	if !linked {
		wt, primary, linked = linkedWorktree(root)
	}
	dest, shared := sharedStagingDir(cwd)
	if !shared {
		dest = filepath.Join(root, ".sigmashake", "staged-rules")
	}
	if !linked {
		return dest
	}
	if p, ok := inPrimary(wt, primary, dest); ok {
		return p
	}
	if shared {
		return dest
	}
	return filepath.Join(primary, ".sigmashake", "staged-rules")
}

func stagingDirFromEnv(root string) (string, bool) {
	for _, d := range filepath.SplitList(os.Getenv(ruleinbox.StagingEnv)) {
		if d == "" {
			continue
		}
		if !filepath.IsAbs(d) {
			d = filepath.Join(root, d)
		}
		return filepath.Clean(d), true
	}
	return "", false
}

func sharedStagingDir(cwd string) (string, bool) {
	dir := cwd
	for i := 0; i < 50; i++ {
		cand := filepath.Join(dir, "shared", "agent-config", "staged-rules")
		if fi, err := os.Stat(cand); err == nil && fi.IsDir() {
			return cand, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

func inPrimary(wt, primary, path string) (string, bool) {
	rel, err := filepath.Rel(wt, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.Join(primary, rel), true
}

func linkedWorktree(dir string) (wt, primary string, ok bool) {
	if dir == "" {
		return "", "", false
	}
	for i := 0; i < 50; i++ {
		fi, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil {
			if !fi.Mode().IsRegular() {
				return "", "", false
			}
			primary, ok = primaryOfGitFile(dir)
			return dir, primary, ok
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", "", false
}

func readFirstLine(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return "", false
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line), true
}

func gitdirOf(wt string) (string, bool) {
	line, ok := readFirstLine(filepath.Join(wt, ".git"))
	gd, found := strings.CutPrefix(line, "gitdir:")
	gd = filepath.FromSlash(strings.TrimSpace(gd))
	if !ok || !found || gd == "" {
		return "", false
	}
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(wt, gd)
	}
	return gd, true
}

func primaryOfGitFile(wt string) (string, bool) {
	gd, ok := gitdirOf(wt)
	if !ok {
		return "", false
	}
	cd, ok := readFirstLine(filepath.Join(gd, "commondir"))
	if !ok || cd == "" {
		return "", false
	}
	cd = filepath.FromSlash(cd)
	if !filepath.IsAbs(cd) {
		cd = filepath.Join(gd, cd)
	}
	cd = filepath.Clean(cd)
	if filepath.Base(cd) != ".git" {
		return "", false
	}
	primary := filepath.Dir(cd)
	if fi, err := os.Stat(primary); err != nil || !fi.IsDir() {
		return "", false
	}
	return primary, true
}

func readProposeSource(file string) ([]byte, error) {
	fi, err := os.Stat(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", file, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", file)
	}
	if fi.Size() > ruleinbox.MaxFileBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", file, ruleinbox.MaxFileBytes)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", file, err)
	}
	defer f.Close()
	if fi, serr := f.Stat(); serr != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", file)
	}
	return readAtMostSource(f, file)
}

func readAtMostSource(r io.Reader, file string) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(r, ruleinbox.MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", file, err)
	}
	if len(content) > ruleinbox.MaxFileBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", file, ruleinbox.MaxFileBytes)
	}
	return content, nil
}

func ruleRunPropose(c *cobra.Command, file, reason string, evidence []string, run, author, target string) error {
	content, err := readProposeSource(file)
	if err != nil {
		return err
	}
	cwd := mustCwd()
	cfg := ruleProposeConfig(cwd)
	res, err := ruleinbox.Propose(ruleinbox.ProposeOptions{
		Cfg: cfg, StagingDir: ruleProposeStagingDir(cwd, cfg.ProjectRoot),
		Name: filepath.Base(file), Content: content, Reason: reason,
		Evidence: evidence, Run: run, Author: author, Target: target,
	})
	if err != nil {
		return err
	}
	out := c.OutOrStdout()
	switch {
	case res.Outcome == ruleinbox.ProposeInstalled && res.File != "":
		fmt.Fprintf(out, "already installed: %s\n", res.File)
	case res.Outcome == ruleinbox.ProposeInstalled:
		fmt.Fprintln(out, "already installed: more than one rules file holds it")
	default:
		fmt.Fprintln(out, res.File)
	}
	return nil
}
