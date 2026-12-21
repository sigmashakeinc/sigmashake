package cli

import (
	"encoding/json"
	"os"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/sigmashakeinc/ssg-go/internal/toolresult"
)

var (
	postEvalOpenDB  = db.Open
	postEvalNewUUID = lifecycleNewUUID
)

func postEvalRecordOutcome(parsed map[string]json.RawMessage, toolName, rawInput string) {
	defer func() { _ = recover() }()
	if server.LaunchKindOf(toolName, rawInput) != server.LaunchKindTest {
		return
	}
	hook := postEvalHookEvent(parsed)
	if hook == "" {
		return
	}
	outcome := toolresult.Derive(hook, parsed, toolresult.PolicyFor(lifecycleClient()),
		os.Getenv("CLAUDE_CODE_VERSION"))
	if outcome == "" {
		return
	}
	input, ok := toolresult.Encode(toolresult.KindTest, outcome, hook)
	if !ok {
		return
	}
	sessionID := lifecycleStrField(parsed, "session_id", "sessionId")
	lifecycleWriteAuditRowID(postEvalRowID(parsed), input, sessionID)
}

func postEvalHookEvent(parsed map[string]json.RawMessage) string {
	event := lifecycleStrField(parsed, "hook_event_name", "hookEventName")
	if event == toolresult.HookPost || event == toolresult.HookPostFailure {
		return event
	}
	return ""
}

func postEvalRowID(parsed map[string]json.RawMessage) string {
	tuid := lifecycleStrField(parsed, "tool_use_id", "toolUseId")
	if toolresult.ValidToolUseID(tuid) {
		return toolresult.RowID(tuid)
	}
	return postEvalNewUUID()
}
