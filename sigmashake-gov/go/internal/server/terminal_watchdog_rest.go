package server

import "net/http"

func (r *Router) handleTerminalWatchdog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.termHub.WatchdogReport())
}
