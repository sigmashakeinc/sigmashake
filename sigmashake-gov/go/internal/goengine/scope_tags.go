package goengine

import (
	"encoding/json"
	"strings"
)

const tagPathReal = "path:real"

type PathRealMode uint8

const (
	PathRealOn PathRealMode = iota
	PathRealOff
)

func (e *Engine) SetPathRealMode(m PathRealMode) {
	e.pathRealOff.Store(m == PathRealOff)
}

func hasTag(tags *string, tag string) bool {
	if tags == nil || *tags == "" {
		return false
	}
	var list []string
	if json.Unmarshal([]byte(*tags), &list) != nil {
		return false
	}
	for _, t := range list {
		if strings.TrimSpace(t) == tag {
			return true
		}
	}
	return false
}

func applyPathReal(ir *IndexRule, tags *string) {
	if !hasTag(tags, tagPathReal) || !allRestrictive(ir) {
		return
	}
	n, mask := movePathReal(ir)
	ir.pathReal = n > 0
	ir.pathRealMask = mask
}

func movePathReal(ir *IndexRule) (int, uint8) {
	if ir.Branches == nil {
		return moveWritePaths(ir.Groups, ir.capMask())
	}
	n := 0
	var mask uint8
	for i := range ir.Branches {
		moved, m := moveWritePaths(ir.Branches[i].Groups, ir.Branches[i].CapMask)
		n += moved
		mask |= m
	}
	return n, mask
}

func moveWritePaths(groups []IndexGroup, capMask uint8) (int, uint8) {
	if capMask&(1<<CapWrite) == 0 {
		return 0, 0
	}
	n := rewriteNegatedPaths(groups)
	if n == 0 {
		return 0, 0
	}
	return n, capMask
}

func allRestrictive(ir *IndexRule) bool {
	if ir.Branches == nil {
		return !isPermissiveDecision(ir.Decision)
	}
	for i := range ir.Branches {
		if isPermissiveDecision(ir.Branches[i].Decision) {
			return false
		}
	}
	return true
}

func rewriteNegatedPaths(groups []IndexGroup) int {
	n := 0
	for i := range groups {
		for j := range groups[i].Conditions {
			if c := &groups[i].Conditions[j]; c.Negate && c.Field == FieldPath {
				c.Field = FieldPathReal
				n++
			}
		}
	}
	return n
}
