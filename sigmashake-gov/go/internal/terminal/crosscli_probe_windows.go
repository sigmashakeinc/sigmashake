//go:build windows

package terminal

import "golang.org/x/sys/windows"

func detectWinLiveAgent(s *Session) string {
	shell := acceptWindowsShellPid(s)
	if shell <= 0 {
		return ""
	}
	table, err := windowsProcTable()
	return winLiveAgentUnder(shell, table, err)
}

func detectCrossCLIAgent(s *Session) string {
	shell := acceptWindowsShellPid(s)
	if shell <= 0 {
		return ""
	}
	table, err := windowsProcTable()
	return winCrossCLIDecisionImg(shell, table, err, windowsProcArgv, windowsProcImage)
}

var windowsProcImage = readWindowsProcImage

const winImagePathChars = 32768

func readWindowsProcImage(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, winImagePathChars)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil || n == 0 || int(n) > len(buf) {
		return "", false
	}
	return windows.UTF16ToString(buf[:n]), true
}
