//go:build !linux

package bookmarks

import "errors"

func OpenSessionDocs() (Docs, error) {
	return nil, errors.New("the Documents portal exists on Linux only")
}
