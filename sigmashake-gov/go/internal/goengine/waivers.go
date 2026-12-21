package goengine

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const sealedKernelSource = "ssg:sealed-kernel"

type IndexWaiver struct {
	ID        string
	ExpiresAt int64
	Groups    []IndexGroup
}

var waiverNowMs = func() int64 { return time.Now().UnixMilli() }

func RuleWaivable(r db.Rule) bool {
	if strings.HasPrefix(r.ID, "ssg_kernel_") || strings.HasPrefix(r.ID, "ssg_self_preservation") {
		return false
	}
	if r.SourceFile != nil && *r.SourceFile == sealedKernelSource {
		return false
	}
	return true
}

func hasExceptionsJSON(r db.Rule) bool {
	if r.ExceptionsJSON == nil {
		return false
	}
	switch strings.TrimSpace(*r.ExceptionsJSON) {
	case "", "[]", "null":
		return false
	}
	return true
}

func decodeWaivers(r db.Rule) []IndexWaiver {
	if !hasExceptionsJSON(r) || !RuleWaivable(r) {
		return nil
	}
	var raw []decodeWaiversRaw
	if err := json.Unmarshal([]byte(*r.ExceptionsJSON), &raw); err != nil {
		return nil
	}
	out := make([]IndexWaiver, 0, len(raw))
	for _, ex := range raw {
		if w, ok := decodeWaiversEntry(ex); ok {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type decodeWaiversRaw struct {
	ID        string                  `json:"id"`
	ExpiresAt *int64                  `json:"expires_at"`
	Groups    []decodeWaiversRawGroup `json:"groups"`
}

type decodeWaiversRawGroup struct {
	Conditions []struct {
		Field    string `json:"field"`
		Operator string `json:"operator"`
		Value    string `json:"value"`
		Negate   bool   `json:"negate"`
	} `json:"conditions"`
}

func decodeWaiversEntry(ex decodeWaiversRaw) (IndexWaiver, bool) {
	w := IndexWaiver{ID: ex.ID}
	if ex.ExpiresAt != nil {
		if *ex.ExpiresAt <= 0 {
			return w, false
		}
		w.ExpiresAt = *ex.ExpiresAt
	}
	for _, g := range ex.Groups {
		if len(g.Conditions) == 0 {
			return w, false
		}
		ig, ok := decodeWaiversGroup(g)
		if !ok {
			return w, false
		}
		w.Groups = append(w.Groups, ig)
	}
	return w, true
}

func decodeWaiversGroup(g decodeWaiversRawGroup) (IndexGroup, bool) {
	ig := IndexGroup{}
	for _, c := range g.Conditions {
		op := opNameToInt(c.Operator)
		if op == 0xFF || isDataOp(op) || isOwnedOp(op) || !knownField(c.Field) {
			return ig, false
		}
		field, key := fieldNameToInt(c.Field)
		ig.Conditions = append(ig.Conditions, IndexCondition{
			Field:     field,
			Operator:  op,
			Negate:    c.Negate,
			Value:     c.Value,
			CustomKey: key,
		})
	}
	return ig, true
}

func ruleWaived(
	r *IndexRule,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
) bool {
	now := waiverNowMs()
	for i := range r.Waivers {
		w := &r.Waivers[i]
		if w.ExpiresAt != 0 && w.ExpiresAt <= now {
			continue
		}
		if len(w.Groups) == 0 {
			return true
		}
		for gi := range w.Groups {
			if waiverGroupMatches(&w.Groups[gi], fields, customFields, cache) {
				return true
			}
		}
	}
	return false
}

func waiverGroupMatches(
	g *IndexGroup,
	fields [NumFields]string,
	customFields map[string]string,
	cache RegexCache,
) bool {
	for j := range g.Conditions {
		c := &g.Conditions[j]
		var fieldVal string
		if c.Field < NumFields {
			fieldVal = fields[c.Field]
		} else if c.Field == FieldCustomByte && c.CustomKey != "" && customFields != nil {
			fieldVal = customFields[c.CustomKey]
		}
		res, fs := MatchCondition(c.Operator, fieldVal, c.Value, c.Negate, cache)
		if res != MatchTrue || fs != 0 {
			return false
		}
	}
	return true
}
