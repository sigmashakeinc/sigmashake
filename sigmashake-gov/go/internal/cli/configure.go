package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/govguard"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/tomlupsert"
	"github.com/spf13/cobra"
)

const configureMaxGoalUnits = 1000

var (
	configureIsTTY    = initStdinIsTTY
	configureAnswer   = configureReadAnswer
	configureClientFn = func() *rulechain.ConfigureClient {
		return rulechain.NewConfigureClient(ruleGenerateCredential)
	}
	configureInstallHosts = configureWireHosts
	configureProjectRoot  = config.ProjectRoot
)

type configureOptions struct {
	goal    string
	dryRun  bool
	yes     bool
	jsonOut bool
}

func newConfigureCmd() *cobra.Command {
	var opts configureOptions
	cmd := &cobra.Command{
		Use:   "configure",
		Short: "AI-generated rules and config for this project",
		Long: `ssg configure — the SigmaShake service proposes rules and config for this project.

The command sends a metadata-only profile to the hosted service: language names
with file counts, manifest names, detected AI clients, and the ids and names of
your rules. It never sends the content of a file. You do not need an API key.

The command shows the plan first. It writes nothing until you confirm, or until
you pass --yes. New rules files are create-only: the command never overwrites a
file. The CLI checks every rule and every config key again before it writes.

Set SSG_BUILD_API_URL to the URL of the service. With no URL, the command
makes no request. Set SSG_API_KEY if the service asks for a key.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runConfigure(opts, cmd.OutOrStdout())
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.goal, "goal", "", "what you want to protect or improve (max 1000 characters; an emoji counts as two)")
	f.BoolVar(&opts.dryRun, "dry-run", false, "show the plan and write nothing")
	f.BoolVarP(&opts.yes, "yes", "y", false, "apply the plan without a prompt")
	f.BoolVar(&opts.jsonOut, "json", false, "machine-readable output")
	return cmd
}

type configureResult struct {
	OK      bool                         `json:"ok"`
	DryRun  bool                         `json:"dry_run"`
	Applied bool                         `json:"applied"`
	Plan    *rulechain.ConfigureResponse `json:"plan"`
	Written []string                     `json:"written"`
}

func runConfigure(opts configureOptions, out io.Writer) error {
	goal := strings.TrimSpace(opts.goal)
	if err := configureCheckGoal(goal); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("configure: %w", err)
	}
	rulesDir := configureRulesDir(cwd)
	resp, counts, err := configureFetchPlan(goal, cwd, rulesDir)
	if err != nil {
		return err
	}
	if !opts.jsonOut {
		configurePrintPlan(out, *resp, counts)
	}
	if resp.Status == "refused" {
		return configureEmitJSON(opts, out, resp, false, nil)
	}
	return configureFinish(opts, out, cwd, rulesDir, resp)
}

func configureCheckGoal(goal string) error {
	if len(utf16.Encode([]rune(goal))) > configureMaxGoalUnits {
		return fmt.Errorf("the goal is longer than %d characters. An emoji or another symbol outside the basic plane counts as two characters. Shorten --goal and run `ssg configure` again", configureMaxGoalUnits)
	}
	return nil
}

func configureFetchPlan(goal, cwd, rulesDir string) (*rulechain.ConfigureResponse, []int, error) {
	prof := configureBuildProfile(cwd, rulesDir)
	req := rulechain.ConfigureRequest{Version: rulechain.ConfigureVersion, Goal: goal, Profile: prof.Profile}

	resp, err := configureClientFn().Configure(context.Background(), req)
	if err != nil {
		return nil, nil, configureExplain(err)
	}
	installed := configureInstalled(rulesDir)
	installed.IDs = append(installed.IDs, prof.AllIDs...)
	counts, err := rulechain.ValidateConfigurePlan(req, *resp, installed)
	if err != nil {
		return nil, nil, fmt.Errorf("%w. No file was written. Run `ssg configure` again, or change --goal", err)
	}
	return resp, counts, nil
}

func configureFinish(opts configureOptions, out io.Writer, cwd, rulesDir string, resp *rulechain.ConfigureResponse) error {
	if opts.dryRun {
		if !opts.jsonOut {
			fmt.Fprintln(out, "\nDry run: nothing was written.")
		}
		return configureEmitJSON(opts, out, resp, false, nil)
	}
	if !configureConfirmed(opts, out) {
		return configureEmitJSON(opts, out, resp, false, nil)
	}
	written, err := configureApply(out, cwd, rulesDir, *resp)
	if err != nil {
		return err
	}
	return configureEmitJSON(opts, out, resp, true, written)
}

func configureEmitJSON(opts configureOptions, out io.Writer, resp *rulechain.ConfigureResponse, applied bool, written []string) error {
	if !opts.jsonOut {
		return nil
	}
	if written == nil {
		written = []string{}
	}
	b, err := json.Marshal(configureResult{OK: true, DryRun: opts.dryRun, Applied: applied, Plan: resp, Written: written})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(b))
	return err
}

func configureConfirmed(opts configureOptions, out io.Writer) bool {
	if opts.yes {
		return true
	}
	if opts.jsonOut || !configureIsTTY() {
		if !opts.jsonOut {
			fmt.Fprintln(out, "\nNothing was written. Run `ssg configure --yes` to apply this plan.")
		}
		return false
	}
	fmt.Fprint(out, "\nApply this plan? [y/N] ")
	answer := strings.ToLower(strings.TrimSpace(configureAnswer()))
	if answer == "y" || answer == "yes" {
		return true
	}
	fmt.Fprintln(out, "Nothing was written.")
	return false
}

func configureReadAnswer() string {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return line
}

func configureRulesDir(cwd string) string {
	if dir := findRulesDir(cwd); dir != "" {
		return dir
	}
	return filepath.Join(cwd, initDefaultRulesDir)
}

func configureExplain(err error) error {
	var ce *rulechain.ConfigureError
	if !errors.As(err, &ce) {
		return fmt.Errorf("configure failed: %w. Try again later", err)
	}
	switch ce.Kind {
	case rulechain.ConfigureNotConfigured:
		if govguard.BuildAPIRejected() {
			return errors.New("SSG_BUILD_API_URL is set but not usable. Use an https URL with no credentials, or an http URL on a loopback host, and run `ssg configure` again")
		}
		return errors.New("no service URL is set. Set SSG_BUILD_API_URL to the URL of a configure service and run `ssg configure` again")
	case rulechain.ConfigureNoCredential:
		return errors.New("no API key is set. Set SSG_API_KEY and run `ssg configure` again")
	case rulechain.ConfigureBudgetExhausted:
		return configureBudgetError(ce.Scope)
	case rulechain.ConfigureRateLimited:
		return errors.New("too many requests. Wait one minute and run `ssg configure` again")
	case rulechain.ConfigureTooLarge:
		return errors.New("the project profile is too large for the service. Run the command in a smaller project folder, or shorten --goal")
	case rulechain.ConfigureBadRequest:
		return errors.New("the service did not accept the request. Update ssg to the latest version and run the command again")
	case rulechain.ConfigureProviderUnavailable:
		return errors.New("the AI service is not available now. Try again later")
	case rulechain.ConfigureTransport:
		return fmt.Errorf("could not reach the SigmaShake build service (%v). Check your network and run the command again", ce.Err)
	}
	return fmt.Errorf("the service sent an answer that ssg cannot use (%v). Update ssg and try again later", ce.Err)
}

func configureBudgetError(scope string) error {
	switch scope {
	case "run":
		return errors.New("this run used its AI budget (scope: run). Run `ssg configure` again with a shorter --goal")
	case "account":
		return errors.New("your AI budget for this calendar month is used (scope: account). It resets at the start of the next calendar month. Run the command again then")
	case "global":
		return errors.New("the shared AI budget of the service for this calendar month is used (scope: global). It resets at the start of the next calendar month. Run the command again then")
	}
	return errors.New("an AI budget is used. Try again later")
}

func configureClean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func configurePrintPlan(out io.Writer, resp rulechain.ConfigureResponse, counts []int) {
	fmt.Fprintf(out, "Summary: %s\n", configureClean(resp.Summary))
	if resp.Status == "refused" {
		fmt.Fprintln(out, "\nThe service made no change. Nothing will be written.")
		return
	}
	if len(resp.Presets) > 0 {
		fmt.Fprintf(out, "\nPresets: %s\n", strings.Join(resp.Presets, ", "))
	}
	if len(resp.AgentHosts) > 0 {
		fmt.Fprintf(out, "Agent hosts to wire: %s\n", strings.Join(resp.AgentHosts, ", "))
	}
	for i, f := range resp.RulesFiles {
		fmt.Fprintf(out, "\nNew rules file: %s (%d rules)\n  why: %s\n", f.Name, counts[i], configureClean(f.Why))
	}
	for _, s := range resp.Config {
		fmt.Fprintf(out, "Config: %s = %v\n", s.Key, s.Value)
	}
	for _, n := range resp.Notes {
		fmt.Fprintf(out, "Note: %s\n", configureClean(n))
	}
	if len(resp.Presets)+len(resp.AgentHosts)+len(resp.RulesFiles)+len(resp.Config) == 0 {
		fmt.Fprintln(out, "\nThe plan has no change.")
	}
}

func configureApply(out io.Writer, cwd, rulesDir string, resp rulechain.ConfigureResponse) ([]string, error) {
	for _, f := range resp.RulesFiles {
		target := filepath.Join(rulesDir, f.Name)
		if _, err := os.Lstat(target); err == nil {
			return nil, fmt.Errorf("%s already exists. No file was written. Rename or remove it, then run `ssg configure` again", target)
		}
	}
	var written []string
	if len(resp.RulesFiles) > 0 {
		if err := os.MkdirAll(rulesDir, 0o755); err != nil {
			return nil, fmt.Errorf("configure: %w. No file was written", err)
		}
	}
	for _, f := range resp.RulesFiles {
		target := filepath.Join(rulesDir, f.Name)
		if err := configureWriteCreateOnly(target, f.Text); err != nil {
			return written, fmt.Errorf("configure: %w. Written before the error: %s", err, strings.Join(written, ", "))
		}
		written = append(written, target)
		fmt.Fprintf(out, "Wrote %s\n", target)
	}
	written = append(written, configureApplyPresets(out, rulesDir, resp.Presets)...)
	if len(resp.AgentHosts) > 0 {
		configureInstallHosts(resp.AgentHosts, cwd)
	}
	if len(resp.Config) > 0 {
		path := configureConfigPath()
		if err := configureWriteConfig(path, resp.Config); err != nil {
			return written, fmt.Errorf("configure: config was not fully written (%w). Edit %s by hand or run the command again", err, path)
		}
		written = append(written, path)
		fmt.Fprintf(out, "Updated %s\n", path)
	}
	return written, nil
}

func configureWriteCreateOnly(path, text string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func configurePresetText(name string) string {
	if name == "strict" {
		return initStrictRules
	}
	return initMinimalRules
}

func configureApplyPresets(out io.Writer, rulesDir string, presets []string) []string {
	var written []string
	for _, name := range presets {
		installed := configureInstalled(rulesDir)
		text, left := configureNewPresetRules(configurePresetText(name), installed.IDs)
		if text == "" {
			fmt.Fprintf(out, "Preset %s: skipped, its rule ids are already in use.\n", name)
			continue
		}
		if len(left) > 0 {
			fmt.Fprintf(out, "Preset %s: left out the rules with ids already in use: %s.\n", name, strings.Join(left, ", "))
		}
		target := filepath.Join(rulesDir, "preset-"+name+".rules")
		if err := rulechain.CheckConfigureShadowFloor(text, filepath.Base(target), installed); err != nil {
			fmt.Fprintf(out, "Preset %s: skipped, nothing was written for it (%v).\n", name, err)
			continue
		}
		action, err := initWriteScaffoldFile(target, text, false)
		if err != nil {
			fmt.Fprintf(out, "Preset %s: not written (%v).\n", name, err)
			continue
		}
		if action != "created" {
			fmt.Fprintf(out, "Preset %s: not written, %s already exists.\n", name, target)
			continue
		}
		written = append(written, target)
		fmt.Fprintf(out, "Wrote %s\n", target)
	}
	return written
}

func configureNewPresetRules(text string, ids []string) (fresh string, left []string) {
	known := make(map[string]bool, len(ids))
	for _, id := range ids {
		known[id] = true
	}
	var blocks, cur []string
	curID := ""
	for _, line := range strings.Split(text, "\n") {
		if fields := strings.Fields(line); curID == "" && len(fields) >= 2 && fields[0] == "rule" {
			curID = fields[1]
		}
		if curID == "" {
			continue
		}
		cur = append(cur, line)
		if line != "}" {
			continue
		}
		if known[curID] {
			left = append(left, curID)
		} else {
			blocks = append(blocks, strings.Join(cur, "\n")+"\n")
		}
		cur, curID = nil, ""
	}
	return strings.Join(blocks, "\n"), left
}

func configureWireHosts(names []string, cwd string) {
	toggles, err := initLoadAgentToggles()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: agent hosts were not wired: %v\n", err)
		return
	}
	initInstallEachBestEffort(names, cwd, toggles, &initFlags{}, true)
}

func configureConfigPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	return filepath.Join(configureProjectRoot(), ".sigmashake", "config.toml")
}

func configureWriteConfig(path string, settings []rulechain.ConfigureSetting) error {
	if data, err := os.ReadFile(path); err == nil {
		if err := atomicWrite(path+".bak", string(data)); err != nil {
			return fmt.Errorf("backup failed: %w", err)
		}
	}
	for _, s := range settings {
		section, key, _ := strings.Cut(s.Key, ".")
		var err error
		if b, isBool := s.Value.(bool); s.Key == "hook.session_banner" && isBool {
			err = bannerWrite(path, b)
		} else {
			err = configureTomlUpsert(path, section, key, configureTomlLiteral(s.Value))
		}
		if err != nil {
			return fmt.Errorf("%s: %w", s.Key, err)
		}
	}
	return nil
}

func configureTomlLiteral(v any) string {
	if b, ok := v.(bool); ok {
		return strconv.FormatBool(b)
	}
	return strconv.Quote(fmt.Sprint(v))
}

func configureTomlUpsert(path, section, key, literal string) error {
	return tomlupsert.Upsert(path, section, key, literal)
}
