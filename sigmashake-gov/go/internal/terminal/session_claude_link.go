package terminal

func (s *Session) ClaudePids() []int { return purgeClaudePids(s) }

func (s *Session) PaneScopeUnit() string { return purgePaneScope(s) }
