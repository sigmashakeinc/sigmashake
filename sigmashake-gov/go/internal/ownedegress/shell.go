package ownedegress

import "strings"

var shellOptions = map[string]map[string]bool{
	"curl": names("f s S L fail silent show-error location max-time retry H header url o output"),
}

var shellOutputOptions = names("o output")

func shellVariableReason(out parsed) string {
	for _, p := range out.positional {
		if strings.Contains(p, "$") {
			return "a URL or an item has a variable, and the shell changes it before the fetch"
		}
	}
	for _, o := range out.opts {
		if strings.Contains(o.val, "$") {
			return "the option " + o.name + " has a variable, and the shell changes it before the fetch"
		}
	}
	return ""
}

func shellReadOnly(prog string, out parsed, write bool, urls, items int) string {
	if write {
		return "a fetch that sends data does not accept a pipe into a shell or an interpreter"
	}
	if urls != 1 || items > 0 {
		return "a pipe into a shell or an interpreter needs exactly one URL and no request item"
	}
	if reason := shellVariableReason(out); reason != "" {
		return reason
	}
	allowed := shellOptions[prog]
	for _, o := range out.opts {
		switch {
		case !allowed[o.name]:
			return "the option " + o.name + " is not accepted before a pipe into a shell or an interpreter"
		case strings.HasPrefix(o.val, "@"):
			return "the option " + o.name + " reads a local file"
		case shellOutputOptions[o.name] && o.val != "-":
			return "the option " + o.name + " saves a file"
		}
	}
	return ""
}
