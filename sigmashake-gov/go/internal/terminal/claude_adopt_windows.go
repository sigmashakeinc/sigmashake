//go:build windows

package terminal

var windowsAdoptPass = &winPassCache{}

func init() { beginClaudeAdoptPass = windowsAdoptPass.begin }

func probeClaudeSession(s *Session, _, home string) claudeProbe {
	shell := acceptWindowsShellPid(s)
	if shell <= 0 {
		return claudeProbe{}
	}
	return probeClaudeWindowsPass(windowsAdoptPass, windowsProcTable, shell, windowsProcStart, windowsProcArgv, home)
}
