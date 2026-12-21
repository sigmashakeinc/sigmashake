package emergency

import "time"

type PathFollower struct {
	path     string
	lookedAt time.Time
}

func (f *PathFollower) Path(now time.Time, every time.Duration, lookup func() (string, bool)) string {
	if !f.lookedAt.IsZero() && now.Sub(f.lookedAt) < every {
		return f.path
	}
	f.lookedAt = now
	if p, ok := lookup(); ok && p != "" {
		f.path = p
	}
	return f.path
}

func (f *PathFollower) Lost() { f.path = "" }
