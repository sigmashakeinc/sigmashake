package rules

func ownedOperatorTag(op string) (int, bool) {
	switch op {
	case "OWNED_EGRESS":
		return 15, true
	case "OWNED_EGRESS_PIPE_SHELL":
		return 16, true
	}
	return 0, false
}
