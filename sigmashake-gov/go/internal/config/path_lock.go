package config

func WithPathLock(path string, fn func() error) error {
	release, err := pathLockExclusive(path)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}
