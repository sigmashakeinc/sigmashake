package firewall

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
)

const (
	PrivilegeRoot          = "root"
	PrivilegeAdministrator = "administrator"
	PrivilegeNone          = "none"
)

const (
	probeRolePrimary   = "primary"
	probeRoleAvailable = "available"
)

const (
	ManagedRulesListed         = "listed"
	ManagedRulesNeedsPrivilege = "needs-privilege"
	ManagedRulesUnavailable    = "unavailable"
)

const (
	PrereqBackendBinary  = "backend-binary-present"
	PrereqPrivilege      = "privilege"
	PrereqServiceEnabled = "service-enabled"
	PrereqRuleLedger     = "rule-ledger"
)

type ProbeBinary struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Role string `json:"role"`
}

type ProbePrivilege struct {
	Required string   `json:"required"`
	Have     bool     `json:"have"`
	How      []string `json:"how"`
}

type ProbePrereq struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Fix    string `json:"fix"`
}

type ProbeResult struct {
	OS                string         `json:"os"`
	Detected          []ProbeBinary  `json:"detected"`
	Privilege         ProbePrivilege `json:"privilege"`
	Prerequisites     []ProbePrereq  `json:"prerequisites"`
	ManagedRules      []LedgerRule   `json:"managed_rules"`
	ManagedRulesState string         `json:"managed_rules_state"`

	Status          StatusResult `json:"-"`
	StatusErr       error        `json:"-"`
	DetectedBackend Backend      `json:"-"`
}

type probeCandidate struct {
	Name   string
	Lookup string
}

type probePlatform struct {
	Candidates      []probeCandidate
	PrivilegeNeeded string
	HavePrivilege   bool
	How             []string
	InstallFix      string
}

var (
	probeGeteuid    = os.Geteuid
	probeExecutable = os.Executable
)

func probeUserName() string {
	for _, k := range []string{"SUDO_USER", "USER", "LOGNAME", "USERNAME"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return "<your-user>"
}

func sudoersLine() string {
	exe, err := probeExecutable()
	if err != nil || strings.TrimSpace(exe) == "" {
		exe = "/usr/local/bin/ssg"
	}
	return probeUserName() + " ALL=(root) NOPASSWD: " + exe + " firewall *"
}

func probePrimaryNames(b Backend) []string {
	switch b {
	case BackendUFW:
		return []string{"ufw"}
	case BackendNFT:
		return []string{"nft"}
	case BackendNetsh:
		return []string{"netsh"}
	case BackendDarwinFW:
		return []string{"pfctl", "socketfilterfw"}
	default:
		return nil
	}
}

func probeContains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func probeFirstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		r := []rune(line)
		if len(r) > 200 {
			return string(r[:200]) + "…"
		}
		return line
	}
	return ""
}

func probeFirstHow(how []string) string {
	if len(how) == 0 {
		return ""
	}
	return how[0]
}

func probeHowOrEmpty(how []string) []string {
	if how == nil {
		return []string{}
	}
	return how
}

func (c *Controller) Probe(ctx context.Context) ProbeResult {
	plat := c.osProbePlatform()

	p := ProbeResult{
		OS:            runtime.GOOS,
		Detected:      []ProbeBinary{},
		Prerequisites: []ProbePrereq{},
		ManagedRules:  []LedgerRule{},
		Privilege: ProbePrivilege{
			Required: plat.PrivilegeNeeded,
			Have:     plat.HavePrivilege,
			How:      probeHowOrEmpty(plat.How),
		},
	}

	backend, backendErr := c.osDetectBackend()
	if backendErr == nil {
		p.DetectedBackend = backend
	}
	primary := probePrimaryNames(p.DetectedBackend)

	lp := c.lookPath()
	var primaryPaths []string
	for _, cand := range plat.Candidates {
		path, err := lp(cand.Lookup)
		if err != nil {
			continue
		}
		role := probeRoleAvailable
		if probeContains(primary, cand.Name) {
			role = probeRolePrimary
			primaryPaths = append(primaryPaths, cand.Name+" ("+path+")")
		}
		p.Detected = append(p.Detected, ProbeBinary{Name: cand.Name, Path: path, Role: role})
	}

	p.Status, p.StatusErr = c.Status(ctx)

	p.Prerequisites = append(p.Prerequisites,
		probeBackendPrereq(backendErr, primaryPaths, plat.InstallFix),
		probePrivilegePrereq(p.Privilege),
		probeServicePrereq(p, plat),
	)

	rows, ledgerErr := ledgerRead()
	state, ledgerPrereq := probeLedgerPrereq(rows, ledgerErr)
	if ledgerErr == nil {
		p.ManagedRules = rows
	}
	p.ManagedRulesState = state
	p.Prerequisites = append(p.Prerequisites, ledgerPrereq)

	return p
}

func probeBackendPrereq(backendErr error, primaryPaths []string, installFix string) ProbePrereq {
	pre := ProbePrereq{ID: PrereqBackendBinary, Label: "a supported firewall backend is installed"}
	if backendErr != nil {
		pre.Detail = backendErr.Error()
		pre.Fix = installFix
		return pre
	}
	pre.OK = true
	pre.Detail = "ssg would drive " + strings.Join(primaryPaths, " and ")
	return pre
}

func probePrivilegePrereq(priv ProbePrivilege) ProbePrereq {
	pre := ProbePrereq{ID: PrereqPrivilege, Label: "ssg can change firewall state on this host"}
	switch {
	case priv.Required == PrivilegeNone:
		pre.OK = true
		pre.Detail = "this platform has no ssg-managed firewall, so no privilege is required"
	case priv.Have:
		pre.OK = true
		pre.Detail = "ssg is running with " + priv.Required + " privileges"
	default:
		pre.Detail = "ssg is running unprivileged, so the firewall is read-only from here (" + priv.Required + " is required to change it)"
		pre.Fix = probeFirstHow(priv.How)
	}
	return pre
}

func probeServicePrereq(p ProbeResult, plat probePlatform) ProbePrereq {
	pre := ProbePrereq{ID: PrereqServiceEnabled, Label: "the firewall backend is enabled"}
	switch {
	case p.StatusErr == nil:
		pre.OK = p.Status.Enabled
		if detail := probeFirstLine(p.Status.Summary); detail != "" {
			pre.Detail = detail
		} else if p.Status.Enabled {
			pre.Detail = string(p.Status.Backend) + " reports the firewall is enabled"
		} else {
			pre.Detail = string(p.Status.Backend) + " reports the firewall is not enabled"
		}
		if !pre.OK {
			pre.Fix = "turn it on from the dashboard Firewall panel, or run: sudo ssg firewall enable --yes"
		}
	case errors.Is(p.StatusErr, ErrNeedsRoot), errors.Is(p.StatusErr, ErrNeedsElevation):
		pre.Detail = "not determinable without privilege"
		pre.Fix = probeFirstHow(p.Privilege.How)
	case errors.Is(p.StatusErr, ErrNoBackend), errors.Is(p.StatusErr, ErrUnsupportedOS):
		pre.Detail = p.StatusErr.Error()
		pre.Fix = plat.InstallFix
	default:
		pre.Detail = p.StatusErr.Error()
		pre.Fix = "resolve the backend error above, then re-open this page"
	}
	return pre
}

func probeLedgerPrereq(rows []LedgerRule, err error) (string, ProbePrereq) {
	pre := ProbePrereq{ID: PrereqRuleLedger, Label: "ssg-managed firewall rules are listable without privilege"}
	switch {
	case err == nil:
		pre.OK = true
		pre.Detail = fmt.Sprintf("%d ssg-managed rule(s) recorded in %s", len(rows), ledgerPathFn())
		return ManagedRulesListed, pre
	case errors.Is(err, fs.ErrPermission):
		pre.Detail = "the ssg rule ledger at " + ledgerPathFn() + " is not readable by this process"
		pre.Fix = "read it as its owner, or re-run ssg as the user that owns ~/.sigmashake"
		return ManagedRulesNeedsPrivilege, pre
	case errors.Is(err, fs.ErrNotExist):
		pre.Detail = "no ssg rule ledger yet at " + ledgerPathFn() + " — no firewall rule has been applied through ssg on this host"
		pre.Fix = "apply a rule from the dashboard Firewall panel, or run: ssg firewall allow --port 8080 --proto tcp"
		return ManagedRulesUnavailable, pre
	default:
		pre.Detail = err.Error()
		pre.Fix = "inspect (or move aside) " + ledgerPathFn() + " — ssg never overwrites a ledger it cannot parse"
		return ManagedRulesUnavailable, pre
	}
}
