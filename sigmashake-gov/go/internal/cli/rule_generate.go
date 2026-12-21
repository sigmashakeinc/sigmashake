package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/govguard"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/spf13/cobra"
)

var ruleGenerateManifestNames = []string{
	"package.json", "go.mod", "requirements.txt", "pyproject.toml", "Cargo.toml", "Dockerfile",
}

func newRuleGenerateCmd() *cobra.Command {
	var (
		intent      string
		stack       bool
		jsonOut     bool
		write       bool
		maxAttempts int
	)

	cmd := &cobra.Command{
		Use:   "generate [manifest ...]",
		Short: "AI-assisted, self-validating rule generation",
		Long: `ssg rule generate — AI-assisted, self-validating rule authoring.

Every candidate is run through the SAME parser the daemon ships (byte-identical
grammar) plus a catastrophic-regex safety gate before it is ever shown to you;
an invalid or unsafe candidate is automatically repaired by re-prompting with
the validation errors, up to --max-attempts times. Every generated rule carries
a comment explaining why it was proposed.

Two modes (pick exactly one):
  --intent "<text>"     Natural-language description of the guardrail you want.
  --stack [path ...]    Parse your project's manifests (package.json, go.mod,
                         requirements.txt, pyproject.toml, Cargo.toml, Dockerfile)
                         and propose guardrails for the risks they reveal. With
                         no paths given, auto-detects manifests in the current
                         directory.

This command is optional. It calls a generation service that you name in
SSG_BUILD_API_URL and needs an API key in SSG_API_KEY. With no URL it makes no request. Without a key, write rules by hand with ssg new. Local
governance never needs this command.`,
		RunE: func(_ *cobra.Command, args []string) error {
			return runRuleGenerate(intent, stack, args, jsonOut, write, maxAttempts)
		},
	}

	f := cmd.Flags()
	f.StringVar(&intent, "intent", "", "natural-language description of the guardrail to generate")
	f.BoolVar(&stack, "stack", false, "analyze project manifests and propose guardrails for detected risks")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&write, "write", false, "write the generated rule(s) into the project rules dir")
	f.IntVar(&maxAttempts, "max-attempts", 3, "repair-loop cap: how many times to re-prompt on validation failure")
	return cmd
}

func runRuleGenerate(intent string, stack bool, manifestArgs []string, jsonOut, write bool, maxAttempts int) error {
	intent = strings.TrimSpace(intent)
	if !ruleGenerateArgsOK(intent, stack, maxAttempts) {
		return nil
	}

	if govguard.BuildAPIRejected() {
		ruleEmitJSONErr("SSG_BUILD_API_URL is set but not usable. Use an https URL with no credentials, or an http URL on a loopback host. " +
			"Local governance is not affected.")
		osExit(1)
		return nil
	}

	if govguard.BuildAPIBase() == "" {
		ruleEmitJSONErr("AI rule generation is not configured. Set SSG_BUILD_API_URL to a generation service URL and SSG_API_KEY to its key, or write the rule by hand with `ssg new`. " +
			"Local governance is not affected.")
		osExit(1)
		return nil
	}

	token, err := ruleGenerateCredential()
	if err != nil || strings.TrimSpace(token) == "" {
		ruleEmitJSONErr("AI rule generation needs a hosted service that is not available. Set SSG_API_KEY, or write the rule by hand with `ssg new`. " +
			"Local governance is not affected.")
		osExit(1)
		return nil
	}

	model := rulechain.NewProxyModel(ruleGenerateCredential)
	ctx := context.Background()
	tr := rulechain.NewTrace()

	out, runErr, proceed := ruleGenerateInvokeChain(ctx, model, tr, intent, stack, manifestArgs, maxAttempts)
	if !proceed {
		return nil
	}

	if runErr != nil {
		ruleGenerateReportRunErr(jsonOut, runErr, tr)
		osExit(1)
		return nil
	}

	rulesText, ok := out.(string)
	if !ok || strings.TrimSpace(rulesText) == "" {
		ruleEmitJSONErr("rule generate: chain produced no rules text")
		osExit(2)
		return nil
	}

	if !write {
		ruleGeneratePrintPreview(jsonOut, rulesText, tr)
		return nil
	}

	ruleGenerateWriteOut(stack, rulesText, jsonOut, tr)
	return nil
}

func ruleGenerateReportRunErr(jsonOut bool, runErr error, tr *rulechain.Trace) {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"ok": false, "error": runErr.Error(), "trace": tr.Entries(),
		})
		fmt.Println(string(b))
		return
	}
	ruleEmitJSONErr(runErr.Error())
}

func ruleGeneratePrintPreview(jsonOut bool, rulesText string, tr *rulechain.Trace) {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": true, "rules": rulesText, "trace": tr.Entries()})
		fmt.Println(string(b))
		return
	}
	fmt.Println(rulesText)
}

func ruleGenerateArgsOK(intent string, stack bool, maxAttempts int) bool {
	switch {
	case intent != "" && stack:
		ruleEmitJSONErr("--intent and --stack are mutually exclusive")
		osExit(1)
		return false
	case intent == "" && !stack:
		ruleEmitJSONErr(`specify --intent "<text>" or --stack`)
		osExit(1)
		return false
	}
	if maxAttempts < 1 || maxAttempts > 10 {
		ruleEmitJSONErr("--max-attempts must be between 1 and 10")
		osExit(1)
		return false
	}
	return true
}

func ruleGenerateInvokeChain(ctx context.Context, model rulechain.Model, tr *rulechain.Trace, intent string, stack bool, manifestArgs []string, maxAttempts int) (out any, runErr error, proceed bool) {
	if stack {
		manifests, mErr := ruleGenerateLoadManifests(manifestArgs)
		if mErr != nil {
			ruleEmitJSONErr(mErr.Error())
			osExit(1)
			return nil, nil, false
		}
		if len(manifests) == 0 {
			ruleEmitJSONErr("no recognized manifests found (looked for " +
				strings.Join(ruleGenerateManifestNames, ", ") + ")")
			osExit(1)
			return nil, nil, false
		}
		out, runErr = rulechain.StackGuardrail(model, maxAttempts).
			Run(ctx, rulechain.StackInput{Manifests: manifests}, tr)
		return out, runErr, true
	}
	out, runErr = rulechain.AuthorRule(model, maxAttempts).
		Run(ctx, rulechain.AuthorInput{Intent: intent}, tr)
	return out, runErr, true
}

func ruleGenerateWriteOut(stack bool, rulesText string, jsonOut bool, tr *rulechain.Trace) {
	targetDir := findRulesDir(mustCwd())
	if targetDir == "" {
		targetDir = initDefaultRulesDir
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		ruleEmitJSONErr(err.Error())
		osExit(2)
		return
	}
	dest := filepath.Join(targetDir, ruleGenerateFilename(stack, rulesText))
	if err := atomicWrite(dest, rulesText); err != nil {
		ruleEmitJSONErr(err.Error())
		osExit(2)
		return
	}

	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"ok": true, "written": dest, "rules": rulesText, "trace": tr.Entries(),
		})
		fmt.Println(string(b))
	} else {
		fmt.Fprintf(os.Stdout, "Wrote %s\n\n%s\n", dest, rulesText)
	}
}

func ruleGenerateCredential() (string, error) {
	if key := strings.TrimSpace(os.Getenv("SSG_API_KEY")); key != "" {
		return key, nil
	}
	return "", errors.New("no SSG_API_KEY found")
}

func ruleGenerateLoadManifests(paths []string) (map[string][]byte, error) {
	if len(paths) == 0 {
		cwd := mustCwd()
		for _, name := range ruleGenerateManifestNames {
			p := filepath.Join(cwd, name)
			if _, err := os.Stat(p); err == nil {
				paths = append(paths, p)
			}
		}
	}
	out := make(map[string][]byte, len(paths))
	for _, p := range paths {
		raw, err := rulechain.ReadManifestFile(p)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		out[filepath.Base(p)] = raw
	}
	return out, nil
}

func ruleGenerateFilename(stack bool, rulesText string) string {
	if !stack {
		if parsed, err := rules.ParseRulesText(rulesText, "<rulechain>"); err == nil && len(parsed) > 0 && parsed[0].ID != "" {
			return parsed[0].ID + ".rules"
		}
	}
	return fmt.Sprintf("ai-stack-guardrails-%d.rules", time.Now().Unix())
}
