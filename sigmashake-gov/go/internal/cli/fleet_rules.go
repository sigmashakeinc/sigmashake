package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/fleetpublish"
	"github.com/sigmashakeinc/ssg-go/internal/fleetsig"
	"github.com/spf13/cobra"
)

const (
	fleetRulesTimeout        = 2 * time.Minute
	fleetManageStateMaxBytes = 1 << 20
)

func fleetManageStatePath() string { return config.Path("fleet-manage-state.json") }
func fleetKeyringPath() string     { return config.Path("fleet-keyring.json") }

func newFleetRulesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rules",
		Short: "Publish this host's rule set to a fleet group (one way)",
		Long: "Publish the rules of this host to the fleet group that a ruleset is bound to.\n\n" +
			"  ssg fleet rules publish                 Publish the rule set now\n" +
			"  ssg fleet rules publish --dry-run       Check the rule set and send nothing\n" +
			"  ssg fleet rules publisher enable        Publish by itself when a rule file changes\n" +
			"  ssg fleet rules publisher disable       Stop the automatic publish\n" +
			"  ssg fleet rules status                  Show the publisher and the applied rule set\n\n" +
			"The flow is one way: an edit on a member host never flows back.\n" +
			"A human runs these commands in a terminal. The kernel rule ssg_kernel_fleet_admin\n" +
			"denies them to an AI agent.",
	}
	cmd.AddCommand(
		newFleetRulesPublishCmd(),
		newFleetRulesPublisherCmd(),
		newFleetRulesStatusCmd(),
	)
	return cmd
}

func fleetRulesCtx(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, fleetRulesTimeout)
}

func newFleetRulesPublishCmd() *cobra.Command {
	var (
		group   string
		sources []string
		dryRun  bool
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "publish",
		Short: "Publish the rule set once",
		Long: "Collect the *.rules files of the source directories, scan them for secrets,\n" +
			"compute the rule-set hash, and send the set to the fleet server.\n" +
			"A secret finding refuses the publish. With --dry-run nothing is sent: the command\n" +
			"prints the file list, the hash, the ALLOW rules that agents will not apply, and\n" +
			"the secret-scan result.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := fleetRulesCtx(cmd)
			defer cancel()
			return fleetRulesRunPublish(ctx, cmd.OutOrStdout(), group, sources, dryRun, jsonOut)
		},
	}
	cmd.Flags().StringVar(&group, "group", "", "ruleset id or name, or the group id or name that the ruleset is bound to")
	cmd.Flags().StringArrayVar(&sources, "source", nil, "rule directory (repeatable; default: the sources of fleet.json)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "check the rule set locally and send nothing")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newFleetRulesPublisherCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "publisher",
		Short: "Turn the automatic publish on or off",
		Long: "The daemon watches the source directories and publishes after a change\n" +
			"(30 s quiet time). The setting is the \"publisher\" key of fleet.json.\n" +
			"The daemon reads fleet.json again every 30 s. A new setting starts the publisher.\n" +
			"A removed or disabled setting stops it. No restart is needed.",
	}
	var (
		group   string
		sources []string
		jsonOut bool
	)
	enable := &cobra.Command{
		Use:   "enable",
		Short: "Publish automatically when a rule file changes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := fleetRulesCtx(cmd)
			defer cancel()
			return fleetRulesRunPublisherEnable(ctx, cmd.OutOrStdout(), group, sources, jsonOut)
		},
	}
	enable.Flags().StringVar(&group, "group", "", "ruleset id or name, or the group id or name that the ruleset is bound to")
	enable.Flags().StringArrayVar(&sources, "source", nil, "rule directory (repeatable)")
	enable.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")

	var disableJSON bool
	disable := &cobra.Command{
		Use:   "disable",
		Short: "Stop the automatic publish",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return fleetRulesRunPublisherDisable(cmd.OutOrStdout(), disableJSON)
		},
	}
	disable.Flags().BoolVar(&disableJSON, "json", false, "machine-readable JSON output")
	cmd.AddCommand(enable, disable)
	return cmd
}

func newFleetRulesStatusCmd() *cobra.Command {
	var (
		offline bool
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the publisher setting, the local hash and the applied rule set",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := fleetRulesCtx(cmd)
			defer cancel()
			return fleetRulesRunStatus(ctx, cmd.OutOrStdout(), offline, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "do not ask the fleet server")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func fleetRulesClient() (fleetpublish.AgentHTTP, error) {
	if fleetReadAgentJwt() == nil {
		return nil, errors.New("this host is not enrolled in a fleet. Run: ssg fleet enroll")
	}
	base := fleetAgentBase()
	if base == "" {
		return nil, errFleetDiscontinued
	}
	return fleetpublish.NewAgentClient(base, fleetAgentJwtPath()), nil
}

func fleetRulesAbsSources(in []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		if strings.TrimSpace(s) == "" {
			return nil, errors.New("--source needs a directory")
		}
		abs, err := filepath.Abs(s)
		if err != nil {
			return nil, errors.New("--source is not a valid path")
		}
		abs = filepath.Clean(abs)
		if !seen[abs] {
			seen[abs] = true
			out = append(out, abs)
		}
	}
	return out, nil
}

func fleetRulesFail(err error) error {
	return &fleetExitError{code: 1, msg: fleetRulesExplain(err)}
}

func fleetRulesExplain(err error) string {
	var pe *fleetpublish.PublishError
	if !errors.As(err, &pe) {
		return err.Error()
	}
	hints := map[string]string{
		"secret_detected":    "Remove the secret from the file, then publish again.",
		"not_publisher":      "This agent is not the publisher of that ruleset. Ask an org admin to name this agent as the publisher.",
		"ruleset_ambiguous":  "Name the ruleset with --group.",
		"base_version_stale": "Another publish came first. Run the command again.",
		"hash_mismatch":      "The server computed another hash. Update ssg on this host.",
		"http_401":           "The agent JWT is not accepted. Run: ssg fleet status",
		"http_403":           "The fleet server refused the request.",
		"too_large":          "The rule set is over the size limit of the server.",
	}
	msg := pe.Error()
	if h, ok := hints[pe.Code]; ok {
		msg += ". " + h
	}
	return msg
}

func fleetRulesPrintJSON(out io.Writer, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	fmt.Fprintln(out, string(b))
}

func fleetRulesRunPublish(ctx context.Context, out io.Writer, group string, flagSources []string, dryRun, jsonOut bool) error {
	sources, err := fleetRulesAbsSources(flagSources)
	if err != nil {
		return fleetRulesFail(err)
	}
	cfg, cfgPresent, cfgErr := fleetpublish.LoadConfig(fleetConfigPath())
	sources, err = fleetRulesPickSources(sources, cfg, cfgPresent, cfgErr)
	if err != nil {
		return fleetRulesFail(err)
	}
	if group == "" && cfgPresent && cfgErr == nil {
		group = cfg.RulesetID
	}
	opts, err := fleetRulesPublishOptions(sources, group, dryRun)
	if err != nil {
		return fleetRulesFail(err)
	}
	res, perr := fleetpublish.PublishOnce(ctx, opts, dryRun)
	if jsonOut {
		fleetRulesPrintPublishJSON(out, res, perr)
	} else {
		fleetRulesPrintResult(out, res, sources, dryRun)
	}
	if perr != nil {
		return fleetRulesFail(perr)
	}
	return nil
}

func fleetRulesPickSources(sources []string, cfg fleetpublish.Config, cfgPresent bool, cfgErr error) ([]string, error) {
	if len(sources) == 0 {
		if cfgErr != nil {
			return nil, cfgErr
		}
		if cfgPresent {
			sources = cfg.Sources
		}
	}
	if len(sources) == 0 {
		return nil, errors.New("no rule source is set. Use --source <dir>, or run: ssg fleet rules publisher enable")
	}
	return sources, nil
}

func fleetRulesPublishOptions(sources []string, group string, dryRun bool) (fleetpublish.Options, error) {
	opts := fleetpublish.Options{Sources: sources, RulesetID: group, SSGVersion: Version}
	if !dryRun {
		client, cerr := fleetRulesClient()
		if cerr != nil {
			return opts, cerr
		}
		opts.Client = client
	}
	return opts, nil
}

func fleetRulesErrorCode(perr error) string {
	var pe *fleetpublish.PublishError
	if errors.As(perr, &pe) {
		return pe.Code
	}
	return "publish_failed"
}

func fleetRulesPrintPublishJSON(out io.Writer, res fleetpublish.Result, perr error) {
	payload := struct {
		fleetpublish.Result
		Error string `json:"error,omitempty"`
	}{Result: res}
	if perr != nil {
		payload.Error = fleetRulesErrorCode(perr)
	}
	fleetRulesPrintJSON(out, payload)
}

func fleetRulesPrintResult(out io.Writer, res fleetpublish.Result, sources []string, dryRun bool) {
	if dryRun {
		fmt.Fprintln(out, "Fleet rules publish (dry run, nothing is sent)")
	} else {
		fmt.Fprintln(out, "Fleet rules publish")
	}
	for _, s := range sources {
		fmt.Fprintf(out, "  Source   : %s\n", s)
	}
	fmt.Fprintf(out, "  Files    : %d (%d bytes)\n", res.FileCount, res.Bytes)
	for _, f := range res.Files {
		fmt.Fprintf(out, "    %s\n", f)
	}
	if res.Hash != "" {
		fmt.Fprintf(out, "  Hash     : %s\n", res.Hash)
	}
	fleetRulesPrintFindings(out, res)
	if len(res.InertAllow) > 0 {
		fmt.Fprintf(out, "  ALLOW    : %d rule(s) that agents do not apply (a file-backed ALLOW rule is rejected on the agent)\n", len(res.InertAllow))
		for _, r := range res.InertAllow {
			fmt.Fprintf(out, "    %s:%d  %s\n", r.Path, r.Line, r.RuleID)
		}
	}
	if dryRun {
		return
	}
	fleetRulesPrintOutcome(out, res)
}

func fleetRulesPrintFindings(out io.Writer, res fleetpublish.Result) {
	if len(res.Findings) == 0 {
		fmt.Fprintln(out, "  Secrets  : none found")
		return
	}
	fmt.Fprintf(out, "  Secrets  : %d finding(s). The publish is refused.\n", len(res.Findings))
	for _, f := range res.Findings {
		fmt.Fprintf(out, "    %s:%d  %s\n", f.Path, f.Line, f.Pattern)
	}
}

func fleetRulesPrintOutcome(out io.Writer, res fleetpublish.Result) {
	switch {
	case res.Published:
		fmt.Fprintf(out, "  Published: ruleset %s version %d", res.RulesetID, res.Version)
		if res.Status != "" {
			fmt.Fprintf(out, " (%s)", res.Status)
		}
		if res.Targets > 0 {
			fmt.Fprintf(out, ", %d target agent(s)", res.Targets)
		}
		fmt.Fprintln(out)
	case res.Unchanged:
		fmt.Fprintf(out, "  Unchanged: ruleset %s already holds this rule set (version %d)\n", res.RulesetID, res.Version)
	}
}

func fleetRulesRunPublisherEnable(ctx context.Context, out io.Writer, group string, flagSources []string, jsonOut bool) error {
	if strings.TrimSpace(group) == "" {
		return fleetRulesFail(errors.New("--group is needed"))
	}
	sources, err := fleetRulesAbsSources(flagSources)
	if err != nil {
		return fleetRulesFail(err)
	}
	if len(sources) == 0 {
		return fleetRulesFail(errors.New("--source <dir> is needed (repeat it for more than one directory)"))
	}
	res, perr := fleetpublish.PublishOnce(ctx, fleetpublish.Options{Sources: sources, SSGVersion: Version}, true)
	if perr != nil {
		if !jsonOut {
			fleetRulesPrintResult(out, res, sources, true)
		}
		return fleetRulesFail(perr)
	}
	pr, err := fleetRulesSavePublisherConfig(ctx, group, sources)
	if err != nil {
		return fleetRulesFail(err)
	}
	if jsonOut {
		fleetRulesPrintJSON(out, map[string]any{"enabled": true, "ruleset_id": pr.RulesetID, "sources": sources, "file_count": res.FileCount, "ruleset_hash": res.Hash})
		return nil
	}
	fmt.Fprintf(out, "Publisher enabled for ruleset %s (%s)\n", pr.RulesetID, pr.Name)
	for _, s := range sources {
		fmt.Fprintf(out, "  Source   : %s\n", s)
	}
	fmt.Fprintf(out, "  Files    : %d, hash %s\n", res.FileCount, res.Hash)
	fmt.Fprintln(out, "The daemon reads this setting within 30 s and starts the publisher. Run `ssg fleet rules publish` to publish now.")
	return nil
}

func fleetRulesSavePublisherConfig(ctx context.Context, group string, sources []string) (fleetpublish.PublisherRuleset, error) {
	client, err := fleetRulesClient()
	if err != nil {
		return fleetpublish.PublisherRuleset{}, err
	}
	list, err := fleetpublish.ListPublisherRulesets(ctx, client)
	if err != nil {
		return fleetpublish.PublisherRuleset{}, err
	}
	pr, err := fleetpublish.ResolveRuleset(list, strings.TrimSpace(group))
	if err != nil {
		return pr, err
	}
	cfg := fleetpublish.Config{RulesetID: pr.RulesetID, Sources: sources, Enabled: true}
	if err := cfg.Validate(); err != nil {
		return pr, err
	}
	if err := fleetpublish.SaveConfig(fleetConfigPath(), cfg); err != nil {
		return pr, fmt.Errorf("fleet.json could not be written: %w", err)
	}
	return pr, nil
}

func fleetRulesRunPublisherDisable(out io.Writer, jsonOut bool) error {
	cfg, present, err := fleetpublish.LoadConfig(fleetConfigPath())
	if err != nil {
		return fleetRulesFail(err)
	}
	if !present {
		if jsonOut {
			fleetRulesPrintJSON(out, map[string]any{"enabled": false, "changed": false})
		} else {
			fmt.Fprintln(out, "No publisher is set. Nothing to disable.")
		}
		return nil
	}
	changed := cfg.Enabled
	cfg.Enabled = false
	cfg.Auto = false
	if err := fleetpublish.SaveConfig(fleetConfigPath(), cfg); err != nil {
		return fleetRulesFail(fmt.Errorf("fleet.json could not be written: %w", err))
	}
	if jsonOut {
		fleetRulesPrintJSON(out, map[string]any{"enabled": false, "changed": changed})
		return nil
	}
	if changed {
		fmt.Fprintln(out, "Publisher disabled. The daemon stops it within 30 s.")
	} else {
		fmt.Fprintln(out, "The publisher was already disabled.")
	}
	return nil
}

type fleetRulesetSnapshot struct {
	RulesetID      *string `json:"ruleset_id"`
	AppliedVersion int     `json:"applied_version,omitempty"`
	AppliedHash    *string `json:"applied_hash"`
	LocalHash      *string `json:"local_hash"`
	State          string  `json:"state"`
	ErrorCode      *string `json:"error_code"`
	AppliedAt      int64   `json:"applied_at,omitempty"`
	RuleCount      int     `json:"rule_count"`
	RejectedAllow  int     `json:"rejected_allow"`
	RejectedKernel int     `json:"rejected_kernel"`
}

type fleetTrustSnapshot struct {
	Source string   `json:"source"`
	State  string   `json:"state"`
	Kids   []string `json:"kids"`
}

type fleetManageSnapshot struct {
	Trust   *fleetTrustSnapshot   `json:"trust,omitempty"`
	Ruleset *fleetRulesetSnapshot `json:"ruleset,omitempty"`
}

func fleetReadManageRuleset() *fleetRulesetSnapshot {
	p := fleetManageStatePath()
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > fleetManageStateMaxBytes {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var st struct {
		Reports map[string]json.RawMessage `json:"reports"`
	}
	if json.Unmarshal(raw, &st) != nil {
		return nil
	}
	rep, ok := st.Reports["ruleset"]
	if !ok {
		return nil
	}
	var snap fleetRulesetSnapshot
	if json.Unmarshal(rep, &snap) != nil || snap.State == "" {
		return nil
	}
	return &snap
}

func fleetReadTrust(org string) *fleetTrustSnapshot {
	ts, src, err := fleetsig.LoadTrustSetFor(fleetKeyringPath(), authFleetBase(""), org, nil)
	snap := &fleetTrustSnapshot{Source: string(src), State: fleetsig.StateOK, Kids: []string{}}
	if ts != nil {
		snap.Kids = ts.Kids()
	}
	switch {
	case errors.Is(err, fleetsig.ErrKeyringMismatch):
		snap.State = fleetsig.StateKeyringMismatch
	case err != nil || len(snap.Kids) == 0:
		snap.State = fleetsig.StateNoTrustAnchor
	}
	return snap
}

func fleetManageStatus(org string) *fleetManageSnapshot {
	snap := &fleetManageSnapshot{Ruleset: fleetReadManageRuleset()}
	if snap.Ruleset != nil {
		snap.Trust = fleetReadTrust(org)
	}
	if snap.Ruleset == nil && snap.Trust == nil {
		return nil
	}
	return snap
}

func fleetManageLines(m *fleetManageSnapshot) []string {
	if m == nil {
		return nil
	}
	var lines []string
	if r := m.Ruleset; r != nil {
		lines = append(lines, fleetManageRulesetLine(r))
	}
	if t := m.Trust; t != nil {
		lines = append(lines, fleetManageTrustLine(t))
	}
	return lines
}

func fleetManageRulesetLine(r *fleetRulesetSnapshot) string {
	line := "  Ruleset  : " + r.State
	if r.RulesetID != nil && *r.RulesetID != "" {
		line += " " + *r.RulesetID
		if r.AppliedVersion > 0 {
			line += fmt.Sprintf(" v%d", r.AppliedVersion)
		}
	}
	if r.RuleCount > 0 {
		line += fmt.Sprintf(" (%d rules", r.RuleCount)
		if r.RejectedAllow > 0 {
			line += fmt.Sprintf(", %d ALLOW rejected", r.RejectedAllow)
		}
		if r.RejectedKernel > 0 {
			line += fmt.Sprintf(", %d kernel-weaken rejected", r.RejectedKernel)
		}
		line += ")"
	}
	if r.ErrorCode != nil && *r.ErrorCode != "" {
		line += " [" + *r.ErrorCode + "]"
	}
	return line
}

func fleetManageTrustLine(t *fleetTrustSnapshot) string {
	line := "  Trust    : " + t.State
	if t.Source != "" && t.Source != string(fleetsig.SourceNone) {
		line += " (" + t.Source
		if len(t.Kids) > 0 {
			line += ", keys " + strings.Join(t.Kids, ", ")
		}
		line += ")"
	}
	return line
}

type fleetRulesLocal struct {
	Files    int    `json:"file_count"`
	Hash     string `json:"ruleset_hash,omitempty"`
	Secrets  int    `json:"secret_findings"`
	Inert    int    `json:"inert_allow"`
	ErrorMsg string `json:"error,omitempty"`
}

type fleetRulesStatusDoc struct {
	Publisher struct {
		Configured  bool     `json:"configured"`
		Enabled     bool     `json:"enabled"`
		RulesetID   string   `json:"ruleset_id,omitempty"`
		Sources     []string `json:"sources"`
		ConfigError string   `json:"config_error,omitempty"`
	} `json:"publisher"`
	Local   *fleetRulesLocal                `json:"local,omitempty"`
	Remote  []fleetpublish.PublisherRuleset `json:"remote,omitempty"`
	Error   string                          `json:"remote_error,omitempty"`
	Applied *fleetRulesetSnapshot           `json:"applied,omitempty"`
	InSync  *bool                           `json:"in_sync,omitempty"`
}

func fleetRulesRunStatus(ctx context.Context, out io.Writer, offline, jsonOut bool) error {
	var doc fleetRulesStatusDoc
	doc.Publisher.Sources = []string{}
	fleetRulesStatusPublisher(&doc)
	if len(doc.Publisher.Sources) > 0 {
		fleetRulesStatusLocal(ctx, &doc)
	}
	doc.Applied = fleetReadManageRuleset()
	if !offline && fleetReadAgentJwt() != nil {
		client, _ := fleetRulesClient()
		list, err := fleetpublish.ListPublisherRulesets(ctx, client)
		if err != nil {
			doc.Error = fleetRulesExplain(err)
		} else {
			doc.Remote = list
		}
	}
	fleetRulesStatusInSync(&doc)
	if jsonOut {
		fleetRulesPrintJSON(out, doc)
		return nil
	}
	fmt.Fprintln(out, "Fleet rules status")
	fleetRulesPrintPublisherLine(out, doc)
	for _, s := range doc.Publisher.Sources {
		fmt.Fprintf(out, "  Source   : %s\n", s)
	}
	if l := doc.Local; l != nil {
		fleetRulesPrintLocalLine(out, l)
	}
	fleetRulesPrintRemoteLines(out, doc)
	if a := doc.Applied; a != nil {
		for _, l := range fleetManageLines(&fleetManageSnapshot{Ruleset: a}) {
			fmt.Fprintln(out, l)
		}
	}
	return nil
}

func fleetRulesStatusPublisher(doc *fleetRulesStatusDoc) {
	cfg, present, cfgErr := fleetpublish.LoadConfig(fleetConfigPath())
	switch {
	case cfgErr != nil:
		doc.Publisher.ConfigError = cfgErr.Error()
	case present:
		doc.Publisher.Configured = true
		doc.Publisher.Enabled = cfg.Enabled
		doc.Publisher.RulesetID = cfg.RulesetID
		if cfg.Sources != nil {
			doc.Publisher.Sources = cfg.Sources
		}
	}
}

func fleetRulesStatusLocal(ctx context.Context, doc *fleetRulesStatusDoc) {
	res, perr := fleetpublish.PublishOnce(ctx, fleetpublish.Options{Sources: doc.Publisher.Sources, SSGVersion: Version}, true)
	doc.Local = &fleetRulesLocal{Files: res.FileCount, Hash: res.Hash, Secrets: len(res.Findings), Inert: len(res.InertAllow)}
	if perr != nil {
		doc.Local.ErrorMsg = fleetRulesErrorCode(perr)
	}
}

func fleetRulesStatusInSync(doc *fleetRulesStatusDoc) {
	if doc.Local == nil || doc.Local.Hash == "" || doc.Publisher.RulesetID == "" {
		return
	}
	for _, r := range doc.Remote {
		if r.RulesetID == doc.Publisher.RulesetID {
			same := r.ActiveHash != "" && r.ActiveHash == doc.Local.Hash
			doc.InSync = &same
		}
	}
}

func fleetRulesPrintPublisherLine(out io.Writer, doc fleetRulesStatusDoc) {
	switch {
	case doc.Publisher.ConfigError != "":
		fmt.Fprintf(out, "  Publisher: fleet.json is not usable (%s)\n", doc.Publisher.ConfigError)
	case !doc.Publisher.Configured:
		fmt.Fprintln(out, "  Publisher: not set. Run: ssg fleet rules publisher enable --group <g> --source <dir>")
	case doc.Publisher.Enabled:
		fmt.Fprintf(out, "  Publisher: enabled for %s\n", doc.Publisher.RulesetID)
	default:
		fmt.Fprintf(out, "  Publisher: disabled (ruleset %s)\n", doc.Publisher.RulesetID)
	}
}

func fleetRulesPrintLocalLine(out io.Writer, l *fleetRulesLocal) {
	fmt.Fprintf(out, "  Local    : %d file(s), hash %s", l.Files, l.Hash)
	if l.Secrets > 0 {
		fmt.Fprintf(out, ", %d secret finding(s)", l.Secrets)
	}
	if l.ErrorMsg != "" {
		fmt.Fprintf(out, " [%s]", l.ErrorMsg)
	}
	fmt.Fprintln(out)
}

func fleetRulesPrintRemoteLines(out io.Writer, doc fleetRulesStatusDoc) {
	for _, r := range doc.Remote {
		v := "no version yet"
		if r.ActiveVersion != nil {
			v = fmt.Sprintf("v%d", *r.ActiveVersion)
		}
		fmt.Fprintf(out, "  Server   : %s (%s) group %s, active %s, approval %s\n", r.RulesetID, r.Name, r.GroupName, v, r.Approval)
	}
	if doc.Error != "" {
		fmt.Fprintf(out, "  Server   : not reachable (%s)\n", doc.Error)
	}
	if doc.InSync == nil {
		return
	}
	if *doc.InSync {
		fmt.Fprintln(out, "  In sync  : the local rule set equals the active version on the server")
	} else {
		fmt.Fprintln(out, "  In sync  : no. The local rule set differs from the active version on the server")
	}
}
