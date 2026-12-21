package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
)

const bridgeHeader = "X-SSG-Bridge"

const roleBridge = "bridge"

const bridgeDecidePattern = "POST /api/decide/{id}"

const bridgeActorMax = 48

var bridgeApproversFn = func(r *Router, platform string) []string {
	switch platform {
	case "discord":
		return readDiscordApprovalsConfig(evalModeDashboardConfigPath()).approvers
	case "slack":
		return notifReadFileState(evalModeDashboardConfigPath()).slackAppr
	case "chatbridge:discord":
		return r.chatbridgeApprovers(true)
	case "chatbridge:slack":
		return r.chatbridgeApprovers(false)
	}
	return nil
}

func (r *Router) chatbridgeApprovers(discord bool) []string {
	if r.chatbridge == nil {
		return nil
	}
	cfg := r.chatbridge.view().cfg
	if discord {
		return cfg.AllowedUsers.Discord
	}
	return cfg.AllowedUsers.Slack
}

type bridgeIdentity struct {
	actor    string
	platform string
	user     string
}

func parseBridgeActor(raw string) (bridgeIdentity, bool) {
	actor := approvalsSanitizeDecidedBy(raw)
	if actor == "" || actor != raw {
		return bridgeIdentity{}, false
	}
	platform, user := "", ""
	for _, p := range []string{"chatbridge:discord", "chatbridge:slack", "discord", "slack"} {
		if strings.HasPrefix(actor, p+":") {
			platform, user = p, actor[len(p)+1:]
			break
		}
	}
	if platform == "" || user == "" || len(user) > bridgeActorMax || strings.ContainsAny(user, " \t,:") {
		return bridgeIdentity{}, false
	}
	return bridgeIdentity{actor: actor, platform: platform, user: user}, true
}

func bridgeApproverAllowed(list []string, user string) bool {
	for _, a := range list {
		if a == user {
			return true
		}
	}
	return false
}

func (r *Router) bridgeAudit(req *http.Request, actor, role, pattern string, class routeClass, decision string) {
	if r.rbacAudit == nil {
		return
	}
	r.rbacAudit(rbacDecision{
		TS:          r.now().UnixMilli(),
		PrincipalID: actor,
		Role:        role,
		Method:      req.Method,
		Pattern:     pattern,
		Class:       class,
		Decision:    decision,
		Remote:      req.RemoteAddr,
	})
}

const bridgeNeedsInputPattern = "CHAT chatbridge/needs-input"

const bridgeUnknownActionPattern = "CHAT chatbridge/unknown"

var bridgeAccessPatterns = map[string]string{
	chatbridge.AccessActionNeedsInput:  bridgeNeedsInputPattern,
	chatbridge.AccessActionThreadInput: "CHAT chatbridge/thread-input",
	chatbridge.AccessActionThreadKey:   "CHAT chatbridge/thread-key",
	chatbridge.AccessActionThreadStop:  "CHAT chatbridge/thread-stop",
}

func bridgeAccessPattern(action string) string {
	if p, ok := bridgeAccessPatterns[action]; ok {
		return p
	}
	return bridgeUnknownActionPattern
}

func (r *Router) chatbridgeAccessAudit(rec chatbridge.AccessRecord) {
	if r.rbacAudit == nil {
		return
	}
	actor := "bridge:invalid"
	if id, ok := parseBridgeActor("chatbridge:" + rec.Provider + ":" + rec.UserID); ok {
		actor = id.actor
	}
	decision := rbacDeny
	if rec.Allowed {
		decision = rbacAllow
	}
	pattern := bridgeAccessPattern(rec.Action)
	if rec.Allowed && rec.Reason == chatbridge.AccessReasonPartial {
		pattern += "-partial"
	}
	r.rbacAudit(rbacDecision{
		TS:          r.now().UnixMilli(),
		PrincipalID: actor,
		Role:        roleBridge,
		Method:      "CHAT",
		Pattern:     pattern,
		Class:       classExec,
		Decision:    decision,
		Remote:      rec.Provider,
	})
}

type bridgeCtxKey struct{}

func bridgeFromContext(req *http.Request) (bridgeIdentity, bool) {
	id, ok := req.Context().Value(bridgeCtxKey{}).(bridgeIdentity)
	return id, ok
}

func (r *Router) bridgeGate(w http.ResponseWriter, req *http.Request, auth authResult, public bool) (_ *http.Request, bridged, ok bool) {
	if public || req.Header.Get(bridgeHeader) == "" {
		return req, false, true
	}
	id, ok := r.bridgeCheck(w, req, auth, r.routePattern(req))
	if !ok {
		noteTerminalWSReason(req, "bridge_denied")
		return req, true, false
	}
	return req.WithContext(context.WithValue(req.Context(), bridgeCtxKey{}, id)), true, true
}

func (r *Router) bridgeCheck(w http.ResponseWriter, req *http.Request, auth authResult, pattern string) (bridgeIdentity, bool) {
	id, valid := parseBridgeActor(req.Header.Get(bridgeHeader))
	audited := "bridge:invalid"
	if valid {
		audited = id.actor
	}
	refuse := func(principalID, role, reason string) (bridgeIdentity, bool) {
		r.bridgeAudit(req, principalID, role, pattern, requiredClass(pattern), rbacDeny)
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "bridge_denied", "reason": reason})
		return bridgeIdentity{}, false
	}
	if auth.plugin.ID != "" || auth.principal.Source != principalSourceOwner {
		pid, role := bridgeInvalidPrincipal(auth)
		return refuse(pid, role, "not_owner")
	}
	if !valid {
		return refuse(audited, roleBridge, "bad_actor")
	}
	if pattern != bridgeDecidePattern || requiredClass(pattern) != classApprove {
		return refuse(audited, roleBridge, "class")
	}
	if !bridgeApproverAllowed(bridgeApproversFn(r, id.platform), id.user) {
		return refuse(audited, roleBridge, "not_approver")
	}
	return id, true
}

const bridgeInvalidPrefix = "bridge:invalid:"

func bridgeInvalidPrincipal(auth authResult) (id, role string) {
	id, role = auth.principal.ID, auth.principal.Role
	if auth.plugin.ID != "" {
		if id == "" {
			id = "plugin:" + auth.plugin.ID
		}
		if role == "" {
			role = auth.plugin.Role
		}
	}
	if id == "" {
		id = "unknown"
	}
	if role == "" {
		role = "unknown"
	}
	return bridgeInvalidPrefix + id, role
}

func (r *Router) bridgeFromRequest(w http.ResponseWriter, req *http.Request, pattern string) (id bridgeIdentity, marked, ok bool) {
	if req.Header.Get(bridgeHeader) == "" {
		return bridgeIdentity{}, false, false
	}
	id, found := bridgeFromContext(req)
	if !found || pattern != bridgeDecidePattern {
		actor, role := "bridge:ungated", roleBridge
		if p, ok := principalFromContext(req.Context()); ok {
			actor, role = bridgeInvalidPrincipal(authResult{principal: p})
		}
		r.bridgeAudit(req, actor, role, pattern, requiredClass(pattern), rbacDeny)
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "bridge_denied", "reason": "no_gate"})
		return bridgeIdentity{}, true, false
	}
	return id, true, true
}

func (r *Router) bridgeAllow(req *http.Request, id bridgeIdentity, pattern string) {
	r.bridgeAudit(req, id.actor, roleBridge, pattern, classApprove, rbacAllow)
}

func (r *Router) bridgeDenyUnknown(req *http.Request, id bridgeIdentity, pattern string) {
	r.bridgeAudit(req, id.actor, roleBridge, pattern, classApprove, rbacDeny)
}
