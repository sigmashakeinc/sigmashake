package serialize

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
)

const (
	severityError   = 0
	severityWarning = 1
	severityInfo    = 2
)

const (
	decisionAllow  = 0
	decisionBlock  = 1
	decisionLog    = 2
	decisionShadow = 3
	decisionAsk    = 4
	decisionForce  = 5
)

const (
	targetExecution = 0
	targetRead      = 1
	targetWrite     = 2
	targetEdit      = 3
	targetSearch    = 4
	targetAgent     = 5
	targetNetwork   = 6
	targetAny       = 7
)

const (
	fieldCommand    = 0
	fieldPath       = 1
	fieldContent    = 2
	fieldTool       = 3
	fieldCustomByte = 0xFE
)

const (
	opContains     = 0
	opGlob         = 1
	opRegex        = 2
	opStartsWith   = 3
	opEndsWith     = 4
	opEquals       = 5
	opWord         = 6
	opLineContains = 7
	opLineRegex    = 8
)

const (
	maxGroupsPerRule      = 16
	maxConditionsPerGroup = 8
)

const MaxConditionsPerGroup = maxConditionsPerGroup

func severityIndex(s string) int {
	switch s {
	case "error":
		return severityError
	case "warning":
		return severityWarning
	case "info":
		return severityInfo
	}
	return -1
}

func decisionIndex(s string) int {
	switch s {
	case "allow":
		return decisionAllow
	case "block":
		return decisionBlock
	case "log":
		return decisionLog
	case "shadow":
		return decisionShadow
	case "ask":
		return decisionAsk
	case "force":
		return decisionForce
	}
	return -1
}

func targetIndex(s string) int {
	switch s {
	case "execution":
		return targetExecution
	case "read":
		return targetRead
	case "write":
		return targetWrite
	case "edit":
		return targetEdit
	case "search":
		return targetSearch
	case "agent":
		return targetAgent
	case "network":
		return targetNetwork
	case "any":
		return targetAny
	}
	return -1
}

func fieldIndex(s string) int {
	switch s {
	case "command":
		return fieldCommand
	case "path":
		return fieldPath
	case "content":
		return fieldContent
	case "tool":
		return fieldTool
	}
	return -1
}

func operatorIndex(s string) int {
	switch s {
	case "CONTAINS":
		return opContains
	case "GLOB":
		return opGlob
	case "REGEX":
		return opRegex
	case "STARTS_WITH":
		return opStartsWith
	case "ENDS_WITH":
		return opEndsWith
	case "EQUALS":
		return opEquals
	case "WORD":
		return opWord
	case "LINE_CONTAINS":
		return opLineContains
	case "LINE_REGEX":
		return opLineRegex
	}
	return -1
}

type wireCondition struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	Negate   bool   `json:"negate"`
}

type wireGroup struct {
	Conditions []wireCondition `json:"conditions"`
	Branch     *struct{}       `json:"branch,omitempty"`
}

func isNativeCompatible(r db.Rule, groups []wireGroup) bool {
	return nativeCompatExceptGroupCap(r, groups) && len(groups) <= maxGroupsPerRule
}

func nativeCompatExceptGroupCap(r db.Rule, groups []wireGroup) bool {
	if r.Enabled == 0 {
		return false
	}
	if severityIndex(r.Severity) < 0 {
		return false
	}
	if decisionIndex(r.Decision) < 0 {
		return false
	}
	if targetIndex(r.Target) < 0 {
		return false
	}
	for _, g := range groups {
		if !groupNativeCompatible(g) {
			return false
		}
	}
	return true
}

func groupNativeCompatible(g wireGroup) bool {
	if g.Branch != nil || len(g.Conditions) > maxConditionsPerGroup {
		return false
	}
	for _, c := range g.Conditions {
		if !conditionNativeCompatible(c) {
			return false
		}
	}
	return true
}

func conditionNativeCompatible(c wireCondition) bool {
	if key, ok := strings.CutPrefix(c.Field, "input."); ok {
		if len(key) == 0 || len(key) > 255 {
			return false
		}
	} else if fieldIndex(c.Field) < 0 {
		return false
	}
	return operatorIndex(c.Operator) >= 0
}

func BuildWire(rules []db.Rule) (wireBytes []byte, strTableStart int, ruleMeta []engine.RuleMeta, coversAll bool, err error) {
	parsed, excluded, err := parseWireRules(rules)
	if err != nil {
		return nil, 0, nil, false, err
	}

	coversAll = excluded == 0

	wireBytes, strTableStart = serializeRules(parsed)

	ruleMeta = make([]engine.RuleMeta, len(parsed))
	for i, p := range parsed {
		ruleMeta[i] = wireRuleMeta(p.rule)
	}

	return wireBytes, strTableStart, ruleMeta, coversAll, nil
}

func parseWireRules(rules []db.Rule) (parsed []parsedRule, excluded int, err error) {
	parsed = make([]parsedRule, 0, len(rules))
	for _, r := range rules {
		if r.Enabled == 0 {
			continue
		}
		var groups []wireGroup
		if r.Groups != "" && r.Groups != "[]" {
			if jsonErr := json.Unmarshal([]byte(r.Groups), &groups); jsonErr != nil {
				return nil, 0, fmt.Errorf("serialize: rule %q: unmarshal groups: %w", r.ID, jsonErr)
			}
		}
		if !nativeCompatExceptGroupCap(r, groups) {
			excluded++
			continue
		}
		parsed = appendSplitRule(parsed, r, groups)
	}
	return parsed, excluded, nil
}

func appendSplitRule(parsed []parsedRule, r db.Rule, groups []wireGroup) []parsedRule {
	if len(groups) <= maxGroupsPerRule {
		return append(parsed, parsedRule{rule: r, groups: groups})
	}
	for start := 0; start < len(groups); start += maxGroupsPerRule {
		end := start + maxGroupsPerRule
		if end > len(groups) {
			end = len(groups)
		}
		parsed = append(parsed, parsedRule{rule: r, groups: groups[start:end]})
	}
	return parsed
}

func wireRuleMeta(rule db.Rule) engine.RuleMeta {
	meta := engine.RuleMeta{}
	if rule.Message != "" {
		meta.Message = rule.Message
	}
	if rule.Substitute != nil && *rule.Substitute != "" {
		meta.Substitute = substituteJSON(*rule.Substitute)
	}
	return meta
}

func substituteJSON(sub string) json.RawMessage {
	if json.Valid([]byte(sub)) {
		return json.RawMessage(sub)
	}
	if encoded, err := json.Marshal(sub); err == nil {
		return json.RawMessage(encoded)
	}
	return nil
}

func ExcludedRuleIDs(rules []db.Rule) []string {
	var excluded []string
	for _, r := range rules {
		if r.Enabled == 0 {
			continue
		}
		var groups []wireGroup
		if r.Groups != "" && r.Groups != "[]" {
			if err := json.Unmarshal([]byte(r.Groups), &groups); err != nil {
				excluded = append(excluded, r.ID)
				continue
			}
		}
		if !nativeCompatExceptGroupCap(r, groups) {
			excluded = append(excluded, r.ID)
		}
	}
	return excluded
}

type parsedRule struct {
	rule   db.Rule
	groups []wireGroup
}

func serializeRules(rules []parsedRule) (buf []byte, strTableStart int) {

	chunks, condMetas, totalStrBytes := packConditionChunks(rules)

	ruleDataSize := wireRuleDataSize(rules)

	buf = make([]byte, 8+ruleDataSize+totalStrBytes)

	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(rules)))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(totalStrBytes))

	putRules(buf, 8, rules, condMetas)

	strTableStart = 8 + ruleDataSize
	strPos := strTableStart
	for _, chunk := range chunks {
		copy(buf[strPos:], chunk)
		strPos += len(chunk)
	}

	return buf, strTableStart
}

type wireCondMeta struct {
	valOff int
	valLen int
	keyLen int
}

func packConditionChunks(rules []parsedRule) (chunks [][]byte, condMetas []wireCondMeta, totalStrBytes int) {
	strOff := 0

	for _, pr := range rules {
		for _, g := range pr.groups {
			for _, c := range g.Conditions {
				var keyBytes []byte
				if strings.HasPrefix(c.Field, "input.") {
					keyBytes = []byte(c.Field[len("input."):])
				}
				valBytes := []byte(c.Value)
				keyLen := len(keyBytes)
				valLen := len(valBytes)

				chunk := make([]byte, keyLen+valLen)
				copy(chunk, keyBytes)
				copy(chunk[keyLen:], valBytes)
				chunks = append(chunks, chunk)

				condMetas = append(condMetas, wireCondMeta{
					valOff: strOff + keyLen,
					valLen: valLen,
					keyLen: keyLen,
				})
				strOff += keyLen + valLen
			}
		}
	}
	return chunks, condMetas, strOff
}

func wireRuleDataSize(rules []parsedRule) int {
	ruleDataSize := 0
	for _, pr := range rules {
		ruleDataSize += 12
		for _, g := range pr.groups {
			ruleDataSize += 1 + 12*len(g.Conditions)
		}
	}
	return ruleDataSize
}

func putRules(buf []byte, pos int, rules []parsedRule, condMetas []wireCondMeta) {
	condIdx := 0

	for _, pr := range rules {
		pos = putRuleHeader(buf, pos, pr)

		for _, g := range pr.groups {
			buf[pos] = uint8(len(g.Conditions))
			pos++

			for _, c := range g.Conditions {
				pos = putCondition(buf, pos, c, condMetas[condIdx])
				condIdx++
			}
		}
	}
}

func putRuleHeader(buf []byte, pos int, pr parsedRule) int {
	binary.LittleEndian.PutUint16(buf[pos:pos+2], 0)
	pos += 2
	binary.LittleEndian.PutUint16(buf[pos:pos+2], 0)
	pos += 2

	priority := pr.rule.Priority
	if priority < 0 {
		priority = 0
	} else if priority > 255 {
		priority = 255
	}
	buf[pos] = uint8(priority)
	pos++
	buf[pos] = uint8(severityIndex(pr.rule.Severity))
	pos++
	buf[pos] = uint8(decisionIndex(pr.rule.Decision))
	pos++
	buf[pos] = uint8(targetIndex(pr.rule.Target))
	pos++
	buf[pos] = uint8(len(pr.groups))
	pos++
	buf[pos] = 0
	pos++
	buf[pos] = 0
	pos++
	buf[pos] = 0
	pos++
	return pos
}

func putCondition(buf []byte, pos int, c wireCondition, cm wireCondMeta) int {

	if strings.HasPrefix(c.Field, "input.") {
		buf[pos] = fieldCustomByte
	} else {
		buf[pos] = uint8(fieldIndex(c.Field))
	}
	pos++

	buf[pos] = uint8(operatorIndex(c.Operator))
	pos++

	if c.Negate {
		buf[pos] = 1
	} else {
		buf[pos] = 0
	}
	pos++

	buf[pos] = uint8(cm.keyLen)
	pos++

	binary.LittleEndian.PutUint32(buf[pos:pos+4], uint32(cm.valOff))
	pos += 4

	binary.LittleEndian.PutUint32(buf[pos:pos+4], uint32(cm.valLen))
	pos += 4
	return pos
}
