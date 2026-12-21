package server

import (
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/ruleinbox"
)

func (r *Router) handleRulesInboxThread(w http.ResponseWriter, req *http.Request) {
	if ruleInboxNonCanonical(w, req) {
		return
	}
	w.Header().Set("Cache-Control", ruleInboxCacheControl(req))
	th, err := ruleinbox.ThreadOf(r.ruleInboxConfig(), req.PathValue("id"))
	if err != nil {
		ruleInboxFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, th)
}
