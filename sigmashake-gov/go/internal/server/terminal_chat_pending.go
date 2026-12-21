package server

import (
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	chatPendingExcerptMax = 2 << 10
	chatPendingOptionsMax = 9
)

type chatPendingOption struct {
	Digit       string `json:"digit"`
	Label       string `json:"label"`
	Recommended bool   `json:"recommended"`
}

type chatPending struct {
	ID      string              `json:"id"`
	Kind    string              `json:"kind"`
	Excerpt string              `json:"excerpt"`
	Options []chatPendingOption `json:"options"`
}

var chatPeekScreen = func(s *terminal.Session) (string, bool) { return s.AcceptPeekScreen() }

func (r *Router) chatPendingOf(sess *terminal.Session) *chatPending {
	screen, ok := chatPeekScreen(sess)
	if !ok {
		return nil
	}
	view, ok := accept.ViewPending(screen)
	if !ok {
		return nil
	}
	if !r.chatApplyHeld(sess.ID, &view) {
		return nil
	}
	excerpt, _ := termRemoteTailBytes(view.Excerpt, chatPendingExcerptMax)
	p := &chatPending{ID: view.ID, Kind: view.Kind, Excerpt: excerpt, Options: []chatPendingOption{}}
	for _, o := range view.Options {
		if len(p.Options) == chatPendingOptionsMax {
			break
		}
		p.Options = append(p.Options, chatPendingOption{Digit: o.Digit, Label: o.Label, Recommended: o.Recommended})
	}
	return p
}

func (r *Router) chatApplyHeld(id string, view *accept.PendingView) bool {
	if r.acceptEngine == nil {
		return true
	}
	h, held := r.acceptEngine.HeldEntry(id)
	if !held {
		return true
	}
	if h.DeclineOnly {
		return false
	}
	if h.DialogID != "" && h.Excerpt == view.Excerpt && len(h.Options) > 0 {
		view.ID, view.Options = h.DialogID, h.Options
	}
	return true
}

func chatCutBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
