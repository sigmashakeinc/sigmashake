package server

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/netallow"
)

const acceptScopeNetworkAllow = "network-allow-all"

var errNetAllowNoRoot = errors.New("pane has no running process")

var errNetAllowRootUnreadable = errors.New("cannot read the process of the pane")

type netAllowReply struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

func (r *Router) registerTerminalNetworkAllow() {
	r.mux.HandleFunc("GET /api/terminal/sessions/{id}/network-allow-all", r.handleTerminalNetworkAllowGet)
	r.mux.HandleFunc("PUT /api/terminal/sessions/{id}/network-allow-all", r.handleTerminalNetworkAllowPut)
}

func (r *Router) netAllowStore() *netallow.Store {
	if s := r.netAllow.Load(); s != nil {
		return s
	}
	r.netAllow.CompareAndSwap(nil, netallow.NewStore(netallow.StorePath()))
	return r.netAllow.Load()
}

func (r *Router) netAllowPane(w http.ResponseWriter, req *http.Request) (string, bool) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing session id"})
		return "", false
	}
	if r.termHub == nil || r.termHub.Get(id) == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return "", false
	}
	return id, true
}

func (r *Router) netAllowUndoIfGone(st *netallow.Store, id string) bool {
	if r.termHub != nil && r.termHub.Get(id) != nil {
		return false
	}
	if err := st.Set(id, false); err != nil {
		log.Printf("[terminal/network-allow] undo of closed pane %q failed: %v", id, err)
	}
	return true
}

func (r *Router) handleTerminalNetworkAllowGet(w http.ResponseWriter, req *http.Request) {
	id, ok := r.netAllowPane(w, req)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, netAllowReply{
		ID:      id,
		Enabled: r.netAllowStore().Bound(id),
	})
}

func (r *Router) handleTerminalNetworkAllowPut(w http.ResponseWriter, req *http.Request) {
	id, ok := r.netAllowPane(w, req)
	if !ok {
		return
	}
	enabled, ok := readNetAllowBody(w, req)
	if !ok {
		return
	}
	gone, err := r.netAllowSet(req, id, enabled)
	if writeNetAllowSetError(w, gone, err) {
		return
	}
	writeJSON(w, http.StatusOK, netAllowReply{ID: id, Enabled: enabled})
}

func readNetAllowBody(w http.ResponseWriter, req *http.Request) (bool, bool) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !acceptReadBody(w, req, &body) {
		return false, false
	}
	if body.Enabled == nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "enabled is required")
		return false, false
	}
	return *body.Enabled, true
}

func (r *Router) netAllowSet(req *http.Request, id string, enabled bool) (bool, error) {
	acceptSwitchMu.Lock()
	defer acceptSwitchMu.Unlock()
	st := r.netAllowStore()
	old := st.Bound(id)
	err := r.netAllowSave(st, id, enabled)
	gone := err == nil && enabled && r.netAllowUndoIfGone(st, id)
	if err == nil && !gone && old != enabled {
		r.acceptSwitchAudit(req, acceptScopeNetworkAllow, id, old, enabled)
	}
	return gone, err
}

func netAllowConflict(err error) bool {
	return errors.Is(err, netallow.ErrTooManyPanes) || errors.Is(err, errNetAllowNoRoot)
}

func (r *Router) netAllowSave(st *netallow.Store, id string, enabled bool) error {
	if !enabled {
		return st.Set(id, false)
	}
	var pid int
	if sess := r.termHub.Get(id); sess != nil {
		pid = sess.RootPID()
	}
	if pid <= 0 {
		return errNetAllowNoRoot
	}
	root, ok := netallow.RootOf(pid)
	if !ok {
		return errNetAllowRootUnreadable
	}
	return st.SetBound(id, true, root)
}

func writeNetAllowSetError(w http.ResponseWriter, gone bool, err error) bool {
	switch {
	case gone:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
	case errors.Is(err, netallow.ErrBadPane):
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, err.Error())
	case netAllowConflict(err):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not save the switch: " + err.Error()})
	default:
		return false
	}
	return true
}
