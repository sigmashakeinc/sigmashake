//go:build !linux && !darwin

package proc

func CwdUnder(root string) (bool, error) {
	return false, ErrUnsupported
}

func takeSnapshot() (*Snapshot, error) {
	return nil, ErrUnsupported
}

func takeOpenSnapshot() (*Snapshot, error) {
	return nil, ErrUnsupported
}
