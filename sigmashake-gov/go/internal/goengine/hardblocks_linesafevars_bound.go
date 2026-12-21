package goengine

const (
	safeVarValueMax  = 4096
	safeVarGrowthMax = 64 * 1024
)

type safeVarBudget struct {
	limit  int
	growth int
	full   bool
	capped map[string]bool
}

func lineSafeVarsW(parsed []shWord) ([]map[string]safeVar, map[string]bool) {
	return lineSafeVarsWB(parsed, nil)
}

func lineSafeVarsCapped(parsed []shWord) ([]map[string]safeVar, map[string]bool) {
	b := &safeVarBudget{}
	out, _ := lineSafeVarsWB(parsed, b)
	return out, b.capped
}

func (b *safeVarBudget) start() *safeVarBudget {
	if b == nil {
		b = &safeVarBudget{}
	}
	b.limit = safeVarValueMax
	return b
}

func (b *safeVarBudget) fits(name, raw string, vars map[string]safeVar) bool {
	size, self := len(raw), 0
	for i := 0; i < len(raw); i++ {
		if raw[i] != '$' {
			continue
		}
		ref, end, ok := expandKnownVarsRef(raw, i)
		if !ok {
			continue
		}
		if ref == name {
			self++
		}
		if v, known := vars[ref]; known {
			size += len(v.val)
		} else if ref == "HOME" {
			size += len(primaryHome())
		}
		size -= end - i
		i = end - 1
	}
	ok := self <= 1 && size <= b.limit
	if grow := size - len(raw); ok && grow > 0 {
		if b.full || b.growth+grow > safeVarGrowthMax {
			b.full = true
			ok = false
		} else {
			b.growth += grow
		}
	}
	if !ok {
		if b.capped == nil {
			b.capped = map[string]bool{}
		}
		b.capped[name] = true
	}
	return ok
}
