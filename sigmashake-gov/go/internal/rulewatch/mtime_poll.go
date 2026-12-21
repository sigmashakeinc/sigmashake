package rulewatch

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const DefaultPollInterval = 2 * time.Second

type MtimePoller struct {
	dirs     []string
	interval time.Duration

	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
	started  atomic.Bool
}

func NewMtimePoller(dirs []string, interval time.Duration) *MtimePoller {
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	clean := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		clean = append(clean, d)
	}
	return &MtimePoller{
		dirs:     clean,
		interval: interval,
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
}

func (p *MtimePoller) Start(onChange func()) {
	if p == nil || onChange == nil {
		return
	}
	p.started.Store(true)
	go p.loop(onChange, fingerprintDirs(p.dirs))
}

func (p *MtimePoller) loop(onChange func(), prev string) {
	defer close(p.doneCh)
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
			cur := fingerprintDirs(p.dirs)
			if cur != prev {
				prev = cur
				onChange()
			}
		}
	}
}

func (p *MtimePoller) Stop() {
	if p == nil {
		return
	}
	p.stopOnce.Do(func() { close(p.stopCh) })
	if p.started.Load() {
		<-p.doneCh
	}
}

func fingerprintDirs(dirs []string) string {
	var b strings.Builder
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			b.WriteString(dir)
			b.WriteByte('!')
			b.WriteString(err.Error())
			b.WriteByte(';')
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
				continue
			}
			info, ierr := e.Info()
			if ierr != nil {
				continue
			}
			b.WriteString(dir)
			b.WriteByte('/')
			b.WriteString(e.Name())
			b.WriteByte('@')
			b.WriteString(info.ModTime().UTC().Format(time.RFC3339Nano))
			b.WriteByte('#')
			b.WriteString(itoa64(info.Size()))
			b.WriteByte(';')
		}
	}
	return b.String()
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func SnapshotRulesMtimes(dirs []string) int64 {
	var newest int64
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
				continue
			}
			info, ierr := e.Info()
			if ierr != nil {
				continue
			}
			ms := info.ModTime().UnixMilli()
			if ms > newest {
				newest = ms
			}
		}
	}
	return newest
}
