//go:build !ssgprivate

package server

import "context"

func termBoardBaseURL() string {
	return ""
}

func fetchTermBoardAsync(_ context.Context, _ string) <-chan termBoardResult {
	ch := make(chan termBoardResult, 1)
	ch <- termBoardResult{work: []terminalHostsWorkJSON{}}
	return ch
}
