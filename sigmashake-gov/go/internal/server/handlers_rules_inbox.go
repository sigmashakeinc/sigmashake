package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/ruleinbox"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	ruleInboxAuditTool   = "rules.inbox"
	ruleInboxAuditClient = "ssg-rules-inbox"
)

func (r *Router) ruleInboxConfig() ruleinbox.Config {
	return r.ruleInboxConfigFor(r.rulesDir())
}

func (r *Router) ruleInboxConfigFor(dir string) ruleinbox.Config {
	scope := []string{dir}
	if pol := rulesync.PolicyUserRulesDir(); pol != "" && pol != dir {
		scope = []string{pol, dir}
	}
	root := filepath.Dir(dir)
	if filepath.Base(dir) == "rules" && filepath.Base(root) == ".sigmashake" {
		root = filepath.Dir(root)
	}
	return ruleinbox.Config{
		ProjectRoot: root,
		RulesDir:    dir,
		ScopeDirs:   scope,
		StateDir:    config.Path("rules-inbox"),
		Reconcile: func() (rulesync.Result, error) {
			if r.db == nil {
				return rulesync.Result{}, errors.New("database unavailable")
			}
			return rulesync.Reconcile(r.db, scope)
		},
	}
}

func ruleInboxStatus(code string) int {
	switch code {
	case ruleinbox.CodeStale, ruleinbox.CodeConflict, ruleinbox.CodeApplied, ruleinbox.CodeWouldRevert:
		return http.StatusConflict
	case ruleinbox.CodeLocked:
		return http.StatusServiceUnavailable
	case ruleinbox.CodePlanRequired:
		return http.StatusBadRequest
	case ruleinbox.CodeInvalid, ruleinbox.CodeRegex, ruleinbox.CodeKernel, ruleinbox.CodeNeedsTarget:
		return http.StatusUnprocessableEntity
	case ruleinbox.CodeNotFound:
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

func ruleInboxFail(w http.ResponseWriter, err error) {
	var e *ruleinbox.Error
	if !errors.As(err, &e) {
		e = &ruleinbox.Error{Code: ruleinbox.CodeIO, Msg: err.Error()}
	}
	body := map[string]any{"ok": false, "code": e.Code, "error": e.Msg}
	if len(e.RuleIDs) > 0 {
		body["ruleIds"] = e.RuleIDs
	}
	if e.NewerID != "" {
		body["newerId"] = e.NewerID
	}
	writeJSON(w, ruleInboxStatus(e.Code), body)
}

func ruleInboxSHA(w http.ResponseWriter, req *http.Request, allowEmpty bool) (sha, planSHA string, ok bool) {
	var body struct {
		SHA     string `json:"sha"`
		PlanSHA string `json:"planSha"`
	}
	if err := readJSONBody(req, &body); err != nil || (body.SHA == "" && !allowEmpty) {
		writeError(w, http.StatusBadRequest, "body must be JSON with a non-empty sha")
		return "", "", false
	}
	return body.SHA, body.PlanSHA, true
}

func ruleInboxInstallBody(w http.ResponseWriter, req *http.Request) (sha, planSHA string, o ruleinbox.InstallOpts, ok bool) {
	var body struct {
		SHA           string `json:"sha"`
		PlanSHA       string `json:"planSha"`
		Target        string `json:"target"`
		ConfirmRevert bool   `json:"confirmRevert"`
	}
	if err := readJSONBody(req, &body); err != nil || body.SHA == "" {
		writeError(w, http.StatusBadRequest, "body must be JSON with a non-empty sha")
		return "", "", o, false
	}
	return body.SHA, body.PlanSHA, ruleinbox.InstallOpts{Target: body.Target, ConfirmRevert: body.ConfirmRevert}, true
}

var ruleInboxCLIAgent = lazyRe(
	`(?i)^(curl|wget|python|go-http-client|node|bun|deno|httpie|xh|powershell|libwww|okhttp|axios|undici)`)

func ruleInboxHumanOK(req *http.Request) (bool, string) {
	switch {
	case isRemoteListenerRequest(req):
		return false, "the remote listener cannot use this route"
	case rulesRequestLooksLikeAgent(req):
		return false, "the request has an agent header"
	case req.Header.Get("Sec-Fetch-Site") != "same-origin":
		return false, "the request is not a same-origin browser request"
	}
	ua := req.UserAgent()
	if ua == "" || ruleInboxCLIAgent().MatchString(ua) {
		return false, "the User-Agent is not a browser"
	}
	return true, ""
}

func (r *Router) rulesInboxHumanDenied(w http.ResponseWriter, req *http.Request) bool {
	ok, why := ruleInboxHumanOK(req)
	if ok {
		return false
	}
	r.ruleInboxAuditDecision(req, "deny", "refused:"+req.URL.Path, req.PathValue("id"), "", nil)
	writeJSON(w, http.StatusForbidden, map[string]any{
		"ok": false, "code": "human_required",
		"error": "DENY: " + why + ". A human must click in the dashboard.",
	})
	return true
}

func (r *Router) rulesDirOverlapsStaging(dir string) bool {
	return ruleinbox.OverlapsStaging(r.ruleInboxConfig(), dir) ||
		ruleinbox.OverlapsStaging(r.ruleInboxConfigFor(dir), dir)
}

func ruleInboxNonCanonical(w http.ResponseWriter, req *http.Request) bool {
	if req.URL.RawPath == "" {
		return false
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"ok": false, "code": "non_canonical_path",
		"error": "the request path must not use percent-escapes",
	})
	return true
}

const (
	ruleInboxDefaultLimit   = 200
	ruleInboxMaxLimit       = 1000
	ruleInboxRemoteMaxLimit = 200
)

func ruleInboxLimit(req *http.Request) int {
	n, err := strconv.Atoi(req.URL.Query().Get("limit"))
	switch {
	case err != nil:
		return ruleInboxDefaultLimit
	case n < 1:
		return 1
	case n > ruleInboxMaxLimit:
		return ruleInboxMaxLimit
	}
	return n
}

type ruleInboxList struct {
	ruleinbox.Listing
	Total          int    `json:"total"`
	Truncated      bool   `json:"truncated"`
	OlderTotal     int    `json:"olderTotal"`
	OlderTruncated bool   `json:"olderTruncated"`
	Bucket         string `json:"bucket,omitempty"`
	Digest         string `json:"digest,omitempty"`
}

func ruleInboxOffset(req *http.Request) (int, bool) {
	vals, present := req.URL.Query()["offset"]
	if !present {
		return 0, true
	}
	n, err := strconv.Atoi(vals[0])
	if err != nil {
		return 0, false
	}
	return max(n, 0), true
}

func ruleInboxBulkSafeOnly(req *http.Request) bool {
	v := req.URL.Query().Get("bulkSafe")
	return v == "1" || v == "true"
}

func ruleInboxOnlyBulkSafe(in []ruleinbox.Proposal) []ruleinbox.Proposal {
	out := make([]ruleinbox.Proposal, 0, len(in))
	for _, p := range in {
		if p.BulkSafe {
			out = append(out, p)
		}
	}
	return out
}

func ruleInboxPage(rows []ruleinbox.Proposal, offset, limit int) ([]ruleinbox.Proposal, bool) {
	if offset >= len(rows) {
		return []ruleinbox.Proposal{}, false
	}
	end := min(offset+limit, len(rows))
	return rows[offset:end], end < len(rows)
}

func ruleInboxETag(tag string, limit int, bucket string) string {
	return ruleInboxPageETag(tag, limit, bucket, 0, false)
}

func ruleInboxPageETag(tag string, limit int, bucket string, offset int, bulkSafe bool) string {
	in := tag + "|" + strconv.Itoa(limit)
	if bucket != "" {
		in += "|" + bucket
	}
	if offset > 0 {
		in += "|o" + strconv.Itoa(offset)
	}
	if bulkSafe {
		in += "|bulk"
	}
	sum := sha256.Sum256([]byte(in))
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

func pendingFirst(in []ruleinbox.Proposal) []ruleinbox.Proposal {
	out := make([]ruleinbox.Proposal, 0, len(in))
	for _, p := range in {
		if p.Status == ruleinbox.StatusPending {
			out = append(out, p)
		}
	}
	for _, p := range in {
		if p.Status != ruleinbox.StatusPending {
			out = append(out, p)
		}
	}
	return out
}

func ruleInboxScanFailure(req *http.Request, err error) string {
	if isRemoteListenerRequest(req) {
		return "rule inbox scan failed"
	}
	return "rule inbox scan failed: " + err.Error()
}

func ruleInboxListLimit(req *http.Request) int {
	limit := ruleInboxLimit(req)
	if isRemoteListenerRequest(req) {
		return min(limit, ruleInboxRemoteMaxLimit)
	}
	return limit
}

func ruleInboxCacheControl(req *http.Request) string {
	if isRemoteListenerRequest(req) {
		return "no-store"
	}
	return "no-cache"
}

func ruleInboxListParams(w http.ResponseWriter, req *http.Request) (bucket string, offset int, ok bool) {
	bucket = req.URL.Query().Get("bucket")
	if bucket != "" && !ruleinbox.ValidBucket(bucket) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "code": "bad_bucket",
			"error": "bucket must be install, older or cannot",
		})
		return "", 0, false
	}
	offset, offsetOK := ruleInboxOffset(req)
	if !offsetOK {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "code": "bad_offset",
			"error": "offset must be an integer",
		})
		return "", 0, false
	}
	return bucket, offset, true
}

func (r *Router) ruleInboxBucketPage(req *http.Request, out *ruleInboxList, l ruleinbox.Listing, bucket string, offset, limit int, bulkOnly bool) {
	out.Older = []ruleinbox.Proposal{}
	rows, digest := ruleinbox.FilterBucket(l, bucket)
	out.Proposals, out.Total = rows, len(rows)
	out.Bucket, out.Digest = bucket, digest
	if bulkOnly {
		rows = ruleInboxOnlyBulkSafe(rows)
		out.Total = len(rows)
	}
	out.Proposals, out.Truncated = ruleInboxPage(rows, offset, limit)
	out.Proposals = r.ruleInboxWithAuto(req.Context(), r.ruleInboxWithStats(req.Context(), out.Proposals))
}

func ruleInboxMainPage(out *ruleInboxList, l ruleinbox.Listing, offset, limit int, bulkOnly bool) {
	switch {
	case bulkOnly:
		rows := ruleInboxOnlyBulkSafe(pendingFirst(l.Proposals))
		out.Total = len(rows)
		out.Proposals, out.Truncated = ruleInboxPage(rows, offset, limit)
		out.Older, out.OlderTotal = []ruleinbox.Proposal{}, 0
	case offset > 0 || out.Total > limit:
		out.Proposals, out.Truncated = ruleInboxPage(pendingFirst(l.Proposals), offset, limit)
	}
	if len(out.Older) > limit {
		out.Older = out.Older[:limit]
		out.OlderTruncated = true
	}
}

func (r *Router) handleRulesInboxList(w http.ResponseWriter, req *http.Request) {
	bucket, offset, ok := ruleInboxListParams(w, req)
	if !ok {
		return
	}
	bulkOnly := ruleInboxBulkSafeOnly(req)
	cfg := r.ruleInboxConfig()
	l, tag, err := ruleinbox.ScanTagged(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, ruleInboxScanFailure(req, err))
		return
	}
	limit := ruleInboxListLimit(req)
	etag := ruleInboxPageETag(ruleInboxStatsTag(tag, ruleinbox.AutoScope(cfg)), limit, bucket, offset, bulkOnly)
	w.Header().Set("ETag", "W/"+etag)
	w.Header().Set("Cache-Control", ruleInboxCacheControl(req))
	if attentionETagMatches(req.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	out := ruleInboxList{Listing: l, Total: len(l.Proposals), OlderTotal: len(l.Older)}
	if bucket != "" {
		r.ruleInboxBucketPage(req, &out, l, bucket, offset, limit, bulkOnly)
		writeJSON(w, http.StatusOK, out)
		return
	}
	ruleInboxMainPage(&out, l, offset, limit, bulkOnly)
	out.Proposals = r.ruleInboxWithAuto(req.Context(), r.ruleInboxWithStats(req.Context(), out.Proposals))
	out.Older = r.ruleInboxWithAuto(req.Context(), out.Older)
	writeJSON(w, http.StatusOK, out)
}

func (r *Router) handleRulesInboxInstall(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	sha, planSHA, opts, ok := ruleInboxInstallBody(w, req)
	if !ok {
		return
	}
	res, err := ruleinbox.InstallStrictOpts(r.ruleInboxConfig(), req.PathValue("id"), sha, planSHA, opts)
	if err != nil {
		ruleInboxFail(w, err)
		return
	}
	r.ruleInboxAudit(req, "install", res.ProposalID, res.Target, res.RuleIDs)
	reloaded := ruleInboxReloadDaemon()
	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "installId": res.InstallID, "target": res.Target,
		"ruleIds": res.RuleIDs, "reconcile": res.Reconcile,
		"daemon_reloaded": reloaded,
	})
}

func (r *Router) handleRulesInboxDismiss(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	sha, _, ok := ruleInboxSHA(w, req, true)
	if !ok {
		return
	}
	id := req.PathValue("id")
	if err := ruleinbox.Dismiss(r.ruleInboxConfig(), id, sha); err != nil {
		ruleInboxFail(w, err)
		return
	}
	r.ruleInboxAudit(req, "dismiss", id, "", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (r *Router) handleRulesInboxRestore(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	sha, _, ok := ruleInboxSHA(w, req, false)
	if !ok {
		return
	}
	id := req.PathValue("id")
	res, err := ruleinbox.Restore(r.ruleInboxConfig(), id, sha)
	if err != nil {
		ruleInboxFail(w, err)
		return
	}
	r.ruleInboxAudit(req, "restore", id, "", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "proposalId": res.ProposalID, "status": res.Status, "wouldRevert": res.WouldRevert,
	})
}

func (r *Router) handleRulesInboxUndo(w http.ResponseWriter, req *http.Request) {
	if r.rulesInboxHumanDenied(w, req) || ruleInboxNonCanonical(w, req) {
		return
	}
	res, err := ruleinbox.Undo(r.ruleInboxConfig(), req.PathValue("id"))
	if err != nil {
		ruleInboxFail(w, err)
		return
	}
	r.ruleInboxAudit(req, "undo", res.InstallID, res.Target, res.RuleIDs)
	reloaded := ruleInboxReloadDaemon()
	r.hub.Broadcast("rules-changed", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "installId": res.InstallID, "target": res.Target,
		"ruleIds": res.RuleIDs, "reconcile": res.Reconcile,
		"daemon_reloaded": reloaded,
	})
}

func ruleInboxReloadDaemon() bool {
	reply := dialDaemonCmd("reload_rules")
	return reply["reloaded"] == true
}

type ruleInboxAuditInput struct {
	Action     string   `json:"action"`
	ProposalID string   `json:"proposalId"`
	Target     string   `json:"target,omitempty"`
	RuleIDs    []string `json:"ruleIds,omitempty"`
	RemoteAddr string   `json:"remoteAddr"`
	Actor      string   `json:"actor,omitempty"`
	BatchID    string   `json:"batchId,omitempty"`
	Code       string   `json:"code,omitempty"`
	Count      int      `json:"count,omitempty"`
}

func (r *Router) ruleInboxAudit(req *http.Request, action, id, target string, ruleIDs []string) {
	r.ruleInboxAuditEntry(req, "log", ruleInboxAuditInput{
		Action: action, ProposalID: id, Target: target, RuleIDs: ruleIDs, Actor: ruleInboxActorHuman,
	})
}

func (r *Router) ruleInboxAuditDecision(req *http.Request, decision, action, id, target string, ruleIDs []string) {
	r.ruleInboxAuditEntry(req, decision, ruleInboxAuditInput{
		Action: action, ProposalID: id, Target: target, RuleIDs: ruleIDs,
	})
}

func (r *Router) ruleInboxAuditEntry(req *http.Request, decision string, in ruleInboxAuditInput) {
	in.RemoteAddr = req.RemoteAddr
	r.ruleInboxWriteAudit(decision, in, acceptPeerHost(req.RemoteAddr))
}

func (r *Router) ruleInboxWriteAudit(decision string, in ruleInboxAuditInput, clientIP string) {
	if r.db == nil {
		return
	}
	action, id := in.Action, in.ProposalID
	input, _ := json.Marshal(in)
	zero := int64(0)
	source, client := "daemon", ruleInboxAuditClient
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           ruleInboxAuditTool,
		Input:          string(input),
		Decision:       decision,
		Timestamp:      time.Now().Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	}
	if clientIP != "" {
		entry.ClientIP = &clientIP
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[rules/inbox] audit: action=%s id=%s: write failed: %v", action, id, err)
	}
}
