package terminal

import "strings"

var attachClientRefusers = map[string]func(argv []string) bool{
	"tmux":         argvIsTmuxAttach,
	"tmux: client": argvIsTmuxAttach,
	"screen":       argvIsScreenAttach,
	"zellij":       func(argv []string) bool { return argvHasWord(argv, "attach", "a") },
	"lxc":          func(argv []string) bool { return argvHasWord(argv, "exec", "shell", "console") },
	"incus":        func(argv []string) bool { return argvHasWord(argv, "exec", "shell", "console") },
	"multipass":    func(argv []string) bool { return argvHasWord(argv, "exec", "shell", "sh", "connect") },
	"aws":          argvIsAwsSSMSession,
	"tsh":          func(argv []string) bool { return argvHasWord(argv, "ssh", "join") },
}

func attachCallRefuses(comm string, pid int, argvOf func(int) ([]string, bool)) bool {
	refuses := attachClientRefusers[comm]
	if refuses == nil {
		return false
	}
	if argvOf == nil {
		return true
	}
	argv, ok := argvOf(pid)
	return !ok || refuses(argv)
}

func argvWordsBeforeDashes(argv []string) []string {
	if len(argv) < 2 {
		return nil
	}
	return containerArgsBeforeDashes(argv[1:])
}

func argvHasWord(argv []string, words ...string) bool {
	for _, a := range argvWordsBeforeDashes(argv) {
		low := strings.ToLower(a)
		for _, w := range words {
			if low == w {
				return true
			}
		}
	}
	return false
}

func argvIsAwsSSMSession(argv []string) bool {
	ssm := false
	for _, a := range argvWordsBeforeDashes(argv) {
		low := strings.ToLower(a)
		if low == "start-session" && ssm {
			return true
		}
		ssm = ssm || low == "ssm"
	}
	return false
}

const screenValueFlags = "ScehpstT"

func argvIsScreenAttach(argv []string) bool {
	for _, a := range argvWordsBeforeDashes(argv) {
		if len(a) < 2 || a[0] != '-' || a[1] == '-' {
			continue
		}
		for _, c := range a[1:] {
			if c == 'r' || c == 'R' || c == 'x' {
				return true
			}
			if strings.ContainsRune(screenValueFlags, c) {
				break
			}
		}
	}
	return false
}

const tmuxGlobalValueFlags = "LSfcT"

const tmuxNewSessionValueFlags = "cefFnstxy"

func tmuxClusterEndsWithValueFlag(a, valueFlags string) bool {
	for j := 1; j < len(a); j++ {
		if strings.IndexByte(valueFlags, a[j]) >= 0 {
			return j == len(a)-1
		}
	}
	return false
}

func tmuxVerbAt(args []string) (int, string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' {
			return i, a
		}
		if tmuxClusterEndsWithValueFlag(a, tmuxGlobalValueFlags) {
			i++
		}
	}
	return -1, ""
}

func tmuxSegments(args []string) [][]string {
	segs := [][]string{nil}
	for _, a := range args {
		if strings.HasSuffix(a, ";") && !strings.HasSuffix(a, `\;`) {
			if word := a[:len(a)-1]; word != "" {
				segs[len(segs)-1] = append(segs[len(segs)-1], word)
			}
			segs = append(segs, nil)
			continue
		}
		segs[len(segs)-1] = append(segs[len(segs)-1], a)
	}
	return segs
}

func argvIsTmuxAttach(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	at, _ := tmuxVerbAt(argv[1:])
	if at < 0 {
		return false
	}
	for _, seg := range tmuxSegments(argv[1+at:]) {
		if tmuxSegmentAttaches(seg) {
			return true
		}
	}
	return false
}

func tmuxSegmentAttaches(seg []string) bool {
	if len(seg) == 0 || seg[0] == "" {
		return false
	}
	verb := seg[0]
	if strings.HasPrefix("attach-session", verb) {
		return true
	}
	if verb != "new" && (len(verb) < 5 || !strings.HasPrefix("new-session", verb)) {
		return false
	}
	return tmuxNewSessionAttaches(seg[1:])
}

func tmuxNewSessionAttaches(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" || len(a) < 2 || a[0] != '-' {
			return false
		}
		if tmuxClusterHasFlagBeforeValue(a, 'A') {
			return true
		}
		if tmuxClusterEndsWithValueFlag(a, tmuxNewSessionValueFlags) {
			i++
		}
	}
	return false
}

func tmuxClusterHasFlagBeforeValue(a string, flag byte) bool {
	for j := 1; j < len(a); j++ {
		if a[j] == flag {
			return true
		}
		if strings.IndexByte(tmuxNewSessionValueFlags, a[j]) >= 0 {
			return false
		}
	}
	return false
}
