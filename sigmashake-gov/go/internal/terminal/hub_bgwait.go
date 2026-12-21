package terminal

import "time"

func (h *Hub) goBackground(f func()) {
	h.bg.Add(1)
	go func() {
		defer h.bg.Done()
		f()
	}()
}

func (h *Hub) WaitBackground(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		h.bg.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}
