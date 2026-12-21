//go:build !linux

package rulewatch

type Watcher struct{}

func New(dir string) (*Watcher, error) {
	return nil, ErrUnsupported
}

func (w *Watcher) Start(onEvent func()) {}

func (w *Watcher) Stop() {}
