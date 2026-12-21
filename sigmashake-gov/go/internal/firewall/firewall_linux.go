//go:build linux

package firewall

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

func installHint() string {
	return "install one: sudo apt install ufw (Debian/Ubuntu) | sudo dnf install nftables (Fedora/RHEL) | sudo pacman -S nftables (Arch)"
}

func rootHint(sub string) string {
	return fmt.Sprintf("retry with: sudo ssg firewall %s", sub)
}

func (c *Controller) osProbePlatform() probePlatform {
	return probePlatform{
		Candidates: []probeCandidate{
			{Name: "ufw", Lookup: "ufw"},
			{Name: "nft", Lookup: "nft"},
			{Name: "iptables", Lookup: "iptables"},
			{Name: "firewall-cmd", Lookup: "firewall-cmd"},
		},
		PrivilegeNeeded: PrivilegeRoot,
		HavePrivilege:   probeGeteuid() == 0,
		How: []string{
			"sudo ssg firewall status",
			"Run the ssg daemon as root (systemd unit with User=root) to let the dashboard manage rules",
			"Or grant just this binary: add a sudoers line — " + sudoersLine(),
		},
		InstallFix: installHint(),
	}
}

func nftAddrFamily(cidr string) string {
	p, err := netip.ParsePrefix(cidr)
	if err == nil && p.Addr().Is4() {
		return "ip"
	}
	return "ip6"
}

func (c *Controller) osDetectBackend() (Backend, error) {
	backend, _, err := c.detectBackend()
	return backend, err
}

func (c *Controller) detectBackend() (Backend, string, error) {
	if err := checkOS(); err != nil {
		return "", "", err
	}
	lp := c.lookPath()
	if p, err := lp("ufw"); err == nil {
		return BackendUFW, p, nil
	}
	if p, err := lp("nft"); err == nil {
		return BackendNFT, p, nil
	}
	return "", "", fmt.Errorf("%w - %s", ErrNoBackend, installHint())
}

func looksLikePermissionDenied(stderr string) bool {
	s := strings.ToLower(stderr)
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

func nftTableAbsent(stderr string) bool {
	return strings.Contains(strings.ToLower(stderr), "no such file or directory")
}

func nftAlreadyExists(stderr string) bool {
	return strings.Contains(strings.ToLower(stderr), "file exists")
}

func ufwRuleNotFound(stderr string) bool {
	return strings.Contains(strings.ToLower(stderr), "could not find rule")
}

func (c *Controller) exec(ctx context.Context, backend Backend, path, sub string, args []string) (Result, error) {
	res := Result{Backend: backend, Argv: append([]string{}, args...)}
	stdout, stderr, code, err := c.runner()(ctx, path, args...)
	res.Stdout, res.Stderr = stdout, stderr
	if err != nil {
		if looksLikePermissionDenied(err.Error()) {
			return res, fmt.Errorf("%w: %v - %s", ErrNeedsRoot, err, rootHint(sub))
		}
		return res, fmt.Errorf("firewall: could not launch %s: %w", backend, err)
	}
	if code != 0 {
		if looksLikePermissionDenied(stderr) {
			return res, fmt.Errorf("%w: %s - %s", ErrNeedsRoot, strings.TrimSpace(stderr), rootHint(sub))
		}
		return res, fmt.Errorf("%w: %s exited %d: %s", ErrBackendFailed, backend, code, strings.TrimSpace(stderr))
	}
	return res, nil
}

const ufwConfPath = "/etc/ufw/ufw.conf"

var ufwConfEnabledRe = lazyRe(`(?m)^\s*ENABLED\s*=\s*(\S+)`)

func (c *Controller) ufwStatusFallback(ctx context.Context, path string) (StatusResult, error) {
	conf, readErr := c.confReader()(ufwConfPath)
	if readErr != nil {
		return StatusResult{}, fmt.Errorf(
			"ufw status non-root fallback exhausted: %s unreadable: %w",
			ufwConfPath, readErr)
	}
	m := ufwConfEnabledRe().FindSubmatch(conf)
	if m == nil {
		return StatusResult{}, fmt.Errorf(
			"ufw status non-root fallback exhausted: %s has no ENABLED= line", ufwConfPath)
	}
	rawVal := strings.TrimSpace(string(m[1]))
	return StatusResult{
		Backend: BackendUFW,
		Enabled: strings.EqualFold(rawVal, "yes"),
		Summary: fmt.Sprintf(
			"read from %s (non-root fallback — `ufw status verbose` requires root): ENABLED=%s. "+
				"Run `sudo ssg firewall status` for the full live rule summary.", ufwConfPath, rawVal),
		FallbackSource: "ufw.conf",
	}, nil
}

func (c *Controller) osStatus(ctx context.Context) (StatusResult, error) {
	if err := checkOS(); err != nil {
		return StatusResult{}, err
	}
	backend, path, err := c.detectBackend()
	if err != nil {
		return StatusResult{}, err
	}
	switch backend {
	case BackendUFW:
		return c.osStatusUFW(ctx, backend, path)
	case BackendNFT:
		return c.osStatusNFT(ctx, backend, path)
	default:
		return StatusResult{}, fmt.Errorf("%w: unknown backend %q", ErrNoBackend, backend)
	}
}

func (c *Controller) osStatusUFW(ctx context.Context, backend Backend, path string) (StatusResult, error) {
	res, err := c.exec(ctx, backend, path, "status", []string{"status", "verbose"})
	if err != nil {
		if errors.Is(err, ErrNeedsRoot) {
			if fb, fbErr := c.ufwStatusFallback(ctx, path); fbErr == nil {
				return fb, nil
			}
		}
		return StatusResult{}, err
	}
	enabled := strings.Contains(strings.ToLower(res.Stdout), "status: active")
	return StatusResult{Backend: backend, Enabled: enabled, Summary: strings.TrimSpace(res.Stdout)}, nil
}

func (c *Controller) osStatusNFT(ctx context.Context, backend Backend, path string) (StatusResult, error) {
	res, err := c.exec(ctx, backend, path, "status", []string{"list", "table", "inet", "ssg"})
	if err != nil {
		if errors.Is(err, ErrBackendFailed) && nftTableAbsent(res.Stderr) {
			return StatusResult{Backend: backend, Enabled: false, Summary: "inet ssg table not present (never enabled)"}, nil
		}
		return StatusResult{}, err
	}
	enabled := strings.Contains(res.Stdout, "hook input")
	return StatusResult{Backend: backend, Enabled: enabled, Summary: strings.TrimSpace(res.Stdout)}, nil
}

func (c *Controller) osEnable(ctx context.Context) (Result, error) {
	if err := checkOS(); err != nil {
		return Result{}, err
	}
	backend, path, err := c.detectBackend()
	if err != nil {
		return Result{}, err
	}
	switch backend {
	case BackendUFW:
		return c.exec(ctx, backend, path, "enable --yes", []string{"--force", "enable"})
	case BackendNFT:
		return c.osEnableNFT(ctx, backend, path)
	default:
		return Result{}, fmt.Errorf("%w: unknown backend %q", ErrNoBackend, backend)
	}
}

func (c *Controller) osEnableNFT(ctx context.Context, backend Backend, path string) (Result, error) {
	if tableRes, err := c.exec(ctx, backend, path, "enable --yes", []string{"add", "table", "inet", "ssg"}); err != nil {
		if !(errors.Is(err, ErrBackendFailed) && nftAlreadyExists(tableRes.Stderr)) {
			return Result{}, err
		}
	}
	chainRes, err := c.exec(ctx, backend, path, "enable --yes", []string{
		"add", "chain", "inet", "ssg", "input",
		"{", "type", "filter", "hook", "input", "priority", "0", ";", "policy", "accept", ";", "}",
	})
	if err != nil {
		if errors.Is(err, ErrBackendFailed) && nftAlreadyExists(chainRes.Stderr) {
			return chainRes, nil
		}
		return Result{}, err
	}
	return chainRes, nil
}

var nftChainNameRe = lazyRe(`(?m)^\s*chain\s+(\S+)\s*\{`)

func nftTableIsOwnedBySSG(listing string) bool {
	matches := nftChainNameRe().FindAllStringSubmatch(listing, -1)
	if len(matches) != 1 || matches[0][1] != "input" {
		return false
	}
	return strings.Contains(listing, "hook input") && strings.Contains(listing, "type filter")
}

func (c *Controller) osDisable(ctx context.Context) (Result, error) {
	if err := checkOS(); err != nil {
		return Result{}, err
	}
	backend, path, err := c.detectBackend()
	if err != nil {
		return Result{}, err
	}
	switch backend {
	case BackendUFW:
		return c.exec(ctx, backend, path, "disable --yes", []string{"--force", "disable"})
	case BackendNFT:
		guardRes, err := c.exec(ctx, backend, path, "disable --yes", []string{"list", "table", "inet", "ssg"})
		if err != nil {
			if errors.Is(err, ErrBackendFailed) && nftTableAbsent(guardRes.Stderr) {
				return Result{Backend: backend, Argv: []string{}}, nil
			}
			return Result{}, err
		}
		if !nftTableIsOwnedBySSG(guardRes.Stdout) {
			return Result{}, fmt.Errorf("%w: inet ssg table exists but its contents don't match what ssg creates (foreign table collision) — refusing to delete it; inspect with `nft list table inet ssg` and remove the collision manually before retrying", ErrBackendFailed)
		}
		return c.exec(ctx, backend, path, "disable --yes", []string{"delete", "table", "inet", "ssg"})
	default:
		return Result{}, fmt.Errorf("%w: unknown backend %q", ErrNoBackend, backend)
	}
}

func ufwPortSpec(r Rule) string {
	return strconv.Itoa(r.Port) + "/" + string(r.Proto)
}

func ufwRuleArgs(verb string, r Rule) []string {
	var args []string
	if r.From != "" {
		args = []string{verb, "from", canonicalCIDR(r.From), "to", "any", "port", strconv.Itoa(r.Port), "proto", string(r.Proto)}
	} else {
		args = []string{verb, ufwPortSpec(r)}
	}
	if r.Comment != "" {
		args = append(args, "comment", r.Comment)
	}
	return args
}

func (c *Controller) applyUFWRule(ctx context.Context, path, verb string, r Rule) (Result, error) {
	return c.exec(ctx, BackendUFW, path, verb+" ...", ufwRuleArgs(verb, r))
}

func nftVerdict(d Decision) string {
	if d == DecisionDeny {
		return "drop"
	}
	return "accept"
}

func nftRuleArgs(r Rule, d Decision) []string {
	args := []string{"add", "rule", "inet", "ssg", "input"}
	if r.From != "" {
		args = append(args, nftAddrFamily(r.From), "saddr", canonicalCIDR(r.From))
	}
	args = append(args, string(r.Proto), "dport", strconv.Itoa(r.Port), nftVerdict(d))
	if r.Comment != "" {
		args = append(args, "comment", `"`+r.Comment+`"`)
	}
	return args
}

func (c *Controller) applyNFTRule(ctx context.Context, path string, r Rule, d Decision) (Result, error) {
	return c.exec(ctx, BackendNFT, path, string(d)+" ...", nftRuleArgs(r, d))
}

func (c *Controller) osApply(ctx context.Context, r Rule, d Decision) (Result, error) {
	return c.applyDecision(ctx, r, d)
}

func (c *Controller) applyDecision(ctx context.Context, r Rule, d Decision) (Result, error) {
	if err := checkOS(); err != nil {
		return Result{}, err
	}
	if err := r.Validate(); err != nil {
		return Result{}, err
	}
	backend, path, err := c.detectBackend()
	if err != nil {
		return Result{}, err
	}
	switch backend {
	case BackendUFW:
		verb := "allow"
		if d == DecisionDeny {
			verb = "deny"
		}
		return c.applyUFWRule(ctx, path, verb, r)
	case BackendNFT:
		return c.applyNFTRule(ctx, path, r, d)
	default:
		return Result{}, fmt.Errorf("%w: unknown backend %q", ErrNoBackend, backend)
	}
}

func (c *Controller) osDelete(ctx context.Context, r Rule) (Result, error) {
	if err := checkOS(); err != nil {
		return Result{}, err
	}
	if err := r.Validate(); err != nil {
		return Result{}, err
	}
	backend, path, err := c.detectBackend()
	if err != nil {
		return Result{}, err
	}
	switch backend {
	case BackendUFW:
		return c.osDeleteUFW(ctx, backend, path, r)
	case BackendNFT:
		return c.deleteNFTRule(ctx, path, r)
	default:
		return Result{}, fmt.Errorf("%w: unknown backend %q", ErrNoBackend, backend)
	}
}

func (c *Controller) osDeleteUFW(ctx context.Context, backend Backend, path string, r Rule) (Result, error) {
	var lastErr error
	for _, verb := range []string{"allow", "deny"} {
		args := append([]string{"--force", "delete"}, ufwRuleArgs(verb, r)...)
		res, err := c.exec(ctx, backend, path, "delete "+verb+" ...", args)
		if err == nil {
			return res, nil
		}
		if errors.Is(err, ErrNeedsRoot) {
			return Result{}, err
		}
		if errors.Is(err, ErrBackendFailed) && ufwRuleNotFound(res.Stderr) {
			lastErr = err
			continue
		}
		return Result{}, err
	}
	return Result{}, fmt.Errorf("%w: ufw rejected the delete for both allow and deny specs (last error: %v)", ErrRuleNotFound, lastErr)
}

var nftHandleLineRe = lazyRe(`#\s*handle\s+(\d+)\s*$`)

func containsTokenSeq(fields, seq []string) bool {
	if len(seq) == 0 || len(fields) < len(seq) {
		return false
	}
	for i := 0; i+len(seq) <= len(fields); i++ {
		match := true
		for j := range seq {
			if fields[i+j] != seq[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func nftRuleLineHandle(line string, seq, fromSeq []string, commentTok string) (string, bool) {
	fields := strings.Fields(line)
	if !containsTokenSeq(fields, seq) {
		return "", false
	}
	if fromSeq != nil && !containsTokenSeq(fields, fromSeq) {
		return "", false
	}
	if commentTok != "" && !strings.Contains(line, commentTok) {
		return "", false
	}
	m := nftHandleLineRe().FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return "", false
	}
	return m[1], true
}

func (c *Controller) deleteNFTRule(ctx context.Context, path string, r Rule) (Result, error) {
	listRes, err := c.exec(ctx, BackendNFT, path, "delete ...", []string{"-a", "list", "chain", "inet", "ssg", "input"})
	if err != nil {
		return Result{}, err
	}
	seq := []string{string(r.Proto), "dport", strconv.Itoa(r.Port)}
	var fromSeq []string
	if r.From != "" {
		fromSeq = []string{nftAddrFamily(r.From), "saddr", canonicalCIDR(r.From)}
	}
	var commentTok string
	if r.Comment != "" {
		commentTok = `comment "` + r.Comment + `"`
	}
	for _, line := range strings.Split(listRes.Stdout, "\n") {
		handle, ok := nftRuleLineHandle(line, seq, fromSeq, commentTok)
		if !ok {
			continue
		}
		return c.exec(ctx, BackendNFT, path, "delete ...", []string{"delete", "rule", "inet", "ssg", "input", "handle", handle})
	}
	return Result{}, fmt.Errorf("%w: no rule in inet ssg input matches port=%d proto=%s from=%q comment=%q", ErrRuleNotFound, r.Port, r.Proto, r.From, r.Comment)
}
