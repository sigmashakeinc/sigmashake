package engine

import "encoding/json"

type RuleMeta struct {
	Message string `json:"message,omitempty"`

	Substitute json.RawMessage `json:"substitute,omitempty"`

	Run json.RawMessage `json:"run,omitempty"`

	Webhook string `json:"webhook,omitempty"`
}

type evalReadyLine struct {
	ID string `json:"id"`
	OK bool   `json:"ok"`
}

type loadRulesReq struct {
	Type          string     `json:"type"`
	ID            string     `json:"id"`
	WireBytes     string     `json:"wire_bytes"`
	StrTableStart int        `json:"str_table_start"`
	RuleMeta      []RuleMeta `json:"rule_meta"`
	CoversAll     bool       `json:"covers_all"`
}

type loadRulesResp struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Loaded int    `json:"loaded,omitempty"`
	Error  string `json:"error,omitempty"`
}

type evalReq struct {
	Type string       `json:"type"`
	ID   string       `json:"id"`
	Call evalCallBody `json:"call"`
	Opts evalOpts     `json:"opts"`
}

type evalCallBody struct {
	Tool  string          `json:"tool"`
	Input json.RawMessage `json:"input"`
	PID   int             `json:"pid"`
}

type evalOpts struct {
	RuleWriteEnforcement bool `json:"rule_write_enforcement"`
}

type evalResp struct {
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Error  string          `json:"error,omitempty"`
	Result *evalResultWire `json:"result,omitempty"`
}

type evalResultWire struct {
	Decision       string          `json:"decision"`
	RuleID         string          `json:"rule_id"`
	Reason         string          `json:"reason,omitempty"`
	MatchedPattern string          `json:"matched_pattern,omitempty"`
	Substitute     json.RawMessage `json:"substitute,omitempty"`
	Run            json.RawMessage `json:"run,omitempty"`
	Webhook        string          `json:"webhook,omitempty"`
}

type shutdownReq struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`
}

type AuditEntry struct {
	Tool          string          `json:"tool"`
	Input         json.RawMessage `json:"input"`
	RuleID        string          `json:"ruleId,omitempty"`
	Decision      string          `json:"decision"`
	DurationNs    int64           `json:"durationNs"`
	Source        string          `json:"source"`
	Client        string          `json:"client,omitempty"`
	SessionID     string          `json:"sessionId,omitempty"`
	UserID        string          `json:"userId,omitempty"`
	Adapter       string          `json:"adapter,omitempty"`
	Reason        string          `json:"reason,omitempty"`
	ID            string          `json:"id,omitempty"`
	Ts            int64           `json:"ts,omitempty"`
	InputPrepared bool            `json:"-"`
	YieldToID     string          `json:"-"`
}
