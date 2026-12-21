//go:build darwin

package firewall

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	pfctlPath          = "/sbin/pfctl"
	socketfilterfwPath = "/usr/libexec/ApplicationFirewall/socketfilterfw"
	ssgAnchor          = "com.sigmashake.ssg"
)

func darwinInstallHint() string {
	return "pfctl (" + pfctlPath + ") and the Application Firewall CLI (" + socketfilterfwPath + ") ship with every stock macOS install — " +
		"their absence usually means a non-standard OS image or a damaged system volume; verify with `ls -l " + pfctlPath + " " + socketfilterfwPath + "`"
}

func rootHint(sub string) string {
	return fmt.Sprintf("retry with: sudo ssg firewall %s", sub)
}

func looksLikePermissionDenied(s string) bool {
	s = strings.ToLower(s)
	needles := []string{
		"permission denied",
		"must be root",
		"need to be root",
		"operation not permitted",
		"requires privileges",
		"you do not have permission",
	}
	for _, needle := range needles {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

func (c *Controller) darwinDetectBackend() (Backend, error) {
	if err := checkOS(); err != nil {
		return "", err
	}
	lp := c.lookPath()
	_, pfErr := lp(pfctlPath)
	_, sfwErr := lp(socketfilterfwPath)
	if pfErr != nil && sfwErr != nil {
		return "", fmt.Errorf("%w - %s", ErrNoBackend, darwinInstallHint())
	}
	return BackendDarwinFW, nil
}

func (c *Controller) osDetectBackend() (Backend, error) {
	return c.darwinDetectBackend()
}

func (c *Controller) osProbePlatform() probePlatform {
	return probePlatform{
		Candidates: []probeCandidate{
			{Name: "pfctl", Lookup: pfctlPath},
			{Name: "socketfilterfw", Lookup: socketfilterfwPath},
		},
		PrivilegeNeeded: PrivilegeRoot,
		HavePrivilege:   probeGeteuid() == 0,
		How: []string{
			"sudo ssg firewall status",
			"Run the ssg daemon as root (a LaunchDaemon in /Library/LaunchDaemons runs as root) to let the dashboard manage rules",
			"Or grant just this binary: add a sudoers line — " + sudoersLine(),
		},
		InstallFix: darwinInstallHint(),
	}
}

func (c *Controller) resolvePFCtl() (string, error) {
	if _, err := c.lookPath()(pfctlPath); err != nil {
		return "", fmt.Errorf("%w: pfctl not found at %s - %s", ErrNoBackend, pfctlPath, darwinInstallHint())
	}
	return pfctlPath, nil
}

func (c *Controller) resolveSocketFilterFW() (string, error) {
	if _, err := c.lookPath()(socketfilterfwPath); err != nil {
		return "", fmt.Errorf("%w: socketfilterfw not found at %s - %s", ErrNoBackend, socketfilterfwPath, darwinInstallHint())
	}
	return socketfilterfwPath, nil
}

func darwinClassifyFailure(sub, stdout, stderr string, code int) error {
	if looksLikePermissionDenied(stdout) || looksLikePermissionDenied(stderr) {
		msg := strings.TrimSpace(stdout)
		if msg == "" {
			msg = strings.TrimSpace(stderr)
		}
		return fmt.Errorf("%w: %s - %s", ErrNeedsRoot, msg, rootHint(sub))
	}
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = strings.TrimSpace(stdout)
	}
	return fmt.Errorf("%w: exited %d: %s", ErrBackendFailed, code, msg)
}

func (c *Controller) darwinExec(ctx context.Context, sub, path string, args []string) (Result, error) {
	res := Result{Backend: BackendDarwinFW, Argv: append([]string{}, args...)}
	stdout, stderr, code, err := c.runner()(ctx, path, args...)
	res.Stdout, res.Stderr = stdout, stderr
	if err != nil {
		if looksLikePermissionDenied(err.Error()) {
			return res, fmt.Errorf("%w: %v - %s", ErrNeedsRoot, err, rootHint(sub))
		}
		return res, fmt.Errorf("firewall: could not launch %s: %w", path, err)
	}
	if code != 0 {
		return res, darwinClassifyFailure(sub, stdout, stderr, code)
	}
	return res, nil
}

var sfwStateRe = lazyRe(`State\s*=\s*(\d+)`)

func parseSocketfilterfwGlobalState(stdout string) (enabled bool, stateDesc string, err error) {
	trimmed := strings.TrimSpace(stdout)
	if m := sfwStateRe().FindStringSubmatch(trimmed); m != nil {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil {
			return n != 0, trimmed, nil
		}
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "disabled"):
		return false, trimmed, nil
	case strings.Contains(lower, "enabled"):
		return true, trimmed, nil
	default:
		return false, "", fmt.Errorf("%w: unrecognized --getglobalstate output: %q", ErrBackendFailed, trimmed)
	}
}

var anchorReferenceRe = lazyRe(`(?m)^\s*anchor\s+"` + regexp.QuoteMeta(ssgAnchor) + `"`)

func anchorIsWired(mainRuleset string) bool {
	return anchorReferenceRe().MatchString(mainRuleset)
}

func (c *Controller) darwinAnchorWiringCheck(ctx context.Context, pfPath, sub string) (wired bool, raw string, err error) {
	res, err := c.darwinExec(ctx, sub, pfPath, []string{"-s", "rules"})
	if err != nil {
		return false, "", err
	}
	return anchorIsWired(res.Stdout), res.Stdout, nil
}

var pfStatusRe = lazyRe(`(?mi)^[ \t]*Status:[ \t]*([A-Za-z]+)`)

func parsePFInfoStatus(stdout string) (enabled bool, statusDesc string, err error) {
	m := pfStatusRe().FindStringSubmatch(stdout)
	if m == nil {
		return false, "", fmt.Errorf("%w: unrecognized `pfctl -s info` output - cannot determine whether pf is enabled: %q",
			ErrBackendFailed, strings.TrimSpace(stdout))
	}
	desc := strings.TrimSpace(m[0])
	switch strings.ToLower(m[1]) {
	case "enabled":
		return true, desc, nil
	case "disabled":
		return false, desc, nil
	default:
		return false, desc, fmt.Errorf("%w: unrecognized pf status token %q in `pfctl -s info` output - cannot determine whether pf is enabled",
			ErrBackendFailed, m[1])
	}
}

func (c *Controller) darwinPFEnabledCheck(ctx context.Context, pfPath, sub string) (enabled bool, statusDesc string, err error) {
	res, err := c.darwinExec(ctx, sub, pfPath, []string{"-s", "info"})
	if err != nil {
		return false, "", err
	}
	return parsePFInfoStatus(res.Stdout)
}

const pfEnableHint = "enable pf yourself with `sudo pfctl -E` (ssg never changes global pf state for you — /etc/pf.conf specifies that " +
	"each component which utilizes PF is responsible for enabling and disabling PF via -E and -X as documented in pfctl(8)), then retry"

func darwinPFDisabledErr(statusDesc string) error {
	return fmt.Errorf(
		"%w: pf is disabled on this host (`pfctl -s info` reports %q) - rules written into the %s anchor would be stored but never evaluated, "+
			"and pf would still accept the write and exit 0; %s",
		ErrBackendFailed, statusDesc, ssgAnchor, pfEnableHint)
}

func darwinPFDisabledAndDetachedErr(statusDesc string) error {
	return fmt.Errorf(
		"%w: two preconditions are unmet, so rules written into the %s anchor would be stored but never evaluated: "+
			"(1) pf is disabled (`pfctl -s info` reports %q) - %s; and "+
			"(2) the %s anchor is not referenced by the active pf ruleset (checked `pfctl -s rules` for an `anchor \"%s\"` line) - "+
			"wire it by adding `anchor \"%s\"` to /etc/pf.conf (or an anchor file it loads) and reloading pf. Fix both, then retry",
		ErrBackendFailed, ssgAnchor, statusDesc, pfEnableHint, ssgAnchor, ssgAnchor, ssgAnchor)
}

func darwinDetachedAnchorErr() error {
	return fmt.Errorf(
		"%w: the %s anchor is not referenced by the active pf ruleset (checked `pfctl -s rules` for an `anchor \"%s\"` line) — "+
			"rules written into it would be stored but never evaluated; wire it by adding `anchor \"%s\"` to /etc/pf.conf "+
			"(or an anchor file it loads) and reloading pf, then retry",
		ErrBackendFailed, ssgAnchor, ssgAnchor, ssgAnchor,
	)
}

func (c *Controller) darwinLivenessGate(ctx context.Context, pfPath, sub string) error {
	wired, _, err := c.darwinAnchorWiringCheck(ctx, pfPath, sub)
	if err != nil {
		return err
	}
	if wired {
		enabled, statusDesc, pfErr := c.darwinPFEnabledCheck(ctx, pfPath, sub)
		if pfErr != nil {
			return pfErr
		}
		if !enabled {
			return darwinPFDisabledErr(statusDesc)
		}
		return nil
	}
	if enabled, statusDesc, pfErr := c.darwinPFEnabledCheck(ctx, pfPath, sub); pfErr == nil && !enabled {
		return darwinPFDisabledAndDetachedErr(statusDesc)
	}
	return darwinDetachedAnchorErr()
}

var darwinNonFilterAnchorClasses = []struct {
	selector string
	desc     string
}{
	{"nat", "address-translation rules (nat/rdr/binat)"},
	{"dummynet", "dummynet traffic-shaping rules"},
	{"Tables", "table definitions"},
}

var darwinPFCTLPreambleSubstrings = []string{
	"no altq support in kernel",
	"altq related functions disabled",
}

func darwinIsPFCTLPreambleLine(line string) bool {
	lower := strings.ToLower(line)
	for _, s := range darwinPFCTLPreambleSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

func darwinFirstContentLine(stdout string) string {
	for _, line := range strings.Split(stdout, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || darwinIsPFCTLPreambleLine(trimmed) {
			continue
		}
		return trimmed
	}
	return ""
}

func darwinNonFilterAnchorErr(desc, selector, sample string) error {
	return fmt.Errorf(
		"%w: anchor %s contains %s that ssg does not manage (`pfctl -a %s -s %s` reports %q) - loading ssg's filter rules with "+
			"`pfctl -a %s -f -` replaces EVERY ruleset class in the anchor and would destroy that content; refusing to clobber it. "+
			"Move it to a different anchor (or remove it) with `sudo pfctl -a %s -s %s` inspected first, then retry",
		ErrBackendFailed, ssgAnchor, desc, ssgAnchor, selector, sample, ssgAnchor, ssgAnchor, selector)
}

func (c *Controller) darwinCheckNonFilterAnchorContent(ctx context.Context, pfPath, sub string) error {
	for _, class := range darwinNonFilterAnchorClasses {
		res, err := c.darwinExec(ctx, sub, pfPath, []string{"-a", ssgAnchor, "-s", class.selector})
		if err != nil {
			return err
		}
		if sample := darwinFirstContentLine(res.Stdout); sample != "" {
			return darwinNonFilterAnchorErr(class.desc, class.selector, sample)
		}
	}
	return nil
}

func (c *Controller) darwinPFStateSummary(ctx context.Context, pfPath string) string {
	enabled, statusDesc, err := c.darwinPFEnabledCheck(ctx, pfPath, "status")
	if err != nil {
		if errors.Is(err, ErrNeedsRoot) {
			return "undetermined (reading pf's status requires root — re-run as root for a live `pfctl -s info` check)"
		}
		return "undetermined (" + err.Error() + ")"
	}
	if !enabled {
		return "DISABLED (" + statusDesc + ") — pf evaluates nothing, so rules in the ssg anchor are stored but never evaluated; " + pfEnableHint
	}
	return "enabled (" + statusDesc + ")"
}

func (c *Controller) darwinAnchorSummary(ctx context.Context, pfPath string) string {
	wired, _, err := c.darwinAnchorWiringCheck(ctx, pfPath, "status")
	if err != nil {
		if errors.Is(err, ErrNeedsRoot) {
			return "undetermined (reading the main pf ruleset requires root — re-run as root for a live wiring check)"
		}
		return "undetermined (" + err.Error() + ")"
	}
	if !wired {
		return "NOT WIRED — rules loaded into this anchor are stored but never evaluated; add `anchor \"" + ssgAnchor + "\"` to /etc/pf.conf and reload pf"
	}
	return "wired into the active ruleset"
}

const darwinScopeNote = "scope: `ssg firewall enable|disable` toggles ONLY the macOS Application Firewall (socketfilterfw). " +
	"It does NOT touch pf: rules in the " + ssgAnchor + " pf anchor are unaffected and keep filtering — " +
	"manage those with `ssg firewall allow|deny|delete`."

func darwinWithScopeNote(res Result) Result {
	out := strings.TrimRight(res.Stdout, "\r\n")
	if out != "" {
		out += "\n"
	}
	res.Stdout = out + darwinScopeNote
	return res
}

func (c *Controller) osStatus(ctx context.Context) (StatusResult, error) {
	sfwPath, err := c.resolveSocketFilterFW()
	if err != nil {
		return StatusResult{}, err
	}
	res, err := c.darwinExec(ctx, "status", sfwPath, []string{"--getglobalstate"})
	if err != nil {
		return StatusResult{}, err
	}
	enabled, stateDesc, err := parseSocketfilterfwGlobalState(res.Stdout)
	if err != nil {
		return StatusResult{}, err
	}

	summary := "macOS Application Firewall (socketfilterfw) — the `enabled` state reported above: " + stateDesc
	if pfPath, pfErr := c.resolvePFCtl(); pfErr != nil {
		summary += "\npf packet filter: undetermined (pfctl unavailable - " + pfErr.Error() + ")"
		summary += "\nanchor " + ssgAnchor + ": pfctl unavailable - " + pfErr.Error()
	} else {
		summary += "\npf packet filter: " + c.darwinPFStateSummary(ctx, pfPath)
		summary += "\nanchor " + ssgAnchor + ": " + c.darwinAnchorSummary(ctx, pfPath)
	}
	summary += "\n" + darwinScopeNote
	return StatusResult{Backend: BackendDarwinFW, Enabled: enabled, Summary: summary}, nil
}

func (c *Controller) osEnable(ctx context.Context) (Result, error) {
	path, err := c.resolveSocketFilterFW()
	if err != nil {
		return Result{}, err
	}
	res, err := c.darwinExec(ctx, "enable --yes", path, []string{"--setglobalstate", "on"})
	if err != nil {
		return res, err
	}
	return darwinWithScopeNote(res), nil
}

func (c *Controller) osDisable(ctx context.Context) (Result, error) {
	path, err := c.resolveSocketFilterFW()
	if err != nil {
		return Result{}, err
	}
	res, err := c.darwinExec(ctx, "disable --yes", path, []string{"--setglobalstate", "off"})
	if err != nil {
		return res, err
	}
	return darwinWithScopeNote(res), nil
}

func darwinRuleFingerprint(r Rule) string {
	fp := fmt.Sprintf("ssg:%d/%s", r.Port, r.Proto)
	if r.From != "" {
		fp += ":" + canonicalCIDR(r.From)
	}
	if r.Comment != "" {
		fp += ":" + r.Comment
	}
	return fp
}

func darwinVerdict(d Decision) string {
	if d == DecisionDeny {
		return "block"
	}
	return "pass"
}

func darwinRenderRuleLine(r Rule, d Decision) string {
	from := "any"
	if r.From != "" {
		from = canonicalCIDR(r.From)
	}
	return fmt.Sprintf("%s in quick proto %s from %s to any port = %d label %q",
		darwinVerdict(d), r.Proto, from, r.Port, darwinRuleFingerprint(r))
}

func darwinAnchorLineOwned(line string) bool {
	return strings.Contains(line, `label "ssg:`)
}

func (c *Controller) darwinReadAnchorLines(ctx context.Context, pfPath, sub string) ([]string, error) {
	res, err := c.darwinExec(ctx, sub, pfPath, []string{"-a", ssgAnchor, "-s", "rules"})
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, line := range strings.Split(res.Stdout, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || darwinIsPFCTLPreambleLine(trimmed) {
			continue
		}
		if !darwinAnchorLineOwned(trimmed) {
			return nil, fmt.Errorf(
				"%w: anchor %s contains a rule ssg did not create (%q) — refusing to touch it; inspect with `sudo pfctl -a %s -s rules` and remove the foreign rule manually before retrying",
				ErrBackendFailed, ssgAnchor, trimmed, ssgAnchor)
		}
		lines = append(lines, trimmed)
	}
	return lines, nil
}

func darwinRenderAnchor(existingLines []string, add *string, removeFingerprint string) string {
	var out []string
	for _, line := range existingLines {
		if removeFingerprint != "" && strings.Contains(line, `label "`+removeFingerprint+`"`) {
			continue
		}
		out = append(out, line)
	}
	if add != nil {
		out = append(out, *add)
	}
	return strings.Join(out, "\n") + "\n"
}

func (c *Controller) darwinLoadAnchor(ctx context.Context, sub, pfPath, rulesetText string) (Result, error) {
	_, dryStderr, dryCode, dryErr := c.runnerStdin()(ctx, pfPath, rulesetText, "-n", "-f", "-")
	if dryErr != nil {
		return Result{}, fmt.Errorf("firewall: could not launch pfctl dry-run: %w", dryErr)
	}
	if dryCode != 0 {
		return Result{}, fmt.Errorf("%w: pfctl rejected the rendered anchor ruleset (syntax check): %s", ErrBackendFailed, strings.TrimSpace(dryStderr))
	}

	argv := []string{"-a", ssgAnchor, "-f", "-"}
	stdout, stderr, code, err := c.runnerStdin()(ctx, pfPath, rulesetText, argv...)
	res := Result{Backend: BackendDarwinFW, Argv: argv, Stdout: stdout, Stderr: stderr}
	if err != nil {
		if looksLikePermissionDenied(err.Error()) {
			return res, fmt.Errorf("%w: %v - %s", ErrNeedsRoot, err, rootHint(sub))
		}
		return res, fmt.Errorf("firewall: could not launch pfctl: %w", err)
	}
	if code != 0 {
		return res, darwinClassifyFailure(sub, stdout, stderr, code)
	}
	return res, nil
}

func (c *Controller) darwinPreflight(ctx context.Context, r Rule, sub string) (pfPath string, existing []string, err error) {
	if err := r.Validate(); err != nil {
		return "", nil, err
	}
	pfPath, err = c.resolvePFCtl()
	if err != nil {
		return "", nil, err
	}
	if err := c.darwinLivenessGate(ctx, pfPath, sub); err != nil {
		return "", nil, err
	}
	if err := c.darwinCheckNonFilterAnchorContent(ctx, pfPath, sub); err != nil {
		return "", nil, err
	}
	existing, err = c.darwinReadAnchorLines(ctx, pfPath, sub)
	if err != nil {
		return "", nil, err
	}
	return pfPath, existing, nil
}

func (c *Controller) osApply(ctx context.Context, r Rule, d Decision) (Result, error) {
	sub := string(d) + " ..."
	pfPath, existing, err := c.darwinPreflight(ctx, r, sub)
	if err != nil {
		return Result{}, err
	}
	newLine := darwinRenderRuleLine(r, d)
	rulesetText := darwinRenderAnchor(existing, &newLine, "")
	return c.darwinLoadAnchor(ctx, sub, pfPath, rulesetText)
}

func (c *Controller) osDelete(ctx context.Context, r Rule) (Result, error) {
	sub := "delete ..."
	pfPath, existing, err := c.darwinPreflight(ctx, r, sub)
	if err != nil {
		return Result{}, err
	}
	fp := darwinRuleFingerprint(r)
	found := false
	for _, line := range existing {
		if strings.Contains(line, `label "`+fp+`"`) {
			found = true
			break
		}
	}
	if !found {
		return Result{}, fmt.Errorf("%w: no rule in anchor %s matches port=%d proto=%s from=%q comment=%q", ErrRuleNotFound, ssgAnchor, r.Port, r.Proto, r.From, r.Comment)
	}

	rulesetText := darwinRenderAnchor(existing, nil, fp)
	return c.darwinLoadAnchor(ctx, sub, pfPath, rulesetText)
}
