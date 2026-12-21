package server

import (
	_ "embed"
	"net/http"
	"strings"
)

const agentOSNoteName = "availability-note.js"

//go:embed agentos_availability_note.js
var agentOSNoteJS []byte

type agentOSShellBuffer struct {
	header http.Header
	code   int
	body   []byte
}

func (b *agentOSShellBuffer) Header() http.Header { return b.header }

func (b *agentOSShellBuffer) WriteHeader(code int) {
	if b.code == 0 {
		b.code = code
	}
}

func (b *agentOSShellBuffer) Write(p []byte) (int, error) {
	if b.code == 0 {
		b.code = http.StatusOK
	}
	b.body = append(b.body, p...)
	return len(p), nil
}

func agentOSNoteTag(nonce string) string {
	attr := ""
	if nonce != "" {
		attr = ` nonce="` + nonce + `"`
	}
	return `<script type="module"` + attr + ` src="` + agentOSNoteName + `"></script>`
}

func agentOSInjectNote(page, nonce string) string {
	tag := agentOSNoteTag(nonce)
	if i := strings.LastIndex(page, "</body>"); i >= 0 {
		return page[:i] + tag + page[i:]
	}
	return page + tag
}

func (r *Router) agentOSServeShell(w http.ResponseWriter, req *http.Request) {
	buf := &agentOSShellBuffer{header: http.Header{}}
	r.phostServeShell(buf, req, agentOSPluginID)
	if buf.code == 0 {
		buf.code = http.StatusOK
	}
	body := buf.body
	if buf.code == http.StatusOK && strings.HasPrefix(buf.header.Get("Content-Type"), "text/html") {
		body = []byte(agentOSInjectNote(string(body), buf.header.Get("X-CSP-Nonce")))
	}
	for k, v := range buf.header {
		w.Header()[k] = v
	}
	w.WriteHeader(buf.code)
	_, _ = w.Write(body)
}

func agentOSServeNote(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(agentOSNoteJS)
}
