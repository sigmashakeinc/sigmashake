package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/sigmashakeinc/ssg-go/internal/cli"
	"github.com/sigmashakeinc/ssg-go/internal/earlyprocs"
	"github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/termcheck"
	"github.com/spf13/cobra"
)

var osExit = os.Exit
var hookRunEval = func(opts hook.EvalOptions) int {
	hook.RunEval(opts)
	fmt.Fprintln(os.Stderr, "ssg hook eval: internal error: hook returned unexpectedly")
	return 1
}

var restoreProcs = earlyprocs.Restore

func shortCommandArgs(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "hook", "help", "completion", "__complete", "__completeNoDesc":
		return true
	case "--version", "-v", "--help", "-h", "--build-info":
		return len(args) == 1
	}
	return false
}

func restoreProcsUnlessShort(args []string) {
	if len(args) > 0 && args[0] == "hook" {
		return
	}
	envSet := os.Getenv("GOMAXPROCS") != ""
	if !envSet && shortCommandArgs(args) {
		return
	}
	restoreProcs(envSet)
}

func main() {
	restoreProcsUnlessShort(os.Args[1:])
	applyShortMaxProcs(os.Args[1:])
	if len(os.Args) == 2 && os.Args[1] == "--build-info" {
		fmt.Println(cli.CurrentBuildInfo().Line())
		osExit(0)
		return
	}
	if handled, code := tryRunHookFastPath(os.Args[1:]); handled {
		osExit(code)
		return
	}
	osExit(cli.Execute())
}

var hookFastPaths = map[string]func(rest []string) (bool, int){
	"eval":          runHookEvalFast,
	"post-eval":     lifecycleFastPath("post-eval"),
	"health":        lifecycleFastPath("health"),
	"session-start": lifecycleFastPath("session-start"),
	"session-end":   lifecycleFastPath("session-end"),
	"stop":          lifecycleFastPath("stop"),
	"subagent-stop": lifecycleFastPath("subagent-stop"),
	"pre-compact":   lifecycleFastPath("pre-compact"),
}

var hookCobraOnlyEvents = []string{
	"antigravity",
	"claude-state",
	"codex",
	"copilot",
	"cursor",
	"grok",
	"grok-bot",
	"opencode",
}

var stdinIsTerminal = func() bool { return termcheck.ReaderIsTerminal(os.Stdin) }

var runLifecycleCmd = func(c *cobra.Command, args []string) { c.Run(c, args) }

func tryRunHookFastPath(args []string) (bool, int) {
	if len(args) < 2 || args[0] != "hook" {
		return false, 0
	}
	run, ok := hookFastPaths[args[1]]
	if !ok {
		return false, 0
	}
	for _, arg := range args[2:] {
		if arg == "--help" || arg == "-h" {
			return false, 0
		}
	}
	return run(args[2:])
}

func lifecycleFastPath(name string) func(rest []string) (bool, int) {
	return func(rest []string) (bool, int) {
		if stdinIsTerminal() {
			return false, 0
		}
		cmd := cli.HookLifecycleChild(name)
		if cmd == nil {
			return false, 0
		}
		if err := cmd.ParseFlags(rest); err != nil || cmd.Flags().NArg() != 0 {
			return false, 0
		}
		runLifecycleCmd(cmd, nil)
		return true, 0
	}
}

func runHookEvalFast(rest []string) (bool, int) {
	var (
		opts       hook.EvalOptions
		askTimeout string
	)
	fs := flag.NewFlagSet("ssg hook eval", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&opts.AskMode, "ask_mode", "", "ASK handler: native|tty|dashboard (default from config)")
	fs.StringVar(&opts.AskFallback, "ask_fallback", "",
		"decision when the ASK channel is unreachable: allow|deny (default from config, fail-closed \"deny\" if unset)")
	fs.StringVar(&askTimeout, "ask_timeout", "", "milliseconds to wait for human approval")
	fs.BoolVar(&opts.Verbose, "verbose", false, "verbose stderr logging")
	fs.BoolVar(&opts.JSON, "json", false, "emit a single JSON verdict line; exit 0 for allow/log/shadow, 2 for block/force, and — for ask — 2 by default (resolved via the dashboard/ask_fallback) or 3 with --defer_ask (returned unresolved)")
	fs.BoolVar(&opts.DeferAsk, "defer_ask", false, "with --json: emit an unresolved ASK verdict as {\"decision\":\"ask\"} with exit 3 instead of resolving it via the dashboard/ask_fallback — only for callers that own an interactive approval prompt (the governed terminal). Flag-only; no config or env equivalent.")
	if err := fs.Parse(rest); err != nil {
		return true, 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "ssg hook eval: unexpected argument %q\n", fs.Arg(0))
		return true, 1
	}
	_ = askTimeout

	return true, hookRunEval(opts)
}
