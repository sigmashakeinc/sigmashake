package server

import (
	"log"
	"runtime"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

type routerLivePreviewHost struct {
	r *Router
}

func (h *routerLivePreviewHost) Sessions() []livePreviewSession {
	hub := h.r.termHub
	metaCwd := map[string]string{}
	for _, wm := range hub.Workspaces() {
		if ws, ok := hub.Workspace(wm.ID); ok {
			for _, sm := range ws.Sessions {
				metaCwd[sm.ID] = sm.Cwd
			}
		}
	}
	sessions := hub.List()
	out := make([]livePreviewSession, 0, len(sessions))
	for _, s := range sessions {
		live := !s.IsDormant()
		cwd := metaCwd[s.ID]
		if live {
			if c := s.Cwd(); c != "" {
				cwd = c
			}
		}
		out = append(out, livePreviewSession{ID: s.ID, Cwd: cwd, PreviewOf: s.PreviewOf(), Live: live})
	}
	return out
}

func (h *routerLivePreviewHost) Start(key, project, script string) (string, error) {
	sess, err := h.r.termHub.CreatePreview(key, livePreviewTitlePfx+project, livePreviewCols, livePreviewRows, "", key)
	if err != nil {
		return "", err
	}
	line := livePreviewLaunchLine(terminal.RunningShellFamily(sess.ShellPref, runtime.GOOS), script) + "\r"
	pty := sess.SpawnedPty()
	terminalLaunchGo(func() {
		if err := terminalTypeLine(sess, pty, terminalCreateReadyWait, line); err != nil {
			log.Printf("[terminal/livepreview] session %s: launch line not typed: %v", sess.ID, err)
		}
	})
	return sess.ID, nil
}

func (h *routerLivePreviewHost) Output(id string) (out []byte, live, known bool) {
	sess := h.r.termHub.Get(id)
	if sess == nil {
		return nil, false, false
	}
	return sess.PeekAll(), !sess.IsDormant(), true
}

func (h *routerLivePreviewHost) Stop(id string) {
	h.r.termHub.Kill(id)
}

func (h *routerLivePreviewHost) Changed() {
	h.r.termHub.BumpSessionsRev()
}
