package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"runtime"

	"github.com/sigmashakeinc/ssg-go/internal/firewall"
)

const firewallMaxBodyBytes = 4 << 10

var firewallControllerFactory = firewall.New

func (r *Router) registerFirewall() {
	r.mux.HandleFunc("GET /api/json/firewall/status", r.handleFirewallStatus)
	r.mux.HandleFunc("POST /api/json/firewall/enable", r.handleFirewallEnable)
	r.mux.HandleFunc("POST /api/json/firewall/disable", r.handleFirewallDisable)
	r.mux.HandleFunc("POST /api/json/firewall/rule", r.handleFirewallRule)
	r.mux.HandleFunc("POST /api/json/firewall/rule/delete", r.handleFirewallRuleDelete)
}

func firewallErrStatus(err error) int {
	switch {
	case errors.Is(err, firewall.ErrUnsupportedOS):
		return http.StatusNotImplemented
	case errors.Is(err, firewall.ErrNoBackend):
		return http.StatusFailedDependency
	case errors.Is(err, firewall.ErrNeedsRoot), errors.Is(err, firewall.ErrNeedsElevation):
		return http.StatusForbidden
	case errors.Is(err, firewall.ErrInvalidRule):
		return http.StatusBadRequest
	case errors.Is(err, firewall.ErrRuleNotFound):
		return http.StatusNotFound
	case errors.Is(err, firewall.ErrBackendFailed):
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

func firewallWriteErr(w http.ResponseWriter, err error) {
	writeJSON(w, firewallErrStatus(err), map[string]any{
		"ok":    false,
		"error": err.Error(),
	})
}

const (
	firewallPostureReady          = "ready"
	firewallPostureNeedsPrivilege = "needs-privilege"
	firewallPostureNoBackend      = "no-backend"
	firewallPostureUnsupportedOS  = "unsupported-os"
	firewallPostureError          = "error"
)

func firewallPosture(p firewall.ProbeResult) (status string, backend firewall.Backend, enabled any, summary string) {
	backend = p.DetectedBackend
	switch {
	case p.StatusErr == nil:
		if p.Status.Backend != "" {
			backend = p.Status.Backend
		}
		if p.Status.Enabled {
			return firewallPostureReady, backend, true, string(backend) + " is enabled and filtering inbound traffic on this host."
		}
		return firewallPostureReady, backend, false, string(backend) + " is installed but the firewall is not enabled."
	case errors.Is(p.StatusErr, firewall.ErrNeedsRoot), errors.Is(p.StatusErr, firewall.ErrNeedsElevation):
		return firewallPostureNeedsPrivilege, backend, nil,
			firewallBackendLabel(backend) + " is installed, but ssg is running without " + p.Privilege.Required +
				" privileges, so the live firewall state cannot be read. The host is not necessarily unprotected — see probe.privilege.how for how to grant access."
	case errors.Is(p.StatusErr, firewall.ErrNoBackend):
		return firewallPostureNoBackend, "", nil,
			"no supported firewall backend was found on this host — " + p.StatusErr.Error()
	case errors.Is(p.StatusErr, firewall.ErrUnsupportedOS):
		return firewallPostureUnsupportedOS, "", nil,
			"ssg does not manage the firewall on " + p.OS + "; use the platform's own tooling."
	default:
		return firewallPostureError, backend, nil, p.StatusErr.Error()
	}
}

func firewallBackendLabel(b firewall.Backend) string {
	if b == "" {
		return "a firewall backend"
	}
	return string(b)
}

func (r *Router) handleFirewallStatus(w http.ResponseWriter, req *http.Request) {
	probe := firewallControllerFactory().Probe(req.Context())
	status, backend, enabled, summary := firewallPosture(probe)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"status":   status,
		"backend":  backend,
		"enabled":  enabled,
		"summary":  summary,
		"probe":    probe,
		"commands": firewall.SuggestedCommands(runtime.GOOS, backend),
		"applied":  false,
		"note":     firewall.CommandNote,
	})
}

func firewallWriteSuggested(w http.ResponseWriter, verb string, rule firewall.Rule) {
	cmd, err := firewall.FormatHostCommand(runtime.GOOS, "", verb, rule)
	if err != nil {
		firewallWriteErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"applied": false,
		"command": cmd,
		"note":    firewall.CommandNote,
	})
}

func (r *Router) handleFirewallEnable(w http.ResponseWriter, req *http.Request) {
	if !firewallRequireConfirm(w, req) {
		return
	}
	firewallWriteSuggested(w, "enable", firewall.Rule{})
}

type firewallConfirmReq struct {
	Confirm bool `json:"confirm"`
}

func firewallRequireConfirm(w http.ResponseWriter, req *http.Request) bool {
	var body firewallConfirmReq
	if req.Body != nil {
		dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, firewallMaxBodyBytes))
		_ = dec.Decode(&body)
	}
	if !body.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": "this change is destructive — retry the request with a JSON body of {\"confirm\":true}",
		})
		return false
	}
	return true
}

func (r *Router) handleFirewallDisable(w http.ResponseWriter, req *http.Request) {
	if !firewallRequireConfirm(w, req) {
		return
	}
	firewallWriteSuggested(w, "disable", firewall.Rule{})
}

type firewallRuleReq struct {
	Port     int    `json:"port"`
	Proto    string `json:"proto"`
	From     string `json:"from"`
	Comment  string `json:"comment"`
	Decision string `json:"decision"`
	Confirm  bool   `json:"confirm"`
}

func (b firewallRuleReq) toRule() firewall.Rule {
	return firewall.Rule{
		Port:    b.Port,
		Proto:   firewall.Proto(b.Proto),
		From:    b.From,
		Comment: b.Comment,
	}
}

func decodeFirewallRuleReq(w http.ResponseWriter, req *http.Request) (firewallRuleReq, bool) {
	var body firewallRuleReq
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, firewallMaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body: " + err.Error()})
		return firewallRuleReq{}, false
	}
	if dec.More() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body: unexpected data after the rule object"})
		return firewallRuleReq{}, false
	}
	return body, true
}

func (r *Router) handleFirewallRule(w http.ResponseWriter, req *http.Request) {
	body, ok := decodeFirewallRuleReq(w, req)
	if !ok {
		return
	}
	decision := body.Decision
	if decision != "allow" && decision != "deny" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": `decision is required and must be exactly "allow" or "deny"`})
		return
	}
	if decision == "deny" && !body.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": "a deny rule is destructive — retry the request with confirm:true",
		})
		return
	}

	rule := body.toRule()
	if err := rule.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	firewallWriteSuggested(w, decision, rule)
}

func (r *Router) handleFirewallRuleDelete(w http.ResponseWriter, req *http.Request) {
	body, ok := decodeFirewallRuleReq(w, req)
	if !ok {
		return
	}
	if !body.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": "deleting a firewall rule is destructive — retry the request with confirm:true",
		})
		return
	}
	rule := body.toRule()
	if err := rule.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	firewallWriteSuggested(w, "delete", rule)
}
