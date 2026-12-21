package terminal

import (
	"errors"
	"sync"
)

var ErrPreviewKey = errors.New("terminal: a preview session needs a project key")

type tickHookSet struct {
	mu  sync.Mutex
	fns []func()
}

func (t *tickHookSet) add(fn func()) {
	t.mu.Lock()
	t.fns = append(t.fns, fn)
	t.mu.Unlock()
}

func (t *tickHookSet) run() {
	t.mu.Lock()
	fns := append([]func(){}, t.fns...)
	t.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (h *Hub) AddTickHook(fn func()) {
	if fn != nil {
		h.tickHooks.add(fn)
	}
}

func (s *Session) PreviewOf() string {
	return s.previewOf
}

func (h *Hub) CreatePreview(key, title string, cols, rows uint16, shell, dir string) (*Session, error) {
	if key == "" {
		return nil, ErrPreviewKey
	}
	if h.previewHalt.Load() {
		return nil, ErrPreviewsHalted
	}
	if err := checkCreateDir(dir); err != nil {
		return nil, err
	}
	s, err := h.createLocked(createParams{
		title: title, cols: cols, rows: rows, shell: shell,
		dir: dir, previewOf: key,
	})
	if err != nil {
		return nil, err
	}
	if h.previewHalt.Load() {
		h.Kill(s.ID)
		return nil, ErrPreviewsHalted
	}
	h.publishCreated(s.ID)
	return s, nil
}

var ErrPreviewsHalted = errors.New("terminal: live previews are stopped for a restart")

func (h *Hub) HaltPreviews() int {
	h.previewHalt.Store(true)
	h.mu.RLock()
	ids := make([]string, 0)
	for id, s := range h.sessions {
		if s.previewOf != "" {
			ids = append(ids, id)
		}
	}
	h.mu.RUnlock()
	killed := 0
	for _, id := range ids {
		if h.Kill(id) {
			killed++
		}
	}
	return killed
}

func (h *Hub) isPreviewLocked(id string) bool {
	s := h.sessions[id]
	return s != nil && s.previewOf != ""
}
