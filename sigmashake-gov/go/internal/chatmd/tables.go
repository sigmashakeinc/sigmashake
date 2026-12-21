package chatmd

import (
	"regexp"
	"strconv"
	"strings"
)

type Flavor int

const (
	Discord Flavor = iota
	Slack
)

func FlavorFor(provider string) Flavor {
	if provider == "slack" {
		return Slack
	}
	return Discord
}

const maxAlignedWidth = 60

func Format(text, provider string, max int) []string {
	return Chunk(RenderTables(text, FlavorFor(provider)), max)
}

type align int

const (
	alignLeft align = iota
	alignRight
	alignCenter
)

type table struct {
	header []string
	align  []align
	rows   [][]string
}

var (
	delimCellRe = regexp.MustCompile(`^:?-+:?$`)
	brRe        = regexp.MustCompile(`(?i)<br\s*/?>`)
	linkRe      = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	codeSpanRe  = regexp.MustCompile("`([^`]+)`")
	codeTokRe   = regexp.MustCompile("\x00([0-9]+)\x00")
	boldRe      = regexp.MustCompile(`\*\*(.+?)\*\*`)
	strikeRe    = regexp.MustCompile(`~~(.+?)~~`)
	starEmRe    = regexp.MustCompile(`(^|[^\p{L}\p{N}_*])\*([^*\s](?:[^*]*[^*\s])?)\*($|[^\p{L}\p{N}_*])`)
	underEmRe   = regexp.MustCompile(`(^|[^\p{L}\p{N}_])_([^_\s](?:[^_]*[^_\s])?)_($|[^\p{L}\p{N}_])`)
	slackLinkRe = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)]*)\)`)
	underlineRe = regexp.MustCompile(`(^|[^\p{L}\p{N}_])__(.+?)__($|[^\p{L}\p{N}_])`)
)

func RenderTables(text string, f Flavor) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.Contains(text, "|") {
		return text
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	var fch byte
	fn := 0
	for i := 0; i < len(lines); {
		ln := lines[i]
		if fn > 0 {
			out = append(out, ln)
			if closesFence(ln, fch, fn) {
				fn = 0
			}
			i++
			continue
		}
		if ch, n, ok := openFence(ln); ok {
			fch, fn = ch, n
			out = append(out, ln)
			i++
			continue
		}
		t, next, ok := parseTable(lines, i)
		if !ok {
			out = append(out, ln)
			i++
			continue
		}
		out = appendRenderedTable(out, lines, t, next, f)
		i = next
	}
	return strings.Join(out, "\n")
}

func appendRenderedTable(out, lines []string, t table, next int, f Flavor) []string {
	if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
		out = append(out, "")
	}
	out = append(out, renderTable(t, f)...)
	if next < len(lines) && strings.TrimSpace(lines[next]) != "" {
		out = append(out, "")
	}
	return out
}

func parseTable(lines []string, i int) (table, int, bool) {
	if i+1 >= len(lines) || !strings.Contains(lines[i], "|") || !strings.Contains(lines[i+1], "|") {
		return table{}, 0, false
	}
	al, ok := parseDelimiter(lines[i+1])
	if !ok {
		return table{}, 0, false
	}
	header := splitRow(lines[i])
	if len(header) != len(al) {
		return table{}, 0, false
	}
	t := table{header: header, align: al}
	var j int
	t.rows, j = parseTableRows(lines, i+2, len(header))
	return t, j, true
}

func parseTableRows(lines []string, start, width int) ([][]string, int) {
	var rows [][]string
	j := start
	for ; j < len(lines); j++ {
		ln := lines[j]
		if strings.TrimSpace(ln) == "" || !strings.Contains(ln, "|") {
			break
		}
		if _, _, fenced := openFence(ln); fenced {
			break
		}
		row := splitRow(ln)
		for len(row) < width {
			row = append(row, "")
		}
		rows = append(rows, row[:width])
	}
	return rows, j
}

func parseDelimiter(line string) ([]align, bool) {
	cells := rawCells(line)
	if len(cells) == 0 {
		return nil, false
	}
	al := make([]align, len(cells))
	for i, c := range cells {
		c = strings.TrimSpace(c)
		if !delimCellRe.MatchString(c) {
			return nil, false
		}
		left, right := strings.HasPrefix(c, ":"), strings.HasSuffix(c, ":")
		switch {
		case left && right:
			al[i] = alignCenter
		case right:
			al[i] = alignRight
		default:
			al[i] = alignLeft
		}
	}
	return al, true
}

func rawCells(line string) []string {
	s := strings.TrimSpace(line)
	rs := []rune(s)
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(rs); i++ {
		switch {
		case rs[i] == '\\' && i+1 < len(rs) && rs[i+1] == '|':
			cur.WriteString(`\|`)
			i++
		case rs[i] == '|':
			cells = append(cells, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(rs[i])
		}
	}
	cells = append(cells, cur.String())
	if strings.HasPrefix(s, "|") {
		cells = cells[1:]
	}
	if n := len(cells); n > 0 && strings.TrimSpace(cells[n-1]) == "" {
		cells = cells[:n-1]
	}
	return cells
}

func splitRow(line string) []string {
	cells := rawCells(line)
	for i, c := range cells {
		cells[i] = cleanCell(c)
	}
	return cells
}

func cleanCell(c string) string {
	c = strings.ReplaceAll(strings.TrimSpace(c), `\|`, "|")
	c = brRe.ReplaceAllString(c, " ")
	c = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7F {
			return -1
		}
		return r
	}, c)
	return strings.TrimSpace(c)
}

func stripInline(s string) string {
	var codes []string
	s = codeSpanRe.ReplaceAllStringFunc(s, func(m string) string {
		codes = append(codes, m[1:len(m)-1])
		return "\x00" + strconv.Itoa(len(codes)-1) + "\x00"
	})
	s = linkRe.ReplaceAllString(s, "$1")
	s = boldRe.ReplaceAllString(s, "$1")
	s = strikeRe.ReplaceAllString(s, "$1")
	for _, re := range []*regexp.Regexp{underlineRe, starEmRe, underEmRe} {
		for {
			n := re.ReplaceAllString(s, "$1$2$3")
			if n == s {
				break
			}
			s = n
		}
	}
	return codeTokRe.ReplaceAllStringFunc(s, func(m string) string {
		k, _ := strconv.Atoi(m[1 : len(m)-1])
		return codes[k]
	})
}

func renderTable(t table, f Flavor) []string {
	aligned := renderAligned(t)
	if len(t.rows) == 0 || widest(aligned) <= maxAlignedWidth {
		return fenced(aligned)
	}
	if rec := renderRecords(t, f); len(rec) > 0 {
		return rec
	}
	return fenced(aligned)
}

func fenced(lines []string) []string {
	out := make([]string, 0, len(lines)+2)
	out = append(out, "```")
	out = append(out, lines...)
	return append(out, "```")
}

func widest(lines []string) int {
	w := 0
	for _, ln := range lines {
		w = max(w, Width(ln))
	}
	return w
}

func renderAligned(t table) []string {
	n := len(t.header)
	rows := make([][]string, 0, len(t.rows)+1)
	for _, r := range append([][]string{t.header}, t.rows...) {
		cr := make([]string, n)
		for i, c := range r {
			cr[i] = strings.ReplaceAll(stripInline(c), "```", "'''")
		}
		rows = append(rows, cr)
	}
	widths := make([]int, n)
	for i := range widths {
		widths[i] = 1
	}
	for _, r := range rows {
		for i, c := range r {
			widths[i] = max(widths[i], Width(c))
		}
	}
	line := func(r []string) string {
		cells := make([]string, n)
		for i, c := range r {
			cells[i] = pad(c, widths[i], t.align[i])
		}
		return strings.TrimRight(strings.Join(cells, "  "), " ")
	}
	out := make([]string, 0, len(rows)+1)
	out = append(out, line(rows[0]))
	seps := make([]string, n)
	for i, w := range widths {
		seps[i] = strings.Repeat("─", w)
	}
	out = append(out, strings.Join(seps, "  "))
	for _, r := range rows[1:] {
		out = append(out, line(r))
	}
	return out
}

func pad(s string, w int, a align) string {
	d := w - Width(s)
	if d <= 0 {
		return s
	}
	switch a {
	case alignRight:
		return strings.Repeat(" ", d) + s
	case alignCenter:
		l := d / 2
		return strings.Repeat(" ", l) + s + strings.Repeat(" ", d-l)
	}
	return s + strings.Repeat(" ", d)
}

func renderRecords(t table, f Flavor) []string {
	var out []string
	for _, r := range t.rows {
		var parts []string
		for i := 1; i < len(r); i++ {
			switch {
			case r[i] == "":
			case t.header[i] == "":
				parts = append(parts, r[i])
			default:
				parts = append(parts, t.header[i]+": "+r[i])
			}
		}
		rest := recordText(strings.Join(parts, " · "), f)
		title := strings.TrimSpace(recordText(boldRe.ReplaceAllString(r[0], "$1"), f))
		var ln string
		switch {
		case title == "":
			ln = rest
		case rest == "":
			ln = bold(title, f)
		default:
			ln = bold(title, f) + " — " + rest
		}
		if ln != "" {
			if _, _, ok := openFence(ln); ok {
				ln = "​" + ln
			}
			out = append(out, ln)
		}
	}
	return out
}

func recordText(s string, f Flavor) string {
	s = strings.ReplaceAll(s, "```", "'''")
	s = strings.ReplaceAll(s, "~~~", "'''")
	if f == Slack {
		s = boldRe.ReplaceAllString(s, "*$1*")
		s = slackLinkRe.ReplaceAllString(s, "$1 ($2)")
	}
	return s
}

func bold(s string, f Flavor) string {
	if f == Slack {
		return "*" + s + "*"
	}
	return "**" + s + "**"
}
