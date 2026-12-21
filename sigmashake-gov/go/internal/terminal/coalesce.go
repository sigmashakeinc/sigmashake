package terminal

const MaxCoalescedFrame = 64 * 1024

func CoalesceLive(first []byte, live <-chan []byte) (out []byte, eof bool) {
	out = first
	copied := false
	for len(out) < MaxCoalescedFrame {
		select {
		case next, open := <-live:
			if !open || next == nil {
				return out, true
			}
			if !copied {
				out = append(make([]byte, 0, len(first)+len(next)), first...)
				copied = true
			}
			out = append(out, next...)
		default:
			return out, false
		}
	}
	return out, false
}
