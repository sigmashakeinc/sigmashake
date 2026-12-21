package goengine

import "github.com/sigmashakeinc/ssg-go/internal/ownedegress"

func ownedOpNameToInt(name string) uint8 {
	switch name {
	case "OWNED_EGRESS":
		return OpOwnedEgress
	case "OWNED_EGRESS_PIPE_SHELL":
		return OpOwnedEgressPipeShell
	}
	return 0xFF
}

func matchOwned(op uint8, haystack, needle string) (MatchResult, bool) {
	switch op {
	case OpOwnedEgress:
		return boolResult(ownedegress.Match(haystack, needle)), false
	case OpOwnedEgressPipeShell:
		return boolResult(ownedegress.MatchPipeShell(haystack, needle)), false
	}
	return MatchFalse, false
}
