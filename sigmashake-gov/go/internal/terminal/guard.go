package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const guardRC = `#!/usr/bin/env sh

export SSG_GUARD_ENABLED=1

if [ -z "${_SSG_RESOLVED_BIN+set}" ]; then
  if [ -n "$SSG_BIN" ]; then
    _SSG_RESOLVED_BIN="$SSG_BIN"
  else
    _SSG_RESOLVED_BIN=$(command -v ssg 2>/dev/null)
    [ -z "$_SSG_RESOLVED_BIN" ] && _SSG_RESOLVED_BIN="ssg"
  fi
  readonly _SSG_RESOLVED_BIN 2>/dev/null || true
fi

_ssg_bin() {
  printf '%s' "$_SSG_RESOLVED_BIN"
}

if [ -z "${_SSG_RESOLVED_ZSH_BIN+set}" ]; then
  _SSG_RESOLVED_ZSH_BIN="$SSG_ZSH_BIN"
  readonly _SSG_RESOLVED_ZSH_BIN 2>/dev/null || true
fi

_ssg_eval_cmd() {
  local _cmd="$1"
  local _escaped
  _escaped=$(printf '%s' "$_cmd" | command -p tr -d '\r' | command -p sed 's/\\/\\\\/g; s/"/\\"/g; s/	/\\t/g' | command -p sed -e ':a' -e '$!{N;ba' -e '}' -e 's/\n/\\n/g')
  local _json _ssg _out _rc
  if [ -n "$_cmd" ] && [ -z "$_escaped" ]; then
    _ssg=""
    _out="_ssg_eval_cmd: JSON escaping produced an empty payload for a non-empty command"
    _rc=97
  else
    _json=$(printf '{"tool":"Bash","input":{"command":"%s"}}' "$_escaped")
    _ssg=$(_ssg_bin)
    _out=$(printf '%s\n' "$_json" | SSG_CLIENT=tty-guard "$_ssg" hook eval --json --defer_ask 2>&1)
    _rc=$?
    if [ "$_rc" != 0 ] && [ "$_rc" != 2 ] && [ "$_rc" != 3 ]; then
      case "$_out" in
        *"not defined"*|*"defer_ask"*)
          _retry_out=$(printf '%s\n' "$_json" | SSG_CLIENT=tty-guard "$_ssg" hook eval --json 2>&1)
          _retry_rc=$?
          case "$_retry_rc" in
            0|2|3) _out="$_retry_out"; _rc="$_retry_rc" ;;
          esac
          ;;
      esac
    fi
  fi
  local _reason
  _reason=$(printf '%s' "$_out" | sed 's/.*"reason":"\([^"]*\)".*/\1/')
  if [ "$_reason" = "$_out" ] || [ -z "$_reason" ]; then
    _reason="Blocked by SigmaShake governance"
  fi
  case "$_rc" in
    0)  printf 'allow'                   ;;
    2)  printf 'deny: %s' "$_reason"     ;;
    3)  printf 'ask: %s'  "$_reason"     ;;
    *)
        if [ -z "$_out" ]; then
          printf 'error: ssg hook eval produced no output (exit %s) - engine unreachable or ssg misresolved' "$_rc"
        else
          printf 'error: ssg hook eval error (exit %s): %s' "$_rc" "$_out"
        fi
        ;;
  esac
}

if [ -n "$ZSH_VERSION" ]; then
  _ssg_accept_line() {
    local _buf="$BUFFER"
    local _stripped="${_buf//[[:space:]]/}"
    if [ -z "$_stripped" ]; then
      zle ".$WIDGET"
      return
    fi
    local _probe_rc
    if [ -n "$_SSG_RESOLVED_ZSH_BIN" ]; then
      "$_SSG_RESOLVED_ZSH_BIN" -n -c "$_buf" >/dev/null 2>&1
    else
      command -p zsh -n -c "$_buf" >/dev/null 2>&1
    fi
    _probe_rc=$?
    if [ "$_probe_rc" -eq 126 ] || [ "$_probe_rc" -eq 127 ]; then
      printf '\n[SSG] GOVERNANCE ENGINE UNREACHABLE: syntax pre-check interpreter could not be run (exit %s) — refusing to run ungoverned.\n' "$_probe_rc" >/dev/tty
      BUFFER=''
      zle redisplay
      return
    fi
    if [ "$_probe_rc" -ne 0 ]; then
      zle ".$WIDGET"
      return
    fi
    local _verdict
    _verdict=$(_ssg_eval_cmd "$_buf")
    case "$_verdict" in
      allow)
        zle ".$WIDGET"
        ;;
      ask:*)
        local _reason="${_verdict#ask: }"
        printf '\n[SSG] GOVERNANCE: %s\nAllow anyway? [y/N] ' "$_reason" >/dev/tty
        local _ans
        read -r _ans </dev/tty
        case "$_ans" in
          y|Y) zle ".$WIDGET" ;;
          *)
            printf '[SSG] Command blocked by governance.\n' >/dev/tty
            BUFFER=''
            zle redisplay
            ;;
        esac
        ;;
      error:*)
        local _reason="${_verdict#error: }"
        printf '\n[SSG] GOVERNANCE ENGINE UNREACHABLE: %s\n' "$_reason" >/dev/tty
        BUFFER=''
        zle redisplay
        ;;
      deny:*)
        local _reason="${_verdict#deny: }"
        printf '\n[SSG] BLOCKED: %s\n' "$_reason" >/dev/tty
        BUFFER=''
        zle redisplay
        ;;
      *)
        printf '\n[SSG] BLOCKED: unrecognized governance verdict; refusing to run.\n' >/dev/tty
        BUFFER=''
        zle redisplay
        ;;
    esac
  }
  if [[ -o interactive ]] 2>/dev/null; then
    for _ssg_w in accept-line accept-and-hold accept-and-infer-next-history \
                  accept-line-and-down-history; do
      zle -N "$_ssg_w" _ssg_accept_line 2>/dev/null || true
    done
    unset _ssg_w
    bindkey -M emacs -r '^[x' 2>/dev/null || true
    bindkey -M emacs -r '^[z' 2>/dev/null || true
    bindkey -M vicmd -r ':' 2>/dev/null || true
  fi
fi

if [ -n "$ZSH_VERSION" ]; then
  if [[ -o interactive ]] 2>/dev/null; then
    _ssg_osc133_precmd() {
      local _ssg_ec=$?
      printf '\033]133;D;%s\a\033]133;A\a' "$_ssg_ec" >/dev/tty 2>/dev/null
    }
    typeset -ga precmd_functions
    case " ${precmd_functions[*]-} " in
      *' _ssg_osc133_precmd '*) ;;
      *) precmd_functions=(_ssg_osc133_precmd $precmd_functions) ;;
    esac

    _ssg_osc133_preexec() {
      printf '\033]133;C\a' >/dev/tty 2>/dev/null
    }
    typeset -ga preexec_functions
    case " ${preexec_functions[*]-} " in
      *' _ssg_osc133_preexec '*) ;;
      *) preexec_functions+=(_ssg_osc133_preexec) ;;
    esac
  fi
fi

if [ -n "$BASH_VERSION" ]; then
  _ssg_osc133_prompt_command() {
    local _ssg_ec=$?
    printf '\033]133;D;%s\a\033]133;A\a' "$_ssg_ec" >/dev/tty 2>/dev/null
  }
  case "$PROMPT_COMMAND" in
    *_ssg_osc133_prompt_command*) ;;
    "") PROMPT_COMMAND="_ssg_osc133_prompt_command" ;;
    *)
      PROMPT_COMMAND="_ssg_osc133_prompt_command"$'\n'"$PROMPT_COMMAND"
      ;;
  esac
fi

if [ -n "$BASH_VERSION" ]; then
  if [ -z "${_SSG_TRUSTED_SCRIPTS+set}" ]; then
    _SSG_TRUSTED_SCRIPTS='__SSG_TRUSTED_SCRIPTS__'
    readonly _SSG_TRUSTED_SCRIPTS 2>/dev/null || true
  fi

  _ssg_realpath() {
    local _p="$1" _dir _base
    case "$_p" in
      /*) : ;;
      *) _p="$PWD/$_p" ;;
    esac
    case "$_p" in
      */*) _dir=${_p%/*}; _base=${_p##*/} ;;
      *) _dir="/"; _base="$_p" ;;
    esac
    [ -z "$_dir" ] && _dir="/"
    _dir=$(cd -- "$_dir" 2>/dev/null && pwd -P) || return 1
    if [ "$_dir" = "/" ]; then
      printf '/%s' "$_base"
    else
      printf '%s/%s' "$_dir" "$_base"
    fi
  }

  _ssg_trusted_script_match() {
    local _target="$1" _line
    [ -z "$_target" ] && return 1
    [ -z "$_SSG_TRUSTED_SCRIPTS" ] && return 1
    while IFS= read -r _line; do
      [ -n "$_line" ] && [ "$_target" = "$_line" ] && return 0
    done <<EOF
$_SSG_TRUSTED_SCRIPTS
EOF
    return 1
  }

  _ssg_debug_trap() {
    shopt -s extdebug 2>/dev/null || true
    local _cmd="$BASH_COMMAND"
    [ -z "$_cmd" ] && return 0
    if [[ "$_cmd" != *'$('* && "$_cmd" != *$'\140'* && "$_cmd" != *';'* && \
          "$_cmd" != *'|'* && "$_cmd" != *'&'* && "$_cmd" != *'>'* && \
          "$_cmd" != *'<'* && "$_cmd" != *$'\n'* ]]; then
      if [[ "$_cmd" =~ ^[[:space:]]*(break|continue|return|exit|shift)([[:space:]]+[0-9]+)?[[:space:]]*$ ]]; then
        return 0
      fi
      if [[ "$_cmd" =~ ^[[:space:]]*(:|true|false|wait)[[:space:]]*$ ]]; then
        return 0
      fi
      if [[ "$_cmd" =~ ^[[:space:]]*sleep[[:space:]]+[0-9]+(\.[0-9]+)?[[:space:]]*$ ]]; then
        return 0
      fi
    fi
    trap - DEBUG
    local _verdict _rv
    local _src_real=""
    if [ -n "${BASH_SOURCE[1]:-}" ]; then
      _src_real=$(_ssg_realpath "${BASH_SOURCE[1]}" 2>/dev/null)
    fi
    if [ -n "$_src_real" ] && _ssg_trusted_script_match "$_src_real"; then
      _rv=0
      trap '_ssg_debug_trap' DEBUG
      return "$_rv"
    fi
    _verdict=$(_ssg_eval_cmd "$_cmd")
    case "$_verdict" in
      allow)
        _rv=0
        ;;
      ask:*)
        local _reason="${_verdict#ask: }"
        printf '\n[SSG] GOVERNANCE: %s\nAllow anyway? [y/N] ' "$_reason" >/dev/tty
        local _ans
        read -r _ans </dev/tty
        case "$_ans" in
          y|Y) _rv=0 ;;
          *)
            printf '[SSG] Command blocked by governance.\n' >/dev/tty
            _rv=1
            ;;
        esac
        ;;
      error:*)
        local _reason="${_verdict#error: }"
        printf '\n[SSG] GOVERNANCE ENGINE UNREACHABLE: %s\n' "$_reason" >/dev/tty
        _rv=1
        ;;
      deny:*)
        local _reason="${_verdict#deny: }"
        printf '\n[SSG] BLOCKED: %s\n' "$_reason" >/dev/tty
        _rv=1
        ;;
      *)
        printf '\n[SSG] BLOCKED: unrecognized governance verdict; refusing to run.\n' >/dev/tty
        _rv=1
        ;;
    esac
    trap '_ssg_debug_trap' DEBUG
    return "$_rv"
  }
  trap '_ssg_debug_trap' DEBUG
fi
`

const powershellGuardPS1 = "$env:SSG_GUARD_ENABLED = '1'\n" +
	"\n" +
	"$_ssgBin = if ($env:SSG_BIN) { $env:SSG_BIN } else { 'ssg' }\n" +
	"Set-Variable -Name _ssgBin -Option ReadOnly -Scope Script -Force\n" +
	"\n" +
	"if (-not (Import-Module PSReadLine -PassThru -ErrorAction SilentlyContinue)) {\n" +
	"    Write-Host '[SSG] BLOCKED: PSReadLine is required for governed shell. Install PSReadLine or use a supported shell.' -ForegroundColor Red\n" +
	"    exit 1\n" +
	"}\n" +
	"\n" +
	"function _SsgEvalCmd {\n" +
	"    param([string]$Cmd)\n" +
	"    $escaped = $Cmd -replace '\\\\', '\\\\' -replace '\"', '\\\"'\n" +
	"    $json = '{\"tool\":\"Bash\",\"input\":{\"command\":\"' + $escaped + '\"}}'  \n" +
	"    $out = ''\n" +
	"    $rc = 0\n" +
	"    $prevClient = $env:SSG_CLIENT\n" +
	"    $env:SSG_CLIENT = 'tty-guard'\n" +
	"    try {\n" +
	"        $global:LASTEXITCODE = $null\n" +
	"        $out = ($json | & $_ssgBin hook eval --json --defer_ask 2>&1) | Out-String\n" +
	"        $rc = $LASTEXITCODE\n" +
	"        if ($rc -ne 0 -and $rc -ne 2 -and $rc -ne 3 -and $out -match 'not defined|defer_ask') {\n" +
	"            $global:LASTEXITCODE = $null\n" +
	"            $retryOut = ($json | & $_ssgBin hook eval --json 2>&1) | Out-String\n" +
	"            $retryRc = $LASTEXITCODE\n" +
	"            if ($retryRc -eq 0 -or $retryRc -eq 2 -or $retryRc -eq 3) {\n" +
	"                $out = $retryOut\n" +
	"                $rc = $retryRc\n" +
	"            }\n" +
	"        }\n" +
	"    } catch {\n" +
	"        return @{ verdict = 'error'; reason = \"ssg exec error: $_\" }\n" +
	"    } finally {\n" +
	"        if ([string]::IsNullOrEmpty($prevClient)) {\n" +
	"            Remove-Item Env:SSG_CLIENT -ErrorAction SilentlyContinue\n" +
	"        } else {\n" +
	"            $env:SSG_CLIENT = $prevClient\n" +
	"        }\n" +
	"    }\n" +
	"    if ($null -eq $rc) {\n" +
	"        return @{ verdict = 'error'; reason = \"ssg returned no exit code. '$_ssgBin' is probably a GUI-subsystem build. The governed terminal needs the console build (ssg-go-console.exe).\" }\n" +
	"    }\n" +
	"    $reason = 'Blocked by SigmaShake governance'\n" +
	"    if ($out -match '\"reason\"\\s*:\\s*\"([^\"]+)\"') { $reason = $Matches[1] }\n" +
	"    switch ($rc) {\n" +
	"        0 { if ([string]::IsNullOrWhiteSpace($out)) { return @{ verdict = 'error'; reason = 'ssg hook eval exited 0 but gave no verdict. Treat this as blocked.' } }; return @{ verdict = 'allow'; reason = $reason } }\n" +
	"        2 { return @{ verdict = 'deny';  reason = $reason } }\n" +
	"        3 { return @{ verdict = 'ask';   reason = $reason } }\n" +
	"        default {\n" +
	"            $errReason = if ([string]::IsNullOrEmpty($out)) { \"ssg hook eval produced no output (exit $rc) - engine unreachable or ssg misresolved\" } else { \"ssg hook eval error (exit $rc): $out\" }\n" +
	"            return @{ verdict = 'error'; reason = $errReason }\n" +
	"        }\n" +
	"    }\n" +
	"}\n" +
	"\n" +
	"Set-PSReadLineKeyHandler -Chord Enter -ScriptBlock {\n" +
	"    $line = $null; $cursor = $null\n" +
	"    [Microsoft.PowerShell.PSConsoleReadLine]::GetBufferState([ref]$line, [ref]$cursor)\n" +
	"    $trimmed = $line.Trim()\n" +
	"    if ($trimmed -eq '') { [Microsoft.PowerShell.PSConsoleReadLine]::AcceptLine(); return }\n" +
	"    $result = _SsgEvalCmd $trimmed\n" +
	"    switch ($result.verdict) {\n" +
	"        'allow' {\n" +
	"            [Microsoft.PowerShell.PSConsoleReadLine]::AcceptLine()\n" +
	"        }\n" +
	"        'ask' {\n" +
	"            Write-Host (\"`n[SSG] GOVERNANCE: \" + $result.reason + \"`nAllow anyway? [y/N] \") -NoNewline -ForegroundColor Yellow\n" +
	"            $ans = Read-Host\n" +
	"            if ($ans -eq 'y' -or $ans -eq 'Y') {\n" +
	"                [Microsoft.PowerShell.PSConsoleReadLine]::AcceptLine()\n" +
	"            } else {\n" +
	"                Write-Host '[SSG] Command blocked by governance.' -ForegroundColor Red\n" +
	"                [Microsoft.PowerShell.PSConsoleReadLine]::RevertLine()\n" +
	"            }\n" +
	"        }\n" +
	"        'deny' {\n" +
	"            Write-Host (\"`n[SSG] BLOCKED: \" + $result.reason) -ForegroundColor Red\n" +
	"            [Microsoft.PowerShell.PSConsoleReadLine]::RevertLine()\n" +
	"        }\n" +
	"        'error' {\n" +
	"            Write-Host (\"`n[SSG] GOVERNANCE ENGINE UNREACHABLE: \" + $result.reason) -ForegroundColor Red\n" +
	"            [Microsoft.PowerShell.PSConsoleReadLine]::RevertLine()\n" +
	"        }\n" +
	"        default {\n" +
	"            Write-Host (\"`n[SSG] BLOCKED: \" + $result.reason) -ForegroundColor Red\n" +
	"            [Microsoft.PowerShell.PSConsoleReadLine]::RevertLine()\n" +
	"        }\n" +
	"    }\n" +
	"}\n" +
	"\n" +
	"$_ssgOrigPromptFn = Get-Command -Name prompt -CommandType Function -ErrorAction SilentlyContinue\n" +
	"$_ssgOrigPromptCmd = if ($_ssgOrigPromptFn) { $_ssgOrigPromptFn.ScriptBlock } else { $null }\n" +
	"function prompt {\n" +
	"    $_ssgOk = $?\n" +
	"    $_ssgLec = $LASTEXITCODE\n" +
	"    $_ssgExitCode = if ($_ssgOk) { 0 } elseif ($_ssgLec) { $_ssgLec } else { 1 }\n" +
	"    $_ssgText = if ($_ssgOrigPromptCmd) { & $_ssgOrigPromptCmd } else { '> ' }\n" +
	"    $_ssgEsc = [char]27\n" +
	"    Write-Host -NoNewline ($_ssgEsc + \"]133;D;$_ssgExitCode`a\" + $_ssgEsc + \"]133;A`a\")\n" +
	"    $_ssgText\n" +
	"}\n"

func writeGuardPS1(sessionID string) (string, error) {
	dir := os.TempDir()
	name := filepath.Join(dir, fmt.Sprintf("ssg-guard-%s.ps1", sessionID))
	if err := os.WriteFile(name, []byte(powershellGuardPS1), 0o700); err != nil {
		return "", fmt.Errorf("guard: write ps1 %s: %w", name, err)
	}
	return name, nil
}

type launchArtifacts struct {
	shell   string
	args    []string
	rcPath  string
	zdotDir string
	env     []string
}

func removeLaunchArtifacts(a *launchArtifacts) {
	if a == nil {
		return
	}
	if a.rcPath != "" {
		_ = os.Remove(a.rcPath)
	}
	if a.zdotDir != "" {
		_ = os.RemoveAll(a.zdotDir)
	}
}

var mkdirTempZdotdir = os.MkdirTemp
var writeFileZshenv = os.WriteFile

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func zdotdirRestoreLine() string {
	v, ok := os.LookupEnv("ZDOTDIR")
	if !ok {
		return "unset ZDOTDIR"
	}
	if v == "" {
		return "ZDOTDIR=''"
	}
	return "ZDOTDIR=" + shQuote(v)
}

func zshenvContent() string {
	return "_ssg_guard_rc=\"$SSG_GUARD_RC\"\n" +
		"unset SSG_GUARD_RC\n" +
		"if [ -z \"$_ssg_guard_rc\" ] || [ ! -f \"$_ssg_guard_rc\" ]; then\n" +
		"  printf '%s\\n' \"[SSG] BLOCKED: governed shell guard rc missing or unreadable; refusing to start an ungoverned shell.\" >&2\n" +
		"  exit 1\n" +
		"fi\n" +
		"if ! builtin source \"$_ssg_guard_rc\"; then\n" +
		"  printf '%s\\n' \"[SSG] BLOCKED: governed shell guard failed to load; refusing to start an ungoverned shell.\" >&2\n" +
		"  exit 1\n" +
		"fi\n" +
		"unset _ssg_guard_rc\n" +
		zdotdirRestoreLine() + "\n" +
		"if [ -n \"${ZDOTDIR+set}\" ]; then\n" +
		"  _ssg_user_zshenv=\"$ZDOTDIR/.zshenv\"\n" +
		"else\n" +
		"  _ssg_user_zshenv=\"$HOME/.zshenv\"\n" +
		"fi\n" +
		"if [ -f \"$_ssg_user_zshenv\" ]; then\n" +
		"  builtin source \"$_ssg_user_zshenv\"\n" +
		"fi\n" +
		"unset _ssg_user_zshenv\n"
}

func execShellAllowed(shellPath string) bool {
	switch filepath.Base(shellPath) {
	case "bash", "zsh":
		return true
	}
	return false
}

func execShellNameAllowed(shellPath string) bool {
	return execShellAllowed(shellPath) || filepath.Base(shellPath) == "sh"
}

var execShellsFile = "/etc/shells"

var execRootOwned = rootOwnedFile

func execShellListed(path string) bool {
	data, err := os.ReadFile(execShellsFile)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") && filepath.Clean(line) == path {
			return true
		}
	}
	return false
}

var execLstat = os.Lstat

var execOwnedByUser = ownedByCurrentUser

func execChainTrusted(p string, listed, wantDir bool) bool {
	childRoot := false
	first := true
	for d := filepath.Clean(p); ; d = filepath.Dir(d) {
		fi, err := execLstat(d)
		if err != nil || !execEntryKindOK(fi, first, wantDir) {
			return false
		}
		root := execRootOwned(fi)
		if !execEntryOwnerTrusted(fi, root, listed) {
			return false
		}
		if !execEntryWriteTrusted(fi, first, root, childRoot) {
			return false
		}
		childRoot = root
		first = false
		if filepath.Dir(d) == d {
			return true
		}
	}
}

func execEntryKindOK(fi os.FileInfo, first, wantDir bool) bool {
	return !((!first || wantDir) && !fi.IsDir())
}

func execEntryOwnerTrusted(fi os.FileInfo, root, listed bool) bool {
	return root || (listed && !execOwnedByUser(fi))
}

func execEntryWriteTrusted(fi os.FileInfo, first, root, childRoot bool) bool {
	if fi.Mode().Perm()&0o022 == 0 {
		return true
	}
	sticky := !first && root && fi.IsDir() && fi.Mode()&os.ModeSticky != 0
	return sticky && childRoot
}

func execDirChainTrusted(dir string) bool {
	return execChainTrusted(dir, false, true)
}

func execShellInTrustedDir(real string) bool {
	return execChainTrusted(real, false, false)
}

func execShellListedLinkTrusted(p string) bool {
	dir, err := filepath.EvalSymlinks(filepath.Dir(p))
	return err == nil && execDirChainTrusted(dir)
}

func execShellTrusted(p, real string) bool {
	if execShellInTrustedDir(real) {
		return true
	}
	listed := execShellListed(real) || (execShellListed(p) && (p == real || execShellListedLinkTrusted(p)))
	return listed && execChainTrusted(real, true, false)
}

var execShellTrust = execShellTrusted

func execShellBase(shell string) string {
	if real, err := filepath.EvalSymlinks(shell); err == nil {
		return filepath.Base(real)
	}
	return filepath.Base(shell)
}

func resolveExecShell(name string) (string, bool) {
	return resolveShell(name, true)
}

func execShellPlainAllowed(shellPath string) bool {
	switch filepath.Base(shellPath) {
	case "bash", "zsh", "sh", "dash", "fish":
		return true
	}
	return false
}

func resolveShell(name string, governed bool) (string, bool) {
	if name == "" {
		return "", false
	}
	p, ok := absShellPath(name)
	if !ok {
		return "", false
	}
	real, err := filepath.EvalSymlinks(p)
	allowed, nameAllowed := shellAllowLists(governed)
	if err != nil || !nameAllowed(p) || !allowed(real) {
		return "", false
	}
	if !shellNamesAgree(p, real, governed) {
		return "", false
	}
	if !execShellTrust(p, real) {
		return "", false
	}
	return real, true
}

func absShellPath(name string) (string, bool) {
	p := name
	if !strings.ContainsAny(name, `/`+string(filepath.Separator)) {
		lp, err := exec.LookPath(name)
		if err != nil {
			return "", false
		}
		p = lp
	}
	if !filepath.IsAbs(p) {
		return "", false
	}
	return filepath.Clean(p), true
}

func shellAllowLists(governed bool) (allowed, nameAllowed func(string) bool) {
	if governed {
		return execShellAllowed, execShellNameAllowed
	}
	return execShellPlainAllowed, execShellPlainAllowed
}

func shellNamesAgree(p, real string, governed bool) bool {
	pb, rb := filepath.Base(p), filepath.Base(real)
	if pb == rb {
		return true
	}
	return pb == "sh" && (rb == "bash" || (!governed && rb == "dash"))
}

func shellSelectionUnix(pref, guardRCPath string) (shell string, args []string) {
	return selectShellUnix(pref, guardRCPath, true)
}

func shellSelectionPlainUnix(pref, guardRCPath string) (shell string, args []string) {
	return selectShellUnix(pref, guardRCPath, false)
}

func guardlessShellName(pref string) bool {
	if pref == "" {
		return false
	}
	switch filepath.Base(pref) {
	case "sh", "dash", "fish":
		return true
	}
	return false
}

func selectShellUnix(pref, guardRCPath string, governed bool) (shell string, args []string) {
	skipEnv := governed && guardlessShellName(pref)
	fallbacks := []shellFallback{
		{pref != "", func() string { return resolvedShellOrEmpty(pref, governed) }},
		{!skipEnv, func() string { return resolvedShellOrEmpty(os.Getenv("SHELL"), governed) }},
		{governed && wantsZshFallback(pref, skipEnv), func() string {
			return firstResolvedShell([]string{"/bin/zsh", "/usr/bin/zsh"})
		}},
		{governed, func() string {
			return firstResolvedShell([]string{"/bin/bash", "/usr/bin/bash", "/bin/sh"})
		}},
		{!governed, plainFallbackShell},
	}
	for _, f := range fallbacks {
		if !f.applies {
			continue
		}
		if shell = f.pick(); shell != "" {
			break
		}
	}
	return shell, shellStartupArgs(shell, guardRCPath)
}

type shellFallback struct {
	applies bool
	pick    func() string
}

func resolvedShellOrEmpty(name string, governed bool) string {
	if p, ok := resolveShell(name, governed); ok {
		return p
	}
	return ""
}

func wantsZshFallback(pref string, skipEnv bool) bool {
	return filepath.Base(pref) == "zsh" || (!skipEnv && filepath.Base(os.Getenv("SHELL")) == "zsh")
}

func firstResolvedShell(candidates []string) string {
	for _, candidate := range candidates {
		if p, ok := resolveShell(candidate, true); ok {
			return p
		}
	}
	return ""
}

func plainFallbackShell() string {
	for _, candidate := range []string{"/bin/bash", "/usr/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(candidate); err == nil {
			if real, rerr := filepath.EvalSymlinks(candidate); rerr == nil {
				return real
			}
			return candidate
		}
	}
	return "/bin/sh"
}

func shellStartupArgs(shell, guardRCPath string) (args []string) {
	base := execShellBase(shell)
	switch {
	case base == "zsh":
		args = []string{"-i"}
	case base == "bash":
		args = []string{"--rcfile", guardRCPath, "-i"}
	default:
		args = []string{"-i"}
	}
	return args
}

func shellSelectionWindows(pref, guardPS1Path string) (shell string, args []string, err error) {
	if pref == "cmd" {
		return "", nil, fmt.Errorf("guard: cmd.exe is not governable; use PowerShell or a supported shell")
	}

	if pref == "pwsh" || pref == "powershell" {
		for _, candidate := range []string{"pwsh.exe", "powershell.exe"} {
			if path, lookErr := exec.LookPath(candidate); lookErr == nil {
				return path, powershellArgs(guardPS1Path), nil
			}
		}
	}

	for _, candidate := range []string{"pwsh.exe", "powershell.exe"} {
		if path, lookErr := exec.LookPath(candidate); lookErr == nil {
			return path, powershellArgs(guardPS1Path), nil
		}
	}

	return "", nil, fmt.Errorf("guard: no governed shell found on PATH (pwsh.exe / powershell.exe); cmd.exe is excluded (ungovernable)")
}

func powershellArgs(guardPS1Path string) []string {
	return []string{"-NoLogo", "-NoExit", "-Command", ". '" + guardPS1Path + "'"}
}

const trustedScriptsPlaceholder = "__SSG_TRUSTED_SCRIPTS__"

var trustedScriptAllowlist = []string{
	"scripts/build-gate.sh",
	"scripts/qa-feature-prepush.sh",
	".githooks/pre-push",
	".githooks/pre-commit",
	"shared/agent-config/scripts/deploy-guarded.sh",
}

func trustedScriptRepoRoot() string {
	if root := os.Getenv("SSG_MONOREPO_ROOT"); trustedScriptHasMarkers(root) {
		return root
	}
	if exe, err := os.Executable(); err == nil {
		if root := trustedScriptWalkUp(filepath.Dir(exe)); root != "" {
			return root
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		if root := trustedScriptWalkUp(cwd); root != "" {
			return root
		}
	}
	return ""
}

func trustedScriptHasMarkers(root string) bool {
	if root == "" {
		return false
	}
	for _, marker := range []string{"scripts/build-gate.sh", ".githooks/pre-push"} {
		if _, err := os.Stat(filepath.Join(root, marker)); err != nil {
			return false
		}
	}
	return true
}

func trustedScriptWalkUp(start string) string {
	cur := start
	for i := 0; i < 12; i++ {
		if trustedScriptHasMarkers(cur) {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

func trustedScriptsBlock(root string) string {
	if root == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	abs := make([]string, 0, len(trustedScriptAllowlist))
	for _, rel := range trustedScriptAllowlist {
		abs = append(abs, filepath.Clean(filepath.Join(root, rel)))
	}
	return strings.Join(abs, "\n")
}

func writeGuardRC(sessionID string) (string, error) {
	dir := os.TempDir()
	name := filepath.Join(dir, fmt.Sprintf("ssg-guard-%s.sh", sessionID))
	content := strings.Replace(guardRC, trustedScriptsPlaceholder, trustedScriptsBlock(trustedScriptRepoRoot()), 1)
	if err := os.WriteFile(name, []byte(content), 0o700); err != nil {
		return "", fmt.Errorf("guard: write rc %s: %w", name, err)
	}
	return name, nil
}

func governedShell(sessionID, shellPref string) (*launchArtifacts, error) {
	if runtime.GOOS == "windows" {
		return governedShellWindows(sessionID, shellPref)
	}

	rcPath, err := writeGuardRC(sessionID)
	if err != nil {
		return nil, err
	}

	shell, args := shellSelectionUnix(shellPref, rcPath)

	if b := execShellBase(shell); shell == "" || (b != "bash" && b != "zsh") {
		_ = os.Remove(rcPath)
		return nil, fmt.Errorf("guard: no trusted governed shell (bash or zsh) found (got %q)", shell)
	}

	artifacts := &launchArtifacts{shell: shell, args: args, rcPath: rcPath}

	if strings.HasSuffix(execShellBase(shell), "zsh") {
		zdir, zshEnv, zerr := zshSessionSetup(sessionID, rcPath, shell)
		if zerr != nil {
			return nil, zerr
		}
		artifacts.zdotDir = zdir
		artifacts.env = zshEnv
		return artifacts, nil
	}
	artifacts.env = []string{"SSG_GUARD_ENABLED=1"}
	return artifacts, nil
}

func governedShellWindows(sessionID, shellPref string) (*launchArtifacts, error) {
	ps1Path, err := writeGuardPS1(sessionID)
	if err != nil {
		return nil, err
	}
	shell, args, err := shellSelectionWindows(shellPref, ps1Path)
	if err != nil {
		_ = os.Remove(ps1Path)
		return nil, err
	}
	return &launchArtifacts{
		shell:  shell,
		args:   args,
		rcPath: ps1Path,
		env:    []string{"SSG_GUARD_ENABLED=1"},
	}, nil
}

func zshSessionSetup(sessionID, rcPath, shell string) (zdir string, extraEnv []string, err error) {
	zdir, zerr := mkdirTempZdotdir("", "ssg-zdotdir-"+sessionID+"-")
	if zerr != nil {
		_ = os.Remove(rcPath)
		return "", nil, fmt.Errorf("guard: mkdir zdotdir for %s: %w", sessionID, zerr)
	}
	zshenv := filepath.Join(zdir, ".zshenv")
	if werr := writeFileZshenv(zshenv, []byte(zshenvContent()), 0o600); werr != nil {
		_ = os.RemoveAll(zdir)
		_ = os.Remove(rcPath)
		return "", nil, fmt.Errorf("guard: write zshenv for %s: %w", sessionID, werr)
	}
	return zdir, []string{"ZDOTDIR=" + zdir, "SSG_GUARD_RC=" + rcPath, "SSG_ZSH_BIN=" + shell}, nil
}
