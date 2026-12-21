package ownedegress

import (
	"slices"
	"strings"
	"sync"
)

type spec struct {
	flag          map[string]bool
	value         map[string]bool
	attached      map[string]bool
	dest          map[string]bool
	write         map[string]bool
	fileOut       map[string]bool
	dashOnly      map[string]bool
	follow        map[string]bool
	redirectLimit string
	serverName    map[string]bool
}

func names(list string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(list) {
		m[n] = true
	}
	return m
}

func letters(s string) map[string]bool {
	m := map[string]bool{}
	for _, c := range s {
		m[string(c)] = true
	}
	return m
}

func union(sets ...map[string]bool) map[string]bool {
	m := map[string]bool{}
	for _, s := range sets {
		for k := range s {
			m[k] = true
		}
	}
	return m
}

var curlSpec = sync.OnceValue(func() *spec {
	return &spec{
		flag: union(letters("0123461#aBfgGhiIjJklLMnNOpqRsSvVZ"), names(
			"silent show-error fail fail-with-body fail-early location compressed verbose "+
				"head include insecure get globoff remote-name remote-name-all remote-header-name no-buffer "+
				"no-progress-meter progress-bar create-dirs junk-session-cookies http1.0 http1.1 http2 "+
				"http2-prior-knowledge http3 ipv4 ipv6 tcp-nodelay tcp-fastopen anyauth basic digest negotiate "+
				"ntlm netrc netrc-optional no-keepalive no-sessionid raw trace-time disable show-headers "+
				"parallel parallel-immediate retry-connrefused retry-all-errors post301 post302 post303 "+
				"path-as-is tr-encoding styled-output no-styled-output ssl-no-revoke tlsv1 tlsv1.0 tlsv1.1 "+
				"tlsv1.2 tlsv1.3 no-clobber xattr no-alpn")),
		value: union(letters("AbcCdDeEFHmoPQrtTuUwXyYz"), names(
			"user-agent cookie cookie-jar continue-at data data-raw data-binary data-urlencode data-ascii "+
				"dump-header referer form form-string header max-time connect-timeout output output-dir request "+
				"retry retry-delay retry-max-time range upload-file user write-out limit-rate max-filesize "+
				"max-redirs cacert capath cert key json url-query time-cond speed-limit speed-time "+
				"expect100-timeout oauth2-bearer tls-max ciphers tls13-ciphers url variable stderr trace "+
				"trace-ascii etag-save etag-compare cert-type key-type pass local-port parallel-max aws-sigv4")),
		dest: union(letters("xK:"), names(
			"proxy preproxy socks4 socks4a socks5 socks5-hostname connect-to resolve config next doh-url "+
				"interface unix-socket abstract-unix-socket dns-servers dns-interface dns-ipv4-addr "+
				"dns-ipv6-addr haproxy-protocol haproxy-clientip alt-svc")),
		write: union(letters("dFT"), names(
			"data data-raw data-binary data-urlencode data-ascii form form-string upload-file json")),
		fileOut: union(letters("oDcO"), names(
			"output output-dir dump-header cookie-jar trace trace-ascii stderr etag-save remote-name "+
				"remote-name-all create-dirs xattr")),
		dashOnly:   union(letters("D"), names("dump-header trace trace-ascii stderr")),
		serverName: union(letters("J"), names("remote-header-name")),
		follow:     union(letters("L"), names("location")),
	}
})

var wgetSpec = sync.OnceValue(func() *spec {
	return &spec{
		flag: union(letters("qvScNrkKpmEdx46FL"), names(
			"quiet verbose no-verbose server-response continue timestamping recursive convert-links "+
				"page-requisites no-parent no-directories no-host-directories no-clobber no-check-certificate "+
				"no-cache no-cookies no-http-keep-alive content-disposition trust-server-names adjust-extension "+
				"spider ipv4 ipv6 inet4-only inet6-only force-directories mirror retry-connrefused show-progress "+
				"no-hsts")),
		value: union(letters("OoatTwPUlQAR"), names(
			"output-document output-file append-output tries timeout wait waitretry read-timeout dns-timeout "+
				"connect-timeout limit-rate user-agent header referer load-cookies save-cookies directory-prefix "+
				"user password http-user http-password level quota accept reject accept-regex reject-regex "+
				"cut-dirs ca-certificate certificate private-key default-page max-redirect progress "+
				"post-data post-file method body-data body-file")),
		attached: letters("n"),
		dest: union(letters("eiBHDY"), names(
			"execute input-file base span-hosts domains proxy config bind-address")),
		write: names("post-data post-file method body-data body-file"),
		fileOut: union(letters("OoarmP"), names(
			"output-document output-file append-output directory-prefix save-cookies mirror recursive")),
		serverName:    names("content-disposition trust-server-names"),
		redirectLimit: "max-redirect",
	}
})

var xhSpec = sync.OnceValue(func() *spec {
	return &spec{
		flag: union(letters("vqfjFhbdcIS46"), names(
			"verbose quiet form json multipart follow check-status headers body download continue "+
				"ignore-stdin stream offline curl curl-long native-tls ipv4 ipv6 https ignore-netrc")),
		value: union(letters("Aaomps"), names(
			"print pretty style auth auth-type bearer max-redirects timeout output verify cert cert-key "+
				"ca-cert session session-read-only http-version raw response-charset response-mime "+
				"format-options default-scheme")),
		dest:    names("proxy resolve interface unix-socket"),
		write:   union(letters("f"), names("form multipart raw")),
		fileOut: union(letters("odc"), names("output download continue session")),
		follow:  union(letters("F"), names("follow")),
	}
})

type parsed struct {
	positional []string
	opts       []optUse
	write      bool
	fileOut    bool
	saveName   bool
}

type optUse struct {
	name string
	val  string
}

type optionParser struct {
	prog string
	sp   *spec
	args []word
	i    int
	out  parsed
	end  bool
	bad  string
}

func parseOptions(prog string, sp *spec, args []word) (parsed, string) {
	p := &optionParser{prog: prog, sp: sp, args: args}
	for p.i < len(p.args) {
		text := p.args[p.i].text
		p.i++
		var reason string
		switch {
		case p.end || text == "-" || !strings.HasPrefix(text, "-"):
			p.out.positional = append(p.out.positional, text)
		case text == "--":
			p.end = true
		case strings.HasPrefix(text, "--"):
			reason = p.long(text[2:])
		default:
			reason = p.short(text[1:])
		}
		if reason != "" {
			return parsed{}, reason
		}
	}
	if p.bad != "" {
		return parsed{}, p.bad
	}
	p.out.saveName = savesByURLName(prog, p.out.opts)
	p.out.fileOut = p.out.fileOut || p.out.saveName
	return p.out, ""
}

func savesByURLName(prog string, opts []optUse) bool {
	has := func(want ...string) bool {
		for _, o := range opts {
			if slices.Contains(want, o.name) {
				return true
			}
		}
		return false
	}
	switch prog {
	case "curl":
		return has("O", "remote-name", "remote-name-all")
	case "wget":
		return !has("O", "output-document", "spider")
	}
	return has("d", "download")
}

func (p *optionParser) next(name string) (string, string) {
	if p.i >= len(p.args) {
		return "", "the option " + name + " has no value"
	}
	v := p.args[p.i].text
	p.i++
	return v, ""
}

func (p *optionParser) long(body string) string {
	name, val, hasVal := strings.Cut(body, "=")
	switch {
	case p.sp.dest[name]:
		return "the option --" + name + " moves the request or reads more options"
	case p.sp.flag[name]:
		if hasVal {
			return "the option --" + name + " takes no value"
		}
		p.note(name, "")
		return ""
	case p.sp.value[name]:
		if !hasVal {
			var reason string
			if val, reason = p.next("--" + name); reason != "" {
				return reason
			}
		}
		p.note(name, val)
		return ""
	}
	return "the option --" + name + " is not in the option table"
}

func (p *optionParser) short(body string) string {
	for j := 0; j < len(body); j++ {
		c := string(body[j])
		switch {
		case p.sp.dest[c]:
			return "the option -" + c + " moves the request or reads more options"
		case p.sp.flag[c]:
			p.note(c, "")
		case p.sp.value[c] || p.sp.attached[c]:
			return p.shortValue(c, body[j+1:])
		default:
			return "the option -" + c + " is not in the option table"
		}
	}
	return ""
}

func (p *optionParser) shortValue(c, rest string) string {
	val := rest
	if val == "" {
		if p.sp.attached[c] {
			return "the option -" + c + " needs a value in the same word"
		}
		var reason string
		if val, reason = p.next("-" + c); reason != "" {
			return reason
		}
	}
	p.note(c, val)
	return ""
}

func (p *optionParser) note(name, val string) {
	p.out.opts = append(p.out.opts, optUse{name: name, val: val})
	if p.sp.write[name] {
		p.out.write = true
	}
	if p.sp.fileOut[name] && !isDiscard(val) {
		p.out.fileOut = true
		p.refuseOnce(p.fileReason(name, val))
	}
	if p.sp.serverName[name] {
		p.refuseOnce("the option " + name + " lets the server choose the file name")
	}
	if p.prog == "curl" {
		p.noteCurl(name, val)
	}
}

func (p *optionParser) noteCurl(name, val string) {
	switch name {
	case "X", "request":
		if !isReadMethod(val) {
			p.out.write = true
		}
	case "url":
		p.out.positional = append(p.out.positional, val)
	case "w", "write-out":
		p.refuseOnce(writeOutReason(val))
	case "H", "header":
		if strings.HasPrefix(val, "@") {
			p.out.write = true
		}
	case "url-query":
		if strings.Contains(val, "@") {
			p.out.write = true
		}
	}
}

func (p *optionParser) refuseOnce(reason string) {
	if p.bad == "" {
		p.bad = reason
	}
}

func (p *optionParser) fileReason(name, val string) string {
	switch {
	case p.sp.dashOnly[name]:
		return "the option " + name + " saves a file, and the grammar accepts only - for it"
	case p.sp.flag[name]:
		return ""
	}
	return outPathReason(val)
}

func isReadMethod(m string) bool {
	return strings.EqualFold(m, "GET") || strings.EqualFold(m, "HEAD")
}
