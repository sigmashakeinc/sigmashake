package cli

import "os"

func wfResolvePosixShellOS() string {
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	pfx86 := os.Getenv("ProgramFiles(x86)")
	if pfx86 == "" {
		pfx86 = `C:\Program Files (x86)`
	}
	lad := os.Getenv("LOCALAPPDATA")
	candidates := []string{
		pf + `\Git\bin\sh.exe`,
		pf + `\Git\usr\bin\sh.exe`,
		pfx86 + `\Git\bin\sh.exe`,
	}
	if lad != "" {
		candidates = append(candidates, lad+`\Programs\Git\bin\sh.exe`)
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return "sh"
}
