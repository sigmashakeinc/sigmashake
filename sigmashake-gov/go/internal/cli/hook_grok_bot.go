package cli

import (
	"encoding/json"
	"os"

	hookruntime "github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

const grokBotMaxStdinBytes = 1 << 20

func newHookGrokBotCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "grok-bot",
		Short: "Grok Bot / unhooked-agent PreToolUse hook — eval before Shell, CopyFromBox, Write, browser",
		Long: "Called by Grok Bot (Cursor-hosted, no Claude PreToolUse) and generic unhooked agents. " +
			"Reads {tool,input} (or Cursor/Claude/Grok envelopes) from stdin, maps CopyFromBox/" +
			"CopyToBox dest paths onto write, evaluates against SSG rules, and emits " +
			"{decision:allow|deny|ask,reason?} with exit 2 on deny. Fail-closed.",
		Args: cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			runGrokBotHook()
		},
	}
}

func runGrokBotHook() {
	if os.Getenv("SSG_CLIENT") == "" {
		_ = os.Setenv("SSG_CLIENT", "grok-bot")
	}
	failOpen := os.Getenv("SSG_HOOK_FAIL_OPEN") == "1"

	raw, ok := grokReadHookInput(grokBotMaxStdinBytes, failOpen)
	if !ok {
		return
	}

	tool, input, sessionID, ok := grokBotNormalize(raw)
	if !ok {
		grokDenyUnlessFailOpen(failOpen, "[ssg] could not parse the Grok Bot hook payload")
		return
	}

	input = hookruntime.GrokBotMapDestPath(tool, input)
	aliased := hookruntime.GrokBotAliasTool(tool)

	res, evalOK, _ := hookruntime.EvalWithFallback(&wire.Request{
		Tool:      aliased,
		Input:     input,
		PID:       os.Getppid(),
		Client:    "grok-bot",
		SessionID: sessionID,
	}, hookruntime.EvalOptions{Client: "grok-bot"})
	if !evalOK {
		grokDenyUnlessFailOpen(failOpen, "[ssg] evaluation failed")
		return
	}

	grokEmitDecision(res, aliased, input, sessionID)
}

func grokBotNormalize(raw []byte) (tool string, input json.RawMessage, sessionID string, ok bool) {
	event, t, in, sid, cursorOK := cursorNormalize(raw)
	_ = event
	if cursorOK && t != "" {
		if sid == "" {
			_, _, sid, _, _ = grokNormalize(raw)
		}
		return t, in, sid, true
	}
	t, in, sid, _, grokOK := grokNormalize(raw)
	return t, in, sid, grokOK
}
