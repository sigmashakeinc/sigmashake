package chatbridge

import (
	"strconv"
	"strings"
)

const vtMaxRows = 2000

type vtScreen struct {
	rows       [][]rune
	r, c       int
	base       int
	cols       int
	height     int
	saveR      int
	saveC      int
	faint      bool
	trackFaint bool
}

const faintBase rune = 0x200000

func RenderScreen(raw string, cols, height, maxLines int) string {
	return renderScreen(raw, cols, height, maxLines, false, nil)
}

func RenderScreenInput(raw string, cols, height, maxLines int) string {
	return renderScreen(raw, cols, height, maxLines, true, nil)
}

func RenderScreenInputKeep(raw string, cols, height, maxLines int, keep func(faint string) bool) string {
	return renderScreen(raw, cols, height, maxLines, true, keep)
}

func RenderScreenInputKeepFaint(raw string, cols, height, maxLines int, keep func(faint string) bool) (screen string, faint []int) {
	return renderScreenFaint(raw, cols, height, maxLines, true, keep)
}

func RenderScreenInputFaint(raw string, cols, height, maxLines int) (screen string, faint []int) {
	return renderScreenFaint(raw, cols, height, maxLines, true, nil)
}

func renderScreen(raw string, cols, height, maxLines int, dropFaintPrompt bool, keep func(string) bool) string {
	screen, _ := renderScreenFaint(raw, cols, height, maxLines, dropFaintPrompt, keep)
	return screen
}

func renderScreenFaint(raw string, cols, height, maxLines int, dropFaintPrompt bool, keep func(string) bool) (string, []int) {
	if cols <= 0 {
		cols = 80
	}
	if height <= 0 {
		height = 24
	}
	height = min(height, vtMaxRows)
	v := &vtScreen{cols: cols, height: height, trackFaint: dropFaintPrompt}
	v.feed([]rune(raw))
	lines, faint := rowsText(v.rows, dropFaintPrompt, keep)
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	faint = faint[:len(lines)]
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
		faint = faint[len(faint)-maxLines:]
	}
	return strings.Join(lines, "\n"), faint
}

func rowsText(rows [][]rune, dropFaint bool, keep func(string) bool) (lines []string, faint []int) {
	lines = make([]string, len(rows))
	faint = make([]int, len(rows))
	boxFrom, boxTo, wrappedPrompt := -1, -1, -1
	if dropFaint {
		boxFrom, boxTo, wrappedPrompt = faintDropBox(rows, keep)
	}
	for i, row := range rows {
		lines[i] = rowText(row, dropFaint && i != wrappedPrompt, i >= boxFrom && i < boxTo, keep)
		if dropFaint {
			faint[i] = faintCount(row)
		}
	}
	return lines, faint
}

func faintDropBox(rows [][]rune, keep func(string) bool) (from, to, wrappedPrompt int) {
	from, to = boxContinuationRows(rows)
	if from <= 0 {
		return from, to, -1
	}
	if keepsWrappedHint(rows, from, to, keep) {
		return -1, -1, from - 1
	}
	if keepsFaintPrompt(rows[from-1], keep) {
		return -1, -1, -1
	}
	return from, to, -1
}

func keepsWrappedHint(rows [][]rune, from, to int, keep func(string) bool) bool {
	if keep == nil {
		return false
	}
	glyph := promptGlyphIndex(rows[from-1])
	parts := []string{onlyFaintAfter(rows[from-1], glyph)}
	for _, row := range rows[from:to] {
		t := onlyFaintAfter(row, -1)
		if t == "" && strings.TrimSpace(rowText(row, false, false, nil)) != "" {
			return false
		}
		parts = append(parts, t)
	}
	if parts[0] == "" {
		return false
	}
	return keep(strings.Join(strings.Fields(strings.Join(parts, " ")), " ")) || keep(strings.Join(parts, ""))
}

func faintCount(row []rune) int {
	glyph := promptGlyphIndex(row)
	n := 0
	for i, r := range row {
		if r < faintBase || i <= glyph {
			continue
		}
		if c := r - faintBase; c != ' ' && c != '\u00a0' {
			n++
		}
	}
	return n
}

func rowText(row []rune, dropFaint, boxRow bool, keep func(string) bool) string {
	out := make([]rune, len(row))
	glyph := -1
	if dropFaint {
		glyph = promptGlyphIndex(row)
	}
	if glyph >= 0 && keepsFaintPrompt(row, keep) {
		glyph = -1
		dropFaint = false
	}
	for i, r := range row {
		out[i] = faintCellRune(r, i > glyph && glyph >= 0, dropFaint && boxRow)
	}
	if glyph >= 0 {
		return strings.TrimRight(string(out), " \u00a0")
	}
	return strings.TrimRight(string(out), " ")
}

func faintCellRune(r rune, afterGlyph, blankAll bool) rune {
	if r < faintBase {
		return r
	}
	if afterGlyph || blankAll {
		return ' '
	}
	return r - faintBase
}

func keepsFaintPrompt(row []rune, keep func(string) bool) bool {
	glyph := promptGlyphIndex(row)
	return glyph >= 0 && keep != nil && keep(onlyFaintAfter(row, glyph))
}

func onlyFaintAfter(row []rune, glyph int) string {
	var b strings.Builder
	for _, r := range row[glyph+1:] {
		if r >= faintBase {
			b.WriteRune(r - faintBase)
			continue
		}
		if r != ' ' && r != '\u00a0' && r != '│' {
			return ""
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(strings.Trim(b.String(), "│"))
}

func boxContinuationRows(rows [][]rune) (from, to int) {
	for i := len(rows) - 1; i >= 1; i-- {
		if promptGlyphIndex(rows[i]) < 0 || !ruleRow(rows[i-1]) {
			continue
		}
		if ruleClosesBoxAbove(rows, i-1) {
			return -1, -1
		}
		if to = closingRuleIndex(rows, i+1); to < 0 {
			return -1, -1
		}
		return i + 1, to
	}
	return -1, -1
}

func closingRuleIndex(rows [][]rune, from int) int {
	for j := from; j < len(rows); j++ {
		if ruleRow(rows[j]) {
			return j
		}
	}
	return -1
}

func ruleRow(row []rune) bool {
	for _, r := range row {
		if r >= faintBase {
			r -= faintBase
		}
		switch r {
		case ' ', '\u00a0', '\t':
			continue
		case '─', '━', '╭', '╰':
			return true
		}
		return false
	}
	return false
}

func ruleClosesBoxAbove(rows [][]rune, r int) bool {
	for k := r - 1; k >= 0; k-- {
		if !ruleRow(rows[k]) {
			continue
		}
		return k+1 < r && promptGlyphIndex(rows[k+1]) >= 0
	}
	return false
}

func promptGlyphIndex(row []rune) int {
	for i, r := range row {
		if r >= faintBase {
			r -= faintBase
		}
		switch r {
		case ' ', '\u00a0', '│':
			continue
		case '❯', '›', '>':
			return i
		}
		return -1
	}
	return -1
}

func (v *vtScreen) feed(in []rune) {
	for i := 0; i < len(in); {
		ch := in[i]
		switch {
		case ch == 0x1b:
			i = v.escape(in, i)
			continue
		case ch == '\r':
			v.c = 0
		case ch == '\n':
			v.lineFeed()
		case ch == '\b':
			if v.c > 0 {
				v.c--
			}
		case ch == '\t':
			v.c = min((v.c/8+1)*8, v.cols)
		case ch < 0x20 || ch == 0x7f:
		default:
			v.put(ch)
		}
		i++
	}
}

func (v *vtScreen) escape(in []rune, i int) int {
	if i+1 >= len(in) {
		return len(in)
	}
	switch in[i+1] {
	case '[':
		return v.escapeCSI(in, i)
	case ']':
		return skipOSC(in, i)
	case '(', ')', '*', '+':
		return min(i+3, len(in))
	case '7', '8', 'D', 'M':
		v.simpleEscape(in[i+1])
	}
	return i + 2
}

func (v *vtScreen) simpleEscape(final rune) {
	switch final {
	case '7':
		v.saveR, v.saveC = v.r, v.c
	case '8':
		v.r, v.c = v.saveR, v.saveC
		v.clamp()
	case 'D':
		v.lineFeed()
	case 'M':
		v.r = max(v.base, v.r-1)
	}
}

func skipRange(in []rune, j int, lo, hi rune) int {
	for j < len(in) && in[j] >= lo && in[j] <= hi {
		j++
	}
	return j
}

func (v *vtScreen) escapeCSI(in []rune, i int) int {
	j := skipRange(in, i+2, 0x30, 0x3f)
	params := string(in[i+2 : j])
	j = skipRange(in, j, 0x20, 0x2f)
	if j >= len(in) {
		return len(in)
	}
	v.csi(params, in[j])
	return j + 1
}

func skipOSC(in []rune, i int) int {
	for j := i + 2; j < len(in); j++ {
		switch in[j] {
		case 0x07:
			return j + 1
		case 0x1b:
			if j+1 < len(in) && in[j+1] == '\\' {
				return j + 2
			}
			return j
		}
	}
	return len(in)
}

func csiNums(params string, def int) []int {
	var out []int
	for _, f := range strings.Split(params, ";") {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			n = def
		}
		out = append(out, n)
	}
	return out
}

var csiHandlers = map[rune]func(v *vtScreen, params string, n int){
	'A': func(v *vtScreen, _ string, n int) { v.r = v.up(n) },
	'B': func(v *vtScreen, _ string, n int) { v.r = v.down(n) },
	'C': func(v *vtScreen, _ string, n int) { v.c = min(v.c+v.horizontal(n), v.cols) },
	'D': func(v *vtScreen, _ string, n int) { v.c = max(0, v.c-v.horizontal(n)) },
	'E': func(v *vtScreen, _ string, n int) { v.r, v.c = v.down(n), 0 },
	'F': func(v *vtScreen, _ string, n int) { v.r, v.c = v.up(n), 0 },
	'G': func(v *vtScreen, _ string, n int) { v.c = v.horizontal(n) - 1 },
	'H': func(v *vtScreen, p string, _ int) { v.cursorPosition(p) },
	'f': func(v *vtScreen, p string, _ int) { v.cursorPosition(p) },
	'J': func(v *vtScreen, p string, _ int) { v.eraseDisplay(csiNums(p, 0)[0]) },
	'K': func(v *vtScreen, p string, _ int) { v.eraseLine(csiNums(p, 0)[0]) },
	'X': func(v *vtScreen, _ string, n int) { v.eraseChars(n) },
}

func (v *vtScreen) vertical(n int) int { return max(0, min(n, vtMaxRows)) }

func (v *vtScreen) horizontal(n int) int { return max(0, min(n, v.cols)) }

func (v *vtScreen) bottom() int { return v.base + v.height - 1 }

func (v *vtScreen) up(n int) int { return max(v.base, v.r-v.vertical(n)) }

func (v *vtScreen) down(n int) int { return min(v.r+v.vertical(n), v.bottom()) }

func (v *vtScreen) lineFeed() {
	v.clamp()
	v.r++
	v.base = max(v.base, v.r-v.height+1)
	v.ensureRow()
}

func (v *vtScreen) clamp() {
	v.r = max(v.base, min(v.r, v.bottom()))
	v.c = max(0, min(v.c, v.cols))
}

func (v *vtScreen) csi(params string, final rune) {
	if strings.ContainsAny(params, "?>=<") {
		return
	}
	if final == 'm' {
		v.sgr(params)
		return
	}
	if h, ok := csiHandlers[final]; ok {
		h(v, params, csiCount(params))
	}
}

func (v *vtScreen) sgr(params string) {
	toks := strings.Split(params, ";")
	for i := 0; i < len(toks); i++ {
		head, _, colon := strings.Cut(toks[i], ":")
		n, _ := strconv.Atoi(head)
		switch n {
		case 0, 22:
			v.faint = false
		case 2:
			v.faint = true
		case 38, 48, 58:
			if colon {
				continue
			}
			if i+1 < len(toks) {
				switch toks[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				}
			}
		}
	}
}

func csiCount(params string) int {
	if n := csiNums(params, 1)[0]; n > 0 {
		return n
	}
	return 1
}

func (v *vtScreen) cursorPosition(params string) {
	n := csiNums(params, 1)
	row, col := n[0], 1
	if len(n) > 1 {
		col = n[1]
	}
	row, col = max(1, min(row, v.height)), max(1, min(col, v.cols))
	v.r, v.c = v.base+row-1, col-1
}

func (v *vtScreen) eraseChars(n int) {
	v.ensureRow()
	row := v.rows[v.r]
	for k := 0; k < v.horizontal(n) && v.c+k < len(row); k++ {
		row[v.c+k] = ' '
	}
}

func (v *vtScreen) ensureRow() {
	v.clamp()
	for len(v.rows) <= v.r {
		v.rows = append(v.rows, nil)
	}
	if len(v.rows) > vtMaxRows {
		drop := len(v.rows) - vtMaxRows
		v.rows = v.rows[drop:]
		v.r = max(0, v.r-drop)
		v.base = max(0, v.base-drop)
		v.saveR = max(0, v.saveR-drop)
	}
}

func (v *vtScreen) put(ch rune) {
	v.clamp()
	if v.c >= v.cols {
		v.lineFeed()
		v.c = 0
	}
	v.ensureRow()
	row := v.rows[v.r]
	for len(row) <= v.c {
		row = append(row, ' ')
	}
	if v.faint && v.trackFaint {
		ch += faintBase
	}
	row[v.c] = ch
	v.rows[v.r] = row
	v.c++
}

func (v *vtScreen) eraseLine(mode int) {
	v.ensureRow()
	row := v.rows[v.r]
	switch mode {
	case 0:
		if v.c < len(row) {
			v.rows[v.r] = row[:v.c]
		}
	case 1:
		for k := 0; k <= v.c && k < len(row); k++ {
			row[k] = ' '
		}
	default:
		v.rows[v.r] = nil
	}
}

func (v *vtScreen) eraseDisplay(mode int) {
	switch mode {
	case 0:
		v.eraseLine(0)
		if v.r+1 < len(v.rows) {
			v.rows = v.rows[:v.r+1]
		}
	case 1:
		for k := 0; k < v.r && k < len(v.rows); k++ {
			v.rows[k] = nil
		}
		v.eraseLine(1)
	default:
		v.rows = nil
		v.r, v.c, v.base = 0, 0, 0
	}
}
