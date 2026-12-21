package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
)

var errOwnedSetUnknown = errors.New("the owned domain set of the rule cannot be told")

func (r *Router) ownedSetOf(ctx context.Context, id string) (ids []string, owned bool, err error) {
	if !allowrule.OwnedIDShaped(id) {
		return []string{id}, false, nil
	}
	groups, owned, err := r.allowlistOwnedGroups(ctx, id)
	if err != nil || !owned {
		return []string{id}, false, err
	}
	set, ok := allowrule.OwnedSetOfRule(id, groups)
	if !ok {
		return nil, true, errOwnedSetUnknown
	}
	return set, true, nil
}

func (r *Router) rulesOwnedRefusal(ctx context.Context, id string) (int, string) {
	_, owned, err := r.ownedSetOf(ctx, id)
	switch {
	case errors.Is(err, errOwnedSetUnknown):
		return http.StatusBadRequest, allowrule.OwnedChangeRefusal
	case err != nil:
		return http.StatusServiceUnavailable, allowlistUnreadableText
	case owned:
		return http.StatusBadRequest, allowrule.OwnedChangeRefusal
	}
	return 0, ""
}

func (r *Router) rulesBulkTargetFile(ctx context.Context, dir string, t rulesBulkTarget) (string, map[string]any) {
	if status, msg := r.rulesOwnedRefusal(ctx, t.ruleID); status != 0 {
		return "", map[string]any{"ruleId": t.ruleID, "error": msg}
	}
	file := rulesResolveRuleFile(dir, t.ruleID, t.file)
	if file == "" {
		return "", map[string]any{"ruleId": t.ruleID, "error": "unknown_rule"}
	}
	return file, nil
}

func (r *Router) rulesIDDenied(w http.ResponseWriter, req *http.Request, id string) bool {
	if id == "" {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return true
	}
	return r.rulesOwnedDenied(w, req, id)
}

func (r *Router) rulesOwnedDenied(w http.ResponseWriter, req *http.Request, id string) bool {
	status, msg := r.rulesOwnedRefusal(req.Context(), id)
	if status == 0 {
		return false
	}
	writeError(w, status, msg)
	return true
}
