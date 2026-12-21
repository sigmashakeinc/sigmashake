package ownedegress

import "strings"

type interpreter struct {
	inline     string
	inlineLong string
	unlock     string
	subcommand string
}

var interpreters = map[string]interpreter{
	"sh":      {inline: "c", inlineLong: "command rcfile init-file", unlock: "-s"},
	"bash":    {inline: "c", inlineLong: "command rcfile init-file", unlock: "-s"},
	"zsh":     {inline: "c", inlineLong: "command rcfile init-file", unlock: "-s"},
	"dash":    {inline: "c", inlineLong: "command rcfile init-file", unlock: "-s"},
	"python":  {inline: "cm", inlineLong: "", unlock: "-"},
	"python3": {inline: "cm", inlineLong: "", unlock: "-"},
	"node":    {inline: "epr", inlineLong: "eval print require import loader experimental-loader", unlock: "-"},
	"bun":     {inline: "epr", inlineLong: "eval print preload require import", unlock: "-", subcommand: "run"},
}

func checkPipeTarget(words []word) (shell bool, reason string) {
	prog := words[0]
	if prog.quoted {
		return false, "the program after the pipe is quoted"
	}
	args := words[1:]
	if _, ok := filterSpecs[prog.text]; ok {
		return false, filterArgsReason(prog.text, args)
	}
	in, ok := interpreters[prog.text]
	if !ok {
		return false, "the program after the pipe is not in the list: " + prog.text
	}
	if reason := interpreterArgs(in, args); reason != "" {
		return true, reason
	}
	return true, ""
}

func interpreterArgs(in interpreter, args []word) string {
	inlineLong := names(in.inlineLong)
	unlocked := false
	for i, a := range args {
		if unlocked {
			break
		}
		var reason string
		unlocked, reason = interpreterArg(in, inlineLong, i, a.text)
		if reason != "" {
			return reason
		}
	}
	return ""
}

func interpreterArg(in interpreter, inlineLong map[string]bool, i int, t string) (bool, string) {
	switch {
	case t == "--":
		return false, ""
	case t == "-":
		return in.unlock == "-", ""
	case strings.HasPrefix(t, "--"):
		if inlineLong[strings.SplitN(t[2:], "=", 2)[0]] {
			return false, "the option " + t + " runs code from the command line"
		}
		return false, ""
	case isShortCluster(t):
		return clusterArg(in, t)
	case i == 0 && in.subcommand != "" && t == in.subcommand:
		return false, ""
	}
	return false, "the program after the pipe reads a script file: " + t
}

func clusterArg(in interpreter, t string) (bool, string) {
	if strings.ContainsAny(t[1:], in.inline) {
		return false, "the option " + t + " runs code from the command line"
	}
	return in.unlock == "-s" && strings.Contains(t, "s"), ""
}

func isShortCluster(t string) bool {
	return len(t) > 1 && t[0] == '-' && t[1] != '-'
}
