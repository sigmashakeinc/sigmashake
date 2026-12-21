package debugframe

import "sync"

type Ring struct {
	mu      sync.Mutex
	buf     []Frame
	head    int
	size    int
	dropped uint64
}

func NewRing(capacity int) *Ring {
	if capacity <= 0 {
		capacity = RingMax
	}
	return &Ring{buf: make([]Frame, capacity)}
}

func (r *Ring) Push(f Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size == len(r.buf) {
		r.dropped++
	} else {
		r.size++
	}
	r.buf[r.head] = f
	r.head = (r.head + 1) % len(r.buf)
}

func (r *Ring) PushAll(frames []Frame) {
	if len(frames) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range frames {
		if r.size == len(r.buf) {
			r.dropped++
		} else {
			r.size++
		}
		r.buf[r.head] = f
		r.head = (r.head + 1) % len(r.buf)
	}
}

type GetOpts struct {
	TraceID string
	Limit   int
}

func (r *Ring) Get(opts GetOpts) []Frame {
	r.mu.Lock()
	defer r.mu.Unlock()

	start := (r.head - r.size + len(r.buf)) % len(r.buf)
	out := make([]Frame, 0, r.size)
	for i := 0; i < r.size; i++ {
		f := r.buf[(start+i)%len(r.buf)]
		if opts.TraceID != "" && f.TraceID != opts.TraceID {
			continue
		}
		out = append(out, f)
	}
	if opts.Limit > 0 && len(out) > opts.Limit {
		out = out[len(out)-opts.Limit:]
	}
	return out
}

func (r *Ring) GetByID(traceID, frameID string) (Frame, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := r.size - 1; i >= 0; i-- {
		idx := (r.head - r.size + i + len(r.buf)) % len(r.buf)
		f := r.buf[idx]
		if f.TraceID == traceID && f.FrameID == frameID {
			return f, true
		}
	}
	return Frame{}, false
}

func (r *Ring) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.size
}

func (r *Ring) Dropped() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped
}

func (r *Ring) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = make([]Frame, len(r.buf))
	r.head = 0
	r.size = 0
	r.dropped = 0
}

var defaultRing = sync.OnceValue(func() *Ring { return NewRing(RingMax) })

func Default() *Ring { return defaultRing() }
