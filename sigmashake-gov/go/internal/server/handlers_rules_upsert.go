package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

type upsertBlockBody struct {
	File  string `json:"file"`
	Block string `json:"block"`
	Scope string `json:"scope"`
}

type upsertPlan struct {
	scope    string
	fullPath string
	block    string
	ruleID   string
	dbRule   db.Rule
}

func resolveUpsertScope(scope string) (string, string) {
	switch scope {
	case "", "project":
		return "project", ""
	case "user":
		return "user", ""
	}
	return "", `Invalid scope — must be "user" or "project".`
}

func (r *Router) upsertTargetPath(scope, file string) (string, string) {
	dir := r.upsertDir(scope)
	if scope == "user" && strings.ContainsAny(file, `/\`) {
		return "", "Invalid file — must be a bare .rules file name."
	}
	fullPath, err := rulesSafePathErr(dir, file)
	if errors.Is(err, errSafeSymlink) {
		return "", upsertSymlinkMsg
	}
	if err != nil {
		return "", "Invalid file — must be a .rules file inside the rules dir."
	}
	return fullPath, ""
}

const upsertSymlinkMsg = "Invalid file — the path has a symbolic link below the rules dir."

func (r *Router) upsertDir(scope string) string {
	if scope == "user" {
		return config.Path("rules")
	}
	return r.rulesDir()
}

func parseUpsertBlock(text string) (string, string, string) {
	block := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	heads := rulesBlockHeaderRE().FindAllStringSubmatchIndex(block, -1)
	if len(heads) != 1 || heads[0][0] != 0 || !strings.HasSuffix(block, "\n}") {
		return "", "", "block must be exactly one complete rule block."
	}
	return block, block[heads[0][2]:heads[0][3]], ""
}

func userUpsertRule(block, ruleID, fullPath string) (db.Rule, string) {
	if rulesync.IsKernelID(ruleID) {
		return db.Rule{}, "block uses the id of a sealed kernel rule."
	}
	if wire.IsBuiltinBlockID(ruleID) {
		return db.Rule{}, "block uses " + rulesync.BuiltinIDReason + "."
	}
	parsed, err := rulesync.RuleFromBlock(block+"\n", fullPath)
	if err != nil {
		return db.Rule{}, "block does not parse: " + err.Error()
	}
	if parsed.ID != ruleID {
		return db.Rule{}, "block must be exactly one complete rule block."
	}
	if allowrule.RefuseOwnedRule(parsed.Groups) != nil {
		return db.Rule{}, allowrule.OwnedRuleRefusal
	}
	parsed.SourceFile = strPtr(fullPath)
	return parsed, ""
}

func (r *Router) prepareUpsert(body upsertBlockBody) (upsertPlan, string) {
	var p upsertPlan
	var msg string
	if p.scope, msg = resolveUpsertScope(body.Scope); msg != "" {
		return p, msg
	}
	if p.fullPath, msg = r.upsertTargetPath(p.scope, body.File); msg != "" {
		return p, msg
	}
	if p.block, p.ruleID, msg = parseUpsertBlock(body.Block); msg != "" {
		return p, msg
	}
	if allowrule.RefuseOwnedBlock(p.block) != nil {
		return p, allowrule.OwnedRuleRefusal
	}
	if msg := upsertBlockInvalid(p.fullPath, p.block, p.ruleID); msg != "" {
		return p, msg
	}
	if p.scope == "user" {
		p.dbRule, msg = userUpsertRule(p.block, p.ruleID, p.fullPath)
	}
	return p, msg
}

func (r *Router) writeUpsertBlock(ctx context.Context, p upsertPlan) (string, error) {
	mode := os.FileMode(0o755)
	if p.scope == "user" {
		mode = 0o700
	}
	if err := os.MkdirAll(filepath.Dir(p.fullPath), mode); err != nil {
		return "", err
	}
	dir := r.upsertDir(p.scope)
	if _, err := rulesSafePathErr(dir, rulesRel(dir, p.fullPath)); err != nil {
		return "", err
	}
	var stored allowrule.StoredDomainFunc
	if p.scope == "user" {
		stored = allowrule.DBStoredDomain(ctx, r.db)
	}
	rulesRunPreAccessHook()
	root, rel, err := rulesRootRel(dir, p.fullPath)
	if err != nil {
		return "", err
	}
	written := p.block + "\n"
	return allowrule.UpsertDomainBlockUnderChecked(root, rel, p.ruleID, written, stored,
		upsertFinalCheck(p.fullPath, written, p.ruleID))
}

func writeUpsertFailure(w http.ResponseWriter, ruleID string, err error) bool {
	if err == nil {
		return false
	}
	var conflict *allowrule.RuleIDConflictError
	var refused *allowrule.WriteRefusedError
	switch {
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, map[string]any{
			"ok": false, "ruleId": ruleID, "status": "error", "error": conflict.Error(),
		})
	case errors.As(err, &refused):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": refused.Reason})
	case errors.Is(err, errSafeSymlink):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": upsertSymlinkMsg})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Write failed: " + err.Error()})
	}
	return true
}

func (r *Router) syncUpsertRule(ctx context.Context, p upsertPlan, resp map[string]any) error {
	var syncErr error
	if r.db == nil {
		syncErr = errString("no database handle on this server instance")
	} else {
		syncErr = r.db.UpsertRule(ctx, p.dbRule)
	}
	resp["synced"] = syncErr == nil
	if syncErr != nil {
		resp["warning"] = "written to " + p.fullPath + " but not yet active on the running daemon (" +
			syncErr.Error() + ")"
		return &rulesNotLoadedError{ids: []string{p.ruleID}}
	}
	return nil
}

func (r *Router) loadUpsertedFile(ctx context.Context, p upsertPlan, resp map[string]any) error {
	loadErr := r.rulesSyncSavedFile(ctx, p.fullPath)
	if loadErr != nil {
		resp["warning"] = "written to " + p.fullPath + " but not all rules loaded (" + loadErr.Error() + ")"
	}
	return loadErr
}

func (r *Router) handleRuleUpsertBlock(w http.ResponseWriter, req *http.Request) {
	var body upsertBlockBody
	if err := readJSONBody(req, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body."})
		return
	}
	p, msg := r.prepareUpsert(body)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg})
		return
	}
	if _, owned, _ := r.ownedSetOf(req.Context(), p.ruleID); owned {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": allowrule.OwnedChangeRefusal})
		return
	}
	status, err := r.writeUpsertBlock(req.Context(), p)
	if writeUpsertFailure(w, p.ruleID, err) {
		return
	}
	resp := map[string]any{
		"ok":     true,
		"ruleId": p.ruleID,
		"status": status,
		"scope":  p.scope,
		"path":   p.fullPath,
	}
	var loadErr error
	if p.scope == "user" {
		loadErr = r.syncUpsertRule(req.Context(), p, resp)
	} else {
		loadErr = r.loadUpsertedFile(req.Context(), p, resp)
	}
	r.hub.Broadcast("rules-changed", nil)
	setRulesNotLoadedHeaders(w, loadErr)
	writeJSON(w, http.StatusOK, resp)
}
