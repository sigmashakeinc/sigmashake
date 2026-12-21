package tray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"
	"time"
)

const flashInterval = 700 * time.Millisecond

type flashController struct {
	mu sync.Mutex

	setIcon func([]byte)

	normalIcon    []byte
	attentionIcon []byte

	newTicker func() (<-chan time.Time, func())

	running          bool
	showingAttention bool

	stopCh chan struct{}
	done   chan struct{}
}

func newFlashController(setIcon func([]byte), normalIcon, attentionIcon []byte) *flashController {
	fc := &flashController{
		setIcon:       setIcon,
		normalIcon:    normalIcon,
		attentionIcon: attentionIcon,
	}
	fc.newTicker = func() (<-chan time.Time, func()) {
		t := time.NewTicker(flashInterval)
		return t.C, t.Stop
	}
	return fc
}

func (fc *flashController) SetPending(n int) {
	if n > 0 {
		fc.start()
		return
	}
	fc.stop()
}

func (fc *flashController) start() {
	fc.mu.Lock()
	if fc.running {
		fc.mu.Unlock()
		return
	}
	fc.running = true
	fc.stopCh = make(chan struct{})
	fc.done = make(chan struct{})
	stopCh := fc.stopCh
	done := fc.done
	fc.applyAttentionLocked()
	tickC, tickStop := fc.newTicker()
	fc.mu.Unlock()

	go func() {
		defer close(done)
		defer tickStop()
		for {
			select {
			case <-stopCh:
				return
			case <-tickC:
				fc.toggle()
			}
		}
	}()
}

func (fc *flashController) stop() {
	fc.mu.Lock()
	if !fc.running {
		fc.mu.Unlock()
		return
	}
	fc.running = false
	close(fc.stopCh)
	done := fc.done
	fc.applyNormalLocked()
	fc.mu.Unlock()

	if done != nil {
		<-done
	}
}

func (fc *flashController) Stop() { fc.stop() }

func (fc *flashController) toggle() {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if !fc.running {
		return
	}
	if fc.showingAttention {
		fc.applyNormalLocked()
	} else {
		fc.applyAttentionLocked()
	}
}

func (fc *flashController) applyAttentionLocked() {
	if fc.attentionIcon != nil && fc.setIcon != nil {
		fc.setIcon(fc.attentionIcon)
	}
	fc.showingAttention = true
}

func (fc *flashController) applyNormalLocked() {
	if fc.normalIcon != nil && fc.setIcon != nil {
		fc.setIcon(fc.normalIcon)
	}
	fc.showingAttention = false
}

func (fc *flashController) isRunning() bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.running
}

func makeNormalIcon() []byte {
	return renderIcon(false)
}

func makeAttentionIcon() []byte {
	return renderIcon(true)
}

func paintAttentionBadge(img *image.RGBA, size int) {
	red := color.RGBA{R: 0xff, G: 0x2d, B: 0x55, A: 0xff}
	cx, cy := size*3/4, size*3/4
	r := size / 4
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			px, py := cx+x, cy+y
			if x*x+y*y <= r*r && px >= 0 && px < size && py >= 0 && py < size {
				img.Set(px, py, red)
			}
		}
	}
}

func renderIcon(attention bool) []byte {
	const size = 22
	img := image.NewRGBA(image.Rect(0, 0, size, size))

	base := color.RGBA{R: 0x2b, G: 0x2f, B: 0x36, A: 0xff}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, base)
		}
	}

	if attention {
		paintAttentionBadge(img, size)
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
