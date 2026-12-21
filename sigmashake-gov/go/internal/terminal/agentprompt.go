package terminal

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxLaunchPromptBytes = 32 << 10

var (
	ErrLaunchPromptTooLarge = errors.New("terminal: launch prompt exceeds 32 KiB")
	ErrLaunchPromptInvalid  = errors.New("terminal: launch prompt is invalid")
)

var oneWordPrompt = lazyRe(`^[A-Za-z0-9_-]+$`)

func isBidiControl(r rune) bool {
	return r == 0x061C || r == 0x200E || r == 0x200F ||
		(r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

func ValidateLaunchPrompt(prompt string) error {
	if len(prompt) > MaxLaunchPromptBytes {
		return ErrLaunchPromptTooLarge
	}
	if !utf8.ValidString(prompt) {
		return fmt.Errorf("%w: not valid UTF-8", ErrLaunchPromptInvalid)
	}
	for _, r := range prompt {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return fmt.Errorf("%w: contains a control character", ErrLaunchPromptInvalid)
		}
		if isBidiControl(r) {
			return fmt.Errorf("%w: contains a Unicode bidirectional formatting control (U+%04X); remove it", ErrLaunchPromptInvalid, r)
		}
	}
	if strings.HasPrefix(prompt, "-") {
		return fmt.Errorf("%w: must not start with '-'", ErrLaunchPromptInvalid)
	}
	if oneWordPrompt().MatchString(prompt) {
		return fmt.Errorf("%w: a one-word prompt can run as an agent subcommand; add more words", ErrLaunchPromptInvalid)
	}
	return nil
}

func QuotePromptForShell(f ShellFamily, s string) string {
	if !strings.Contains(s, "\t") {
		return QuoteForShell(f, s)
	}
	parts := strings.Split(s, "\t")
	q := make([]string, len(parts))
	for i, p := range parts {
		q[i] = QuoteForShell(f, p)
	}
	if f == ShellPowerShell {
		return "(" + strings.Join(q, " + [char]9 + ") + ")"
	}
	if f == ShellFish {
		return strings.Join(q, `\t`)
	}
	return strings.Join(q, `$'\t'`)
}

func powerShellNativeArg(p string) string {
	var b strings.Builder
	b.Grow(len(p) + 2)
	b.WriteByte('"')
	run := 0
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '\\':
			run++
		case '"':
			b.WriteString(strings.Repeat(`\`, 2*run))
			b.WriteString(`""`)
			run = 0
		default:
			b.WriteString(strings.Repeat(`\`, run))
			b.WriteByte(c)
			run = 0
		}
	}
	b.WriteString(strings.Repeat(`\`, 2*run))
	b.WriteByte('"')
	return b.String()
}

const batchPercentEscape = "%%cd:~,%"

func escapeBatchPercent(p string) string {
	return strings.ReplaceAll(p, "%", batchPercentEscape)
}

var launchBinName = lazyRe(`^[A-Za-z0-9._-]+$`)

const powerShellLegacyArgs = "& { $PSNativeCommandArgumentPassing = 'Legacy'; "

const nativeTargetCheck = `$ssgCmd -and $ssgCmd.Source -match '\.(exe|com|ps1)$'`

const standardArgsCheck = `$PSVersionTable.PSVersion -ge [version]'7.3'`

func powerShellPromptArg(launch, prompt string) string {
	raw := QuotePromptForShell(ShellPowerShell, powerShellNativeArg(prompt))
	esc := QuotePromptForShell(ShellPowerShell, powerShellNativeArg(escapeBatchPercent(prompt)))
	plain := QuotePromptForShell(ShellPowerShell, prompt)
	bin := ""
	if fields := strings.Fields(launch); len(fields) > 0 {
		bin = fields[0]
	}
	if !launchBinName().MatchString(bin) {
		return "$ssgArg = " + esc + "; "
	}
	return "$ssgCmd = Get-Command " + bin + " -ErrorAction SilentlyContinue | Select-Object -First 1; " +
		"$ssgArg = if (" + nativeTargetCheck + ") { if (" + standardArgsCheck + ") { " +
		"$PSNativeCommandArgumentPassing = 'Standard'; " + plain + " } else { " + raw + " } } else { " + esc + " }; "
}

const multilineRefusal = "$global:LASTEXITCODE = 1; Write-Error 'ssg: the agent was not started. " +
	"The launch prompt has a line break, and the command is not a .exe, .com or .ps1 file " +
	"(for example an npm .cmd or .bat shim). cmd.exe would cut the prompt at the first line break. " +
	"Use a one-line prompt, or install a native launcher.'"

func powerShellRunLine(launch, prompt string) string {
	run := launch + " $ssgArg"
	if !strings.ContainsAny(prompt, "\r\n") {
		return run
	}
	bin := ""
	if fields := strings.Fields(launch); len(fields) > 0 {
		bin = fields[0]
	}
	if !launchBinName().MatchString(bin) {
		return multilineRefusal
	}
	return "if (" + nativeTargetCheck + ") { " + run + " } else { " + multilineRefusal + " }"
}

const backslashQuoteRefusal = "$global:LASTEXITCODE = 1; Write-Error 'ssg: the agent was not started. " +
	"The launch prompt has a backslash before a double quote, and this PowerShell cannot pass it " +
	"to the agent as one argument. Use Windows PowerShell 5.1, or PowerShell 7.3 or later " +
	"with a .exe, .com or .ps1 agent.'"

func powerShellLaunchCall(launch, prompt string) string {
	run := powerShellRunLine(launch, prompt)
	if !strings.Contains(prompt, `\"`) {
		return run
	}
	return `if ($PSVersionTable.PSEdition -eq 'Core' -and $PSNativeCommandArgumentPassing -ne 'Standard') { ` +
		backslashQuoteRefusal + ` } else { ` + run + ` }`
}

func (a Agent) BuildLaunchWithPrompt(f ShellFamily, sessionID, prompt string) (string, bool) {
	return a.BuildLaunchWithPromptMode(f, sessionID, prompt, "")
}

func (a Agent) BuildLaunchWithPromptMode(f ShellFamily, sessionID, prompt, mode string) (string, bool) {
	return a.BuildLaunchWithPromptModeWith(f, sessionID, prompt, mode, newSessionDefaultsFor(a))
}

func (a Agent) BuildLaunchWithPromptModeWith(f ShellFamily, sessionID, prompt, mode string, d ClaudeNewSessionDefaults) (string, bool) {
	if a.ID != claudeAgentID {
		d = ClaudeNewSessionDefaults{}
	}
	line, ok := a.promptLaunch(f, a.buildNewLaunch(f, sessionID, mode, d), prompt)
	if !ok {
		return "", false
	}
	return d.envCommand(f, line), true
}

func (a Agent) BuildResumeLaunchWithPrompt(f ShellFamily, sessionID, prompt string) (string, bool) {
	return a.BuildResumeLaunchWithPromptMode(f, sessionID, prompt, "")
}

func (a Agent) BuildResumeLaunchWithPromptMode(f ShellFamily, sessionID, prompt, mode string) (string, bool) {
	return a.promptLaunch(f, a.BuildRestoreMode(f, sessionID, mode), prompt)
}

func (a Agent) BuildForkLaunchWithPromptMode(f ShellFamily, parentID, newID, prompt, mode string) (string, bool) {
	return a.promptLaunch(f, a.BuildForkRestoreMode(f, parentID, newID, mode), prompt)
}

func (a Agent) promptLaunch(f ShellFamily, launch, prompt string) (string, bool) {
	if !a.PositionalPrompt || prompt == "" || ValidateLaunchPrompt(prompt) != nil {
		return "", false
	}
	if strings.HasSuffix(launch, ClaudeRemoteControlFlag) {
		return "", false
	}
	if f == ShellPowerShell {
		return powerShellLegacyArgs + powerShellPromptArg(launch, prompt) + powerShellLaunchCall(launch, prompt) + " }", true
	}
	if f == ShellPOSIX && CheckPromptForPOSIXTyping(prompt) != nil {
		return "", false
	}
	return launch + " " + QuotePromptForShell(f, prompt), true
}

var ErrLaunchPromptShellUnknown = errors.New("terminal: the pane shell is not known, so a prompt with a backslash or a single quote cannot be typed safely; remove them or use a bash, zsh or fish pane")

var ErrPromptBackslash = errors.New("terminal: a prompt must not have a backslash directly before a single quote or a tab, or at its end")

func CheckPromptForPOSIXTyping(prompt string) error {
	for i := 0; i < len(prompt); i++ {
		if prompt[i] != '\\' {
			continue
		}
		if i+1 == len(prompt) || prompt[i+1] == '\'' || prompt[i+1] == '\t' {
			return ErrPromptBackslash
		}
	}
	return nil
}

func (s *Session) PromptShellFamily(prompt string) (ShellFamily, error) {
	if runtime.GOOS == "windows" {
		return RunningShellFamily(s.ShellPref, runtime.GOOS), nil
	}
	if s.Governed() {
		return posixPromptFamily(prompt)
	}
	shell, _ := shellSelectionPlainUnix(s.ShellPref, "")
	return promptFamilyForShell(execShellBase(shell), prompt)
}

func posixPromptFamily(prompt string) (ShellFamily, error) {
	return ShellPOSIX, CheckPromptForPOSIXTyping(prompt)
}

func promptFamilyForShell(base, prompt string) (ShellFamily, error) {
	switch base {
	case "fish":
		return ShellFish, nil
	case "bash", "zsh", "sh", "dash":
		return posixPromptFamily(prompt)
	}
	if strings.ContainsAny(prompt, `\'`) {
		return ShellPOSIX, ErrLaunchPromptShellUnknown
	}
	return posixPromptFamily(prompt)
}
