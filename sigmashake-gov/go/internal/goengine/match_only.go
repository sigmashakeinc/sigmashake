package goengine

func (e *Engine) MatchOnly(req EvalRequest) (resp EvalResponse, ok bool) {
	if requestTooLarge(req) {
		return EvalResponse{}, false
	}
	fields := ExtractFields(req.Tool, req.Input)
	if fields.PathOverflow {
		return EvalResponse{}, false
	}
	e.mu.RLock()
	idx := e.index
	e.mu.RUnlock()
	if idx == nil {
		return EvalResponse{Matched: false}, true
	}
	capability := ClassifyCapability(req.Tool)
	if idx.pathRealCaps&(1<<capability) != 0 {
		return EvalResponse{}, false
	}
	call := &matchCall{idx: idx, capability: capability, fields: fields.FieldArray(),
		pathValues: fields.PathValues, customFields: extractCustomFieldsFor(idx, req.Input), cache: e.cacheOrDefault()}
	result, relaxed := e.matchRules(call, nil)
	if result.RuleIdx < 0 {
		return EvalResponse{Matched: false, FailSecureCount: result.FailSecureCount}, true
	}
	return ruleMatchResponse(result, relaxed), true
}
