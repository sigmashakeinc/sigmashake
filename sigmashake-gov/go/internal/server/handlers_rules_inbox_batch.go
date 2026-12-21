package server

import (
	"errors"
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/ruleinbox"
)

func ruleInboxBatchStatus(code string) int {
	switch code {
	case ruleinbox.CodeDigestMoved, ruleinbox.CodeCollision:
		return http.StatusConflict
	case ruleinbox.CodeBatchCap, ruleinbox.CodeBadBody:
		return http.StatusBadRequest
	case ruleinbox.CodeNotBulkSafe, ruleinbox.CodeNotAttempted:
		return http.StatusUnprocessableEntity
	case ruleinbox.CodeUndoUnrecorded:
		return http.StatusInternalServerError
	}
	return ruleInboxStatus(code)
}

type ruleInboxBatchReply struct {
	OK      bool    `json:"ok"`
	BatchID *string `json:"batchId,omitempty"`
	ruleinbox.BatchResult
	DaemonReloaded *bool `json:"daemon_reloaded,omitempty"`
}

func wroteNothing(res ruleinbox.BatchResult) bool {
	return res.Installed != nil && *res.Installed == 0
}

type ruleInboxBatchFailure struct {
	OK             bool                   `json:"ok"`
	Code           string                 `json:"code"`
	Error          string                 `json:"error"`
	BatchID        string                 `json:"batchId,omitempty"`
	Results        []ruleinbox.ItemResult `json:"results,omitempty"`
	Rejects        []ruleinbox.Reject     `json:"rejects,omitempty"`
	Count          *int                   `json:"count,omitempty"`
	Digest         string                 `json:"digest,omitempty"`
	DaemonReloaded *bool                  `json:"daemon_reloaded,omitempty"`
}

func ruleInboxBatchCode(err error) *ruleinbox.Error {
	var e *ruleinbox.Error
	if errors.As(err, &e) {
		return e
	}
	return &ruleinbox.Error{Code: ruleinbox.CodeIO, Msg: err.Error()}
}

func (r *Router) serveRuleInboxBatch(w http.ResponseWriter, req *http.Request, verb string, body any,
	writes bool, run func(cfg ruleinbox.Config) (ruleinbox.BatchResult, error)) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	var res ruleinbox.BatchResult
	var err error
	if jerr := readJSONBody(req, body); jerr != nil {
		err = &ruleinbox.Error{Code: ruleinbox.CodeBadBody, Msg: "the body must be a JSON object"}
	} else {
		res, err = run(r.ruleInboxConfig())
	}
	if err != nil {
		r.serveRuleInboxBatchFail(w, req, verb, res, err, writes)
		return
	}
	r.ruleInboxBatchAudit(req, verb, res, nil)
	res.Tag = ruleInboxStatsTag(res.Tag, ruleinbox.AutoScope(r.ruleInboxConfig()))
	out := ruleInboxBatchReply{OK: true, BatchResult: res}
	if !wroteNothing(res) {
		out.BatchID = &res.BatchID
	}
	if writes && len(res.Results) > 0 && !wroteNothing(res) {
		reloaded := ruleInboxReloadDaemon()
		r.hub.Broadcast("rules-changed", nil)
		out.DaemonReloaded = &reloaded
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *Router) serveRuleInboxBatchFail(w http.ResponseWriter, req *http.Request, verb string,
	res ruleinbox.BatchResult, err error, writes bool) {
	e := ruleInboxBatchCode(err)
	r.ruleInboxBatchAudit(req, verb, res, e)
	fail := ruleInboxBatchFailure{
		OK: false, Code: e.Code, Error: e.Msg, BatchID: res.BatchID, Results: res.Results, Rejects: res.Rejects,
		Digest: res.Digest,
	}
	if res.Count > 0 || e.Code == ruleinbox.CodeDigestMoved {
		n := res.Count
		fail.Count = &n
	}
	if writes && res.Changed {
		reloaded := ruleInboxReloadDaemon()
		r.hub.Broadcast("rules-changed", nil)
		fail.DaemonReloaded = &reloaded
	}
	writeJSON(w, ruleInboxBatchStatus(e.Code), fail)
}

func (r *Router) ruleInboxBatchAudit(req *http.Request, verb string, res ruleinbox.BatchResult, e *ruleinbox.Error) {
	done := r.ruleInboxItemAudits(req, verb, res)
	if (verb == "archive" || verb == "unarchive") && len(res.Results) == 0 {
		done = res.Count
	}
	batch := ruleInboxAuditInput{Action: "batch-" + verb, ProposalID: res.BatchID, BatchID: res.BatchID, Count: done, Actor: ruleInboxActorHuman}
	switch {
	case e != nil:
		batch.Code = e.Code
		r.ruleInboxAuditEntry(req, "deny", batch)
	case done == 0:
		batch.Code = "none_done"
		r.ruleInboxAuditEntry(req, "deny", batch)
	default:
		r.ruleInboxAuditEntry(req, "log", batch)
	}
}

func (r *Router) ruleInboxItemAudits(req *http.Request, verb string, res ruleinbox.BatchResult) int {
	done := 0
	item := func(in ruleInboxAuditInput, ok bool) {
		in.Action, in.BatchID, in.Actor = verb, res.BatchID, ruleInboxActorHuman
		if ok {
			done++
			r.ruleInboxAuditEntry(req, "log", in)
			return
		}
		r.ruleInboxAuditEntry(req, "deny", in)
	}
	if verb == "undismiss" {
		for _, id := range res.Restored {
			item(ruleInboxAuditInput{ProposalID: id}, true)
		}
	} else {
		for _, it := range res.Results {
			item(ruleInboxAuditInput{
				ProposalID: it.ID, Target: it.Target, RuleIDs: it.RuleIDs, Code: it.Code,
			}, it.OK)
		}
	}
	for _, id := range res.Skipped {
		item(ruleInboxAuditInput{ProposalID: id, Code: "skipped"}, false)
	}
	return done
}

func (r *Router) handleRulesInboxBatchDismiss(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Items  []ruleinbox.BatchItem `json:"items"`
		Bucket string                `json:"bucket"`
		Digest string                `json:"digest"`
	}
	r.serveRuleInboxBatch(w, req, "dismiss", &body, false, func(cfg ruleinbox.Config) (ruleinbox.BatchResult, error) {
		hasItems := body.Items != nil
		hasBucket := body.Bucket != "" || body.Digest != ""
		switch {
		case hasItems && hasBucket:
			return ruleinbox.BatchResult{}, &ruleinbox.Error{Code: ruleinbox.CodeBadBody,
				Msg: "send items or a bucket with its digest, not both"}
		case hasBucket:
			return ruleinbox.BatchDismissBucket(cfg, body.Bucket, body.Digest)
		case hasItems:
			return ruleinbox.BatchDismiss(cfg, body.Items)
		}
		return ruleinbox.BatchResult{}, &ruleinbox.Error{Code: ruleinbox.CodeBadBody,
			Msg: "send items or a bucket with its digest"}
	})
}

func (r *Router) handleRulesInboxBatchUndismiss(w http.ResponseWriter, req *http.Request) {
	var body struct {
		BatchID string `json:"batchId"`
	}
	r.serveRuleInboxBatch(w, req, "undismiss", &body, false, func(cfg ruleinbox.Config) (ruleinbox.BatchResult, error) {
		return ruleinbox.BatchUndismiss(cfg, body.BatchID)
	})
}

func (r *Router) handleRulesInboxBatchInstall(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Items   []ruleinbox.BatchItem `json:"items"`
		Partial bool                  `json:"partial"`
	}
	r.serveRuleInboxBatch(w, req, "install", &body, true, func(cfg ruleinbox.Config) (ruleinbox.BatchResult, error) {
		if body.Partial {
			return ruleinbox.BatchInstallPartial(cfg, body.Items)
		}
		return ruleinbox.BatchInstall(cfg, body.Items)
	})
}

func (r *Router) handleRulesInboxBatchUndo(w http.ResponseWriter, req *http.Request) {
	var body struct {
		BatchID string `json:"batchId"`
	}
	r.serveRuleInboxBatch(w, req, "undo", &body, true, func(cfg ruleinbox.Config) (ruleinbox.BatchResult, error) {
		return ruleinbox.BatchUndo(cfg, body.BatchID)
	})
}

func (r *Router) handleRulesInboxBatchArchive(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Digest string `json:"digest"`
	}
	r.serveRuleInboxBatch(w, req, "archive", &body, false, func(cfg ruleinbox.Config) (ruleinbox.BatchResult, error) {
		return ruleinbox.BatchArchive(cfg, body.Digest)
	})
}

func (r *Router) handleRulesInboxBatchUnarchive(w http.ResponseWriter, req *http.Request) {
	var body struct {
		BatchID string `json:"batchId"`
	}
	r.serveRuleInboxBatch(w, req, "unarchive", &body, false, func(cfg ruleinbox.Config) (ruleinbox.BatchResult, error) {
		return ruleinbox.BatchUnarchive(cfg, body.BatchID)
	})
}
