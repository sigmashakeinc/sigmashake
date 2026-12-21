package store

import "time"

const (
	renameTries = 6
	renameWait  = 10 * time.Millisecond
)

func renameWithRetry(from, to string, rename func(string, string) error, transient func(error) bool, sleep func(time.Duration)) error {
	wait := renameWait
	var err error
	for i := 0; i < renameTries; i++ {
		if err = rename(from, to); err == nil || !transient(err) {
			return err
		}
		if i < renameTries-1 {
			sleep(wait)
			wait *= 2
		}
	}
	return err
}
