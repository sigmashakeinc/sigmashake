package chatbridge

import "time"

func (s *bindingStore) lastMirror(sessionID string) (Binding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.list) - 1; i >= 0; i-- {
		if s.list[i].SessionID == sessionID && s.list[i].Origin == OriginMirror {
			return s.list[i], true
		}
	}
	return Binding{}, false
}

func (s *bindingStore) activeBinding(sessionID string) (Binding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].SessionID == sessionID && s.list[i].State == BindingActive {
			return s.list[i], true
		}
	}
	return Binding{}, false
}

func (s *bindingStore) activeThread(sessionID string) (string, bool) {
	b, ok := s.activeBinding(sessionID)
	return b.ThreadID, ok
}

func (s *bindingStore) hasActive(sessionID string) bool {
	_, ok := s.activeThread(sessionID)
	return ok
}

func (s *bindingStore) endOne(b Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		x := &s.list[i]
		if x.SessionID == b.SessionID && x.Provider == b.Provider && x.ChannelID == b.ChannelID && x.ThreadID == b.ThreadID {
			changed := x.State != BindingEnded
			x.State = BindingEnded
			if changed {
				s.rev.Add(1)
			}
			return s.saveLocked()
		}
	}
	return nil
}

func (s *bindingStore) updateThread(threadID string, fn func(*Binding)) (Binding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ThreadID == threadID {
			before := s.list[i].State
			fn(&s.list[i])
			if s.list[i].State != before {
				s.rev.Add(1)
			}
			return s.list[i], true, s.saveLocked()
		}
	}
	return Binding{}, false, nil
}

func (s *bindingStore) dropThread(threadID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ThreadID == threadID {
			s.list = append(s.list[:i:i], s.list[i+1:]...)
			return s.saveLocked()
		}
	}
	return nil
}

func (s *bindingStore) countMirrorActive() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for i := range s.list {
		if s.list[i].Origin == OriginMirror && s.list[i].State == BindingActive {
			n++
		}
	}
	return n
}

func (s *bindingStore) staleMirror(now time.Time, maxAge time.Duration) []Binding {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Binding
	for _, b := range s.list {
		if b.Origin == OriginMirror && b.State == BindingEnded && now.Sub(b.CreatedAt) > maxAge {
			out = append(out, b)
		}
	}
	return out
}
