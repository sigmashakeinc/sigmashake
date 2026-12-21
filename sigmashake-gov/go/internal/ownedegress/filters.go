package ownedegress

import "strings"

type filterSpec struct {
	flags   string
	values  string
	digits  bool
	pattern byte
	long    map[string]int
	minPos  int
	maxPos  int
}

var filterSpecs = map[string]filterSpec{
	"head": {flags: "qvz", values: "nc", digits: true},
	"tail": {flags: "qvz", values: "nc", digits: true},
	"wc":   {flags: "lwcmL"},
	"sort": {flags: "bdfghiMnrRsuVz"},
	"grep": {flags: "iIvwxcnoqsEFGPhHlLaz", values: "mABCe", digits: true, pattern: 'e', minPos: 1, maxPos: 1},
	"jq": {
		flags:  "nrjasScCMeR",
		maxPos: 1,
		long: map[string]int{
			"compact-output": 0, "raw-output": 0, "raw-output0": 0, "join-output": 0, "slurp": 0,
			"sort-keys": 0, "null-input": 0, "raw-input": 0, "exit-status": 0, "color-output": 0,
			"monochrome-output": 0, "ascii-output": 0, "tab": 0, "seq": 0, "indent": 1, "arg": 2, "argjson": 2,
		},
	},
}

var jqModuleWords = []string{"import", "include", "modulemeta"}

type filterWalk struct {
	prog  string
	spec  filterSpec
	args  []word
	i     int
	pos   int
	first string
	end   bool
}

func filterArgsReason(prog string, args []word) string {
	w := &filterWalk{prog: prog, spec: filterSpecs[prog], args: args}
	for w.i < len(w.args) {
		t := w.args[w.i].text
		w.i++
		if reason := w.step(t); reason != "" {
			return reason
		}
	}
	return w.finish()
}

func (w *filterWalk) step(t string) string {
	switch {
	case w.end || t == "-" || !strings.HasPrefix(t, "-"):
		w.positional(t)
	case t == "--":
		w.end = true
	case strings.HasPrefix(t, "--"):
		return w.longOption(t[2:])
	default:
		return w.shortOptions(t[1:])
	}
	return ""
}

func (w *filterWalk) finish() string {
	if w.pos < w.spec.minPos || w.pos > w.spec.maxPos {
		return "the program " + w.prog + " has a file argument or no pattern after the pipe"
	}
	if w.prog != "jq" {
		return ""
	}
	for _, m := range jqModuleWords {
		if strings.Contains(w.first, m) {
			return "the jq program loads a module or a file"
		}
	}
	return ""
}

func (w *filterWalk) positional(t string) {
	w.pos++
	if w.pos == 1 {
		w.first = t
	}
}

func (w *filterWalk) longOption(body string) string {
	name, _, hasVal := strings.Cut(body, "=")
	n, ok := w.spec.long[name]
	switch {
	case !ok:
		return "the option --" + name + " of " + w.prog + " is not accepted after a pipe"
	case hasVal:
		if n != 1 {
			return "the option --" + name + " has no single value"
		}
		return ""
	case w.i+n > len(w.args):
		return "the option --" + name + " has no value"
	}
	w.i += n
	return ""
}

func (w *filterWalk) shortOptions(body string) string {
	for j := 0; j < len(body); j++ {
		c := body[j]
		switch {
		case strings.IndexByte(w.spec.flags, c) >= 0, w.spec.digits && c >= '0' && c <= '9':
		case strings.IndexByte(w.spec.values, c) >= 0:
			return w.shortValue(c, body[j+1:])
		default:
			return "the option -" + string(c) + " of " + w.prog + " is not accepted after a pipe"
		}
	}
	return ""
}

func (w *filterWalk) shortValue(c byte, rest string) string {
	if rest == "" {
		if w.i >= len(w.args) {
			return "the option -" + string(c) + " has no value"
		}
		w.i++
	}
	if c == w.spec.pattern {
		w.pos++
	}
	return ""
}
