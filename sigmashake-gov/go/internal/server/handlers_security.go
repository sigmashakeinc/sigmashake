package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/firewall"
	"github.com/sigmashakeinc/ssg-go/internal/sandboxcfg"
)

func (r *Router) registerSecurity() {
	r.mux.HandleFunc("GET /api/json/security/firewall", r.handleSecurityFirewallStatus)
	r.mux.HandleFunc("POST /api/json/security/firewall/enable", r.handleSecurityFirewallEnable)
	r.mux.HandleFunc("POST /api/json/security/firewall/disable", r.handleSecurityFirewallDisable)
	r.mux.HandleFunc("POST /api/json/security/firewall/rules", r.handleSecurityFirewallRuleAdd)
	r.mux.HandleFunc("DELETE /api/json/security/firewall/rules", r.handleSecurityFirewallRuleDelete)
	r.mux.HandleFunc("GET /api/json/security/sandbox", r.handleSecuritySandbox)
	r.mux.HandleFunc("POST /api/json/security/sandbox/apply", r.handleSecuritySandboxApply)
	r.warmFirewallStatusOutsideTests()
}

const firewallStatusMemo = 3 * time.Second

const firewallStatusStaleMax = 10 * time.Second

const firewallProbeTimeout = 10 * time.Second

var firewallStatusCoalescers sync.Map

func newFirewallStatusCoalescer() *factoryChecksCoalescer {
	return &factoryChecksCoalescer{window: firewallStatusMemo}
}

func (r *Router) firewallStatusCoalescer() *factoryChecksCoalescer {
	v, _ := firewallStatusCoalescers.LoadOrStore(r, newFirewallStatusCoalescer())
	return v.(*factoryChecksCoalescer)
}

func (r *Router) firewallStatusDrop() {
	firewallStatusCoalescers.Store(r, newFirewallStatusCoalescer())
}

var firewallProbe = func(ctx context.Context) firewall.ProbeResult {
	return firewallControllerFactory().Probe(ctx)
}

func (r *Router) computeFirewallStatus() map[string]any {
	ctx, cancel := context.WithTimeout(r.tokenomicsCtx(), firewallProbeTimeout)
	defer cancel()
	probe := firewallProbe(ctx)
	status, backend, enabled, summary := firewallPosture(probe)
	return map[string]any{
		"ok":       true,
		"status":   status,
		"backend":  backend,
		"enabled":  enabled,
		"summary":  summary,
		"probe":    probe,
		"commands": firewall.SuggestedCommands(runtime.GOOS, backend),
		"applied":  false,
		"note":     firewall.CommandNote,
	}
}

func (r *Router) firewallWarm(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	r.firewallStatusCoalescer().doStale(r.computeFirewallStatus, firewallStatusStaleMax)
}

func (r *Router) warmFirewallStatusOutsideTests() {
	if testing.Testing() {
		return
	}
	r.tokenomicsGo(r.firewallWarm)
}

func (r *Router) firewallStatusRefresh() {
	r.firewallStatusDrop()
	r.warmFirewallStatusOutsideTests()
}

func (r *Router) securityAuditFirewall(action string, ok bool, detail map[string]any) {
	if r.db == nil {
		return
	}
	zero := int64(0)
	source := "daemon"
	decision := "allow"
	if !ok {
		decision = "block"
	}
	payload := map[string]any{"action": action, "ok": ok}
	for k, v := range detail {
		payload[k] = v
	}
	inputJSON, err := json.Marshal(payload)
	if err != nil {
		return
	}
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           "__security_firewall",
		Input:          string(inputJSON),
		Decision:       decision,
		Timestamp:      time.Now().Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
	}
	_ = r.db.LogAudit(context.Background(), entry)
}

func (r *Router) handleSecurityFirewallStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.firewallStatusCoalescer().doStale(r.computeFirewallStatus, firewallStatusStaleMax))
}

func (r *Router) handleSecurityFirewallEnable(w http.ResponseWriter, req *http.Request) {
	if !firewallRequireConfirm(w, req) {
		r.securityAuditFirewall("enable", false, map[string]any{"reason": "missing confirm"})
		return
	}
	r.securityAuditFirewall("enable", true, map[string]any{"applied": false})
	r.firewallStatusRefresh()
	firewallWriteSuggested(w, "enable", firewall.Rule{})
}

func (r *Router) handleSecurityFirewallDisable(w http.ResponseWriter, req *http.Request) {
	if !firewallRequireConfirm(w, req) {
		r.securityAuditFirewall("disable", false, map[string]any{"reason": "missing confirm"})
		return
	}
	r.securityAuditFirewall("disable", true, map[string]any{"applied": false})
	r.firewallStatusRefresh()
	firewallWriteSuggested(w, "disable", firewall.Rule{})
}

func (r *Router) handleSecurityFirewallRuleAdd(w http.ResponseWriter, req *http.Request) {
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

	r.securityAuditFirewall("rule_add", true, map[string]any{"decision": decision, "port": rule.Port, "proto": string(rule.Proto), "applied": false})
	r.firewallStatusRefresh()
	firewallWriteSuggested(w, decision, rule)
}

func (r *Router) handleSecurityFirewallRuleDelete(w http.ResponseWriter, req *http.Request) {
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
	res, err := firewallControllerFactory().Delete(req.Context(), rule)
	r.firewallStatusRefresh()
	if err != nil {
		r.securityAuditFirewall("rule_delete", false, map[string]any{"error": err.Error(), "port": rule.Port, "proto": string(rule.Proto)})
		firewallWriteErr(w, err)
		return
	}
	r.securityAuditFirewall("rule_delete", true, map[string]any{"port": rule.Port, "proto": string(rule.Proto), "backend": string(res.Backend)})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"backend": res.Backend,
		"argv":    res.Argv,
	})
}

var (
	securitySandboxHomeDirFunc  = os.UserHomeDir
	securitySandboxCwdFunc      = os.Getwd
	securitySandboxLookPathFunc = sandboxcfg.LookPathFunc
)

func (r *Router) handleSecuritySandbox(w http.ResponseWriter, _ *http.Request) {
	sandboxcfg.HomeDirFunc = securitySandboxHomeDirFunc
	sandboxcfg.CwdFunc = securitySandboxCwdFunc
	sandboxcfg.LookPathFunc = securitySandboxLookPathFunc

	master, providers := sandboxcfg.Report()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"master":    master,
		"providers": providers,
	})
}

type securitySandboxApplyReq struct {
	Enabled *bool `json:"enabled"`
}

func (r *Router) handleSecuritySandboxApply(w http.ResponseWriter, req *http.Request) {
	var body securitySandboxApplyReq
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, firewallMaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": `invalid JSON body: expected {"enabled": true|false}`,
		})
		return
	}

	sandboxcfg.HomeDirFunc = securitySandboxHomeDirFunc
	sandboxcfg.CwdFunc = securitySandboxCwdFunc
	sandboxcfg.LookPathFunc = securitySandboxLookPathFunc

	master, results := sandboxcfg.Apply(*body.Enabled)
	r.securityAuditFirewall("sandbox_apply", true, map[string]any{"enabled": *body.Enabled})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"master":  master,
		"results": results,
	})
}
