package server

import (
	"net/http"
	"strings"
	"time"
)

const (
	pushAuditRegister   = "push_device.register"
	pushAuditUnregister = "push_device.unregister"
)

var (
	pushTokenRe = lazyRe(`^(?:[0-9a-f]{2}){16,100}$`)
)

func (r *Router) registerRemotePush() {
	r.mux.HandleFunc("POST /api/remote/push-device", r.handlePushRegister)
	r.mux.HandleFunc("DELETE /api/remote/push-device", r.handlePushUnregister)
}

type pushRequest struct {
	Token       string `json:"token"`
	Environment string `json:"environment"`
	BundleID    string `json:"bundleId"`
}

func (r *Router) pushCaller(w http.ResponseWriter, req *http.Request) (device, grant string, body pushRequest, ok bool) {
	device, bad := remoteDeviceID(req, true)
	if bad != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": bad})
		return "", "", body, false
	}
	if grant = pushGrantFP(); grant == "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "remote_token_missing"})
		return "", "", body, false
	}
	if err := readJSONBody(req, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return "", "", body, false
	}
	body.Token = strings.ToLower(strings.TrimSpace(body.Token))
	if !pushTokenRe().MatchString(body.Token) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_token"})
		return "", "", body, false
	}
	return device, grant, body, true
}

func (r *Router) pushAudit(req *http.Request, device, key string, detail any) {
	r.remoteSettingsAudit(req, &remoteGuardInfo{
		deviceID: device,
		route:    req.Method + " " + req.URL.Path,
		change:   remoteChange{Key: key, New: detail},
	})
}

func (r *Router) handlePushRegister(w http.ResponseWriter, req *http.Request) {
	device, grant, body, ok := r.pushCaller(w, req)
	if !ok {
		return
	}
	if body.Environment != "development" && body.Environment != "production" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_environment"})
		return
	}
	if body.BundleID != pushBundleID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_bundle_id"})
		return
	}
	err := r.pushSvc().store.Put(pushDevice{
		DeviceID: device, Token: body.Token, Environment: body.Environment,
		BundleID: body.BundleID, Grant: grant, UpdatedAt: time.Now().Unix(),
	})
	if err != nil {
		acceptLogf("[remote/push] register: device=%s: store failed: %v", device, err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "store_failed"})
		return
	}
	r.pushAudit(req, device, pushAuditRegister, body.Environment)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (r *Router) handlePushUnregister(w http.ResponseWriter, req *http.Request) {
	device, _, body, ok := r.pushCaller(w, req)
	if !ok {
		return
	}
	if r.pushSvc().store.Delete(device, body.Token) {
		r.pushAudit(req, device, pushAuditUnregister, nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
