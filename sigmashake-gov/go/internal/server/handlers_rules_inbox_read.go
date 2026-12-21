package server

import (
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/ruleinbox"
)

func (r *Router) handleRulesInboxRead(w http.ResponseWriter, req *http.Request) {
	r.serveRuleInboxReadFlag(w, req, true)
}

func (r *Router) handleRulesInboxUnread(w http.ResponseWriter, req *http.Request) {
	r.serveRuleInboxReadFlag(w, req, false)
}

func (r *Router) serveRuleInboxReadFlag(w http.ResponseWriter, req *http.Request, read bool) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	res, err := ruleinbox.SetRead(r.ruleInboxConfig(), req.PathValue("id"), read)
	if err != nil {
		ruleInboxFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "id": res.ID, "read": res.Read, "unread": res.Unread,
	})
}

func (r *Router) handleRulesInboxBatchRead(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := readJSONBody(req, &body); err != nil {
		e := &ruleinbox.Error{Code: ruleinbox.CodeBadBody, Msg: "the body must be a JSON object"}
		writeJSON(w, ruleInboxBatchStatus(e.Code), map[string]any{"ok": false, "code": e.Code, "error": e.Msg})
		return
	}
	res, err := ruleinbox.BatchRead(r.ruleInboxConfig(), body.IDs)
	if err != nil {
		e := ruleInboxBatchCode(err)
		writeJSON(w, ruleInboxBatchStatus(e.Code), map[string]any{"ok": false, "code": e.Code, "error": e.Msg})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "marked": res.Marked, "unknown": res.Unknown, "unread": res.Unread,
	})
}
