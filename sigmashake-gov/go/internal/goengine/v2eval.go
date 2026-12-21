package goengine

func ruleMatchBranch(
	r *IndexRule,
	capability uint8,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
) (matched bool, branch int, totalFS uint64, failSecure bool) {
	if r.Branches == nil {
		matched, totalFS, failSecure = ruleMatchesDetail(r, fields, customFields, cache)
		return matched, 0, totalFS, failSecure
	}
	for bi := range r.Branches {
		b := &r.Branches[bi]
		ok, fs, groupFS := groupsMatchDetail(b.Groups, !isPermissiveDecision(b.Decision), fields, customFields, cache)
		totalFS += fs
		if !ok {
			continue
		}
		if b.CapMask&(1<<capability) == 0 {
			return false, 0, totalFS, false
		}
		return true, bi + 1, totalFS, groupFS
	}
	return false, 0, totalFS, false
}

func branchDecision(r *IndexRule, branch int) int {
	if branch > 0 {
		return r.Branches[branch-1].Decision
	}
	return r.Decision
}

func askOnly(r *IndexRule) bool {
	if r.Branches == nil {
		return r.Decision == DecisionAsk
	}
	for i := range r.Branches {
		if r.Branches[i].Decision != DecisionAsk {
			return false
		}
	}
	return true
}
