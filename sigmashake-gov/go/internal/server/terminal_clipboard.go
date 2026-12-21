package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/hostclip"
)

const (
	termClipboardMaxBytes  = 1 << 20
	termClipboardMaxReason = 200
)

var (
	termClipboardWrite   = hostclip.Write
	termClipboardTimeout = 5 * time.Second
)

func (r *Router) registerTerminalClipboard() {
	h := r.handleTerminalClipboard
	r.mux.HandleFunc("POST /api/terminal/clipboard", h)
	r.mux.HandleFunc("GET /api/terminal/clipboard", h)
}

func isLoopbackPeer(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (r *Router) handleTerminalClipboard(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeTerminalError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST")
		return
	}
	if !isLoopbackPeer(req.RemoteAddr) {
		writeTerminalError(w, http.StatusForbidden, "not_local", "the clipboard route accepts local callers only")
		return
	}

	req.Body = http.MaxBytesReader(w, req.Body, termClipboardMaxBytes)
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeTerminalError(w, http.StatusRequestEntityTooLarge, "too_large", "text is larger than 1 MiB")
			return
		}
		writeTerminalError(w, http.StatusBadRequest, "bad_request", "body must be JSON: {\"text\": string}")
		return
	}
	if body.Text == "" {
		writeTerminalError(w, http.StatusBadRequest, "bad_request", "text is missing or empty")
		return
	}

	ctx, cancel := context.WithTimeout(req.Context(), termClipboardTimeout)
	defer cancel()
	if err := termClipboardWrite(ctx, body.Text); err != nil {
		reason := err.Error()
		if len(reason) > termClipboardMaxReason {
			reason = reason[:termClipboardMaxReason]
		}
		log.Printf("[terminal/clipboard] write failed (%d bytes): %s", len(body.Text), reason)
		writeTerminalError(w, http.StatusServiceUnavailable, "clipboard_unavailable", reason)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
