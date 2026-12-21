//go:build !unix && !windows

package rulesync

func candidateTrustedOS(candidate string) bool {
	return !rootLevelCandidate(candidate)
}

func refusalReason(candidate string) string {
	if rootLevelCandidate(candidate) {
		return candidate + " is at the root of a volume, which any local user can create"
	}
	return ""
}

func sharedWritableDir(string) bool { return false }
