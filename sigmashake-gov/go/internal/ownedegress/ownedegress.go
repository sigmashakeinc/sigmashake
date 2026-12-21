package ownedegress

import "strings"

const maxCommandLen = 8192

type Result struct {
	OK        bool
	PipeShell bool
	Reason    string
}

func Match(command, domain string) bool {
	r := Check(command, domain)
	return r.OK && !r.PipeShell
}

func MatchPipeShell(command, domain string) bool {
	r := Check(command, domain)
	return r.OK && r.PipeShell
}

func refuse(reason string) Result { return Result{Reason: reason} }

func Check(command, domain string) Result {
	d, ok := normalizeDomain(domain)
	if !ok {
		return refuse("the domain value is not a plain domain")
	}
	if len(command) > maxCommandLen {
		return refuse("the command is too long")
	}
	if !strings.Contains(strings.ToLower(command), d) {
		return refuse("the command does not name the domain")
	}
	if strings.HasPrefix(command, "for ") {
		return checkLoop(command, d)
	}
	return checkPlain(command, d)
}

func checkPlain(command, d string) Result {
	for i := 0; i < len(command); i++ {
		if command[i] < ' ' || command[i] > '~' {
			return refuse("the command has a control or a non-ASCII character")
		}
	}
	segs, ops, reason := lex(command)
	if reason != "" {
		return refuse(reason)
	}
	return checkSegments(segs, ops, d)
}

func checkSegments(segs [][]word, ops []string, domain string) Result {
	rest, restOps, reason := stripCd(segs, ops)
	if reason != "" {
		return refuse(reason)
	}
	hasCd := len(rest) < len(segs)
	if len(restOps) > 1 || (len(restOps) == 1 && restOps[0] != "|") {
		return refuse("the command has an operator that the grammar does not accept")
	}
	info, reason := checkEgress(rest[0], domain)
	if reason != "" {
		return refuse(reason)
	}
	if hasCd && info.fileOut {
		return refuse("a cd prefix does not accept a command that saves a file")
	}
	if len(restOps) == 0 {
		return Result{OK: true}
	}
	return checkPipe(info, rest[1], hasCd)
}

func stripCd(segs [][]word, ops []string) ([][]word, []string, string) {
	if len(ops) == 0 || ops[0] != "&&" {
		return segs, ops, ""
	}
	if reason := checkCd(segs[0]); reason != "" {
		return nil, nil, reason
	}
	return segs[1:], ops[1:], ""
}

func checkPipe(info egressInfo, target []word, hasCd bool) Result {
	shell, reason := checkPipeTarget(target)
	switch {
	case reason != "":
		return refuse(reason)
	case shell && hasCd:
		return refuse("a cd prefix does not accept a pipe into a shell or an interpreter")
	case shell && info.userContent:
		return refuse("a user-content host does not accept a pipe into a shell or an interpreter")
	case shell && info.fileOut:
		return refuse("an egress command that saves a file does not accept a pipe into a shell or an interpreter")
	case shell && info.shellReason != "":
		return refuse(info.shellReason)
	}
	return Result{OK: true, PipeShell: shell}
}

func checkCd(seg []word) string {
	if len(seg) != 2 || seg[0].text != "cd" || seg[0].quoted {
		return "the part before && is not cd <path>"
	}
	p := seg[1].text
	if p == "" || strings.HasPrefix(p, "-") || strings.ContainsAny(p, "$*?[]") {
		return "the cd path is empty, is an option, or holds a variable or a glob"
	}
	return ""
}

type egressInfo struct {
	userContent bool
	fileOut     bool
	shellReason string
}

func checkEgress(seg []word, domain string) (egressInfo, string) {
	prog := seg[0]
	sp := specFor(prog.text)
	if prog.quoted || sp == nil {
		return egressInfo{}, "the command does not start with curl, wget, xh, http or https"
	}
	out, reason := parseOptions(prog.text, sp, seg[1:])
	if reason != "" {
		return egressInfo{}, reason
	}
	urls, write, items, reason := targets(prog.text, out)
	if reason != "" {
		return egressInfo{}, reason
	}
	write = write || out.write
	if reason := saveAndFollowReason(sp, out, urls, write); reason != "" {
		return egressInfo{}, reason
	}
	info, reason := checkHosts(urls, write, domain)
	info.fileOut = out.fileOut
	info.shellReason = shellReadOnly(prog.text, out, write, len(urls), items)
	return info, reason
}

func saveAndFollowReason(sp *spec, out parsed, urls []string, write bool) string {
	if out.saveName {
		for _, u := range urls {
			if reason := urlNameReason(u); reason != "" {
				return reason
			}
		}
	}
	return followWriteReason(sp, out, write)
}

func followWriteReason(sp *spec, out parsed, write bool) string {
	if !write {
		return ""
	}
	noRedirect := sp.redirectLimit == ""
	for _, o := range out.opts {
		if sp.follow[o.name] {
			return "the option " + o.name + " follows redirects, and the command sends data"
		}
		if o.name == sp.redirectLimit {
			noRedirect = o.val == "0"
		}
	}
	if !noRedirect {
		return "the program follows redirects by default, and the command sends data without --" + sp.redirectLimit + "=0"
	}
	return ""
}

func specFor(prog string) *spec {
	switch prog {
	case "curl":
		return curlSpec()
	case "wget":
		return wgetSpec()
	case "xh", "http", "https":
		return xhSpec()
	}
	return nil
}

func targets(prog string, out parsed) (urls []string, write bool, items int, reason string) {
	pos := out.positional
	if prog == "curl" || prog == "wget" {
		return pos, false, 0, ""
	}
	if len(pos) > 1 && isMethodWord(pos[0]) {
		write = !isReadMethod(pos[0])
		pos = pos[1:]
	}
	if len(pos) == 0 {
		return nil, false, 0, "the command has no URL"
	}
	for _, item := range pos[1:] {
		if itemSetsData(item) {
			write = true
		}
	}
	return pos[:1], write, len(pos) - 1, ""
}

func isMethodWord(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i] | 0x20; c < 'a' || c > 'z' {
			return false
		}
	}
	return s != ""
}

func itemSetsData(item string) bool {
	for i := 0; i < len(item); i++ {
		switch item[i] {
		case '=':
			if i+1 < len(item) && item[i+1] == '=' {
				return i+2 < len(item) && item[i+2] == '@'
			}
			return true
		case '@':
			return true
		case ':':
			return i+1 < len(item) && (item[i+1] == '=' || item[i+1] == '@')
		}
	}
	return false
}

func checkHosts(urls []string, write bool, domain string) (egressInfo, string) {
	if len(urls) == 0 {
		return egressInfo{}, "the command has no URL"
	}
	var info egressInfo
	for _, u := range urls {
		host, ok := hostOf(u)
		if !ok || !isOwned(host, domain) {
			return egressInfo{}, "a URL host is not the owned domain: " + u
		}
		info.userContent = info.userContent || IsUserContentHost(host)
	}
	if info.userContent && write {
		return egressInfo{}, "a user-content host does not accept a write"
	}
	return info, ""
}
