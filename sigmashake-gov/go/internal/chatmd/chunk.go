package chatmd

import (
	"strings"
	"unicode/utf8"
)

func runes(s string) int { return utf8.RuneCountInString(s) }

type item struct {
	lines  []string
	body   []string
	open   string
	fence  string
	fenced bool
	closed bool
}

func parseItems(s string) []item {
	lines := strings.Split(s, "\n")
	var items []item
	for i := 0; i < len(lines); {
		ch, n, ok := openFence(lines[i])
		if !ok {
			items = append(items, item{lines: lines[i : i+1]})
			i++
			continue
		}
		end := i + 1
		closed := false
		for end < len(lines) {
			if closesFence(lines[end], ch, n) {
				closed = true
				break
			}
			end++
		}
		it := item{fenced: true, open: lines[i], body: lines[i+1 : end], closed: closed, fence: fenceIndent(lines[i]) + strings.Repeat(string(ch), n)}
		if closed {
			it.lines = lines[i : end+1]
			i = end + 1
		} else {
			it.lines = lines[i:end]
			i = end
		}
		items = append(items, it)
	}
	return items
}

type chunker struct {
	max    int
	out    []string
	cur    []string
	curLen int
}

func (c *chunker) emit(s string) {
	if strings.TrimSpace(s) != "" {
		c.out = append(c.out, s)
	}
}

func (c *chunker) flush() {
	if len(c.cur) > 0 {
		c.emit(strings.Join(c.cur, "\n"))
		c.cur, c.curLen = nil, 0
	}
}

func (c *chunker) addLine(ln string) {
	for runes(ln) > c.max {
		c.flush()
		r := []rune(ln)
		c.emit(string(r[:c.max]))
		ln = string(r[c.max:])
	}
	l := runes(ln)
	add := l
	if len(c.cur) > 0 {
		add++
	}
	if c.curLen+add > c.max {
		c.flush()
		add = l
	}
	c.cur = append(c.cur, ln)
	c.curLen += add
}

func (c *chunker) splitFence(it item) {
	capacity := c.max - runes(it.open) - runes(it.fence) - 2
	if capacity < 1 {
		c.addLines(it.lines)
		return
	}
	wrapped := func(body string) string { return it.open + "\n" + body + "\n" + it.fence }
	cur := make([]string, 0, len(it.body))
	curLen := 0
	flush := func() {
		if len(cur) > 0 {
			c.emit(wrapped(strings.Join(cur, "\n")))
			cur, curLen = nil, 0
		}
	}
	for _, ln := range it.body {
		for runes(ln) > capacity {
			flush()
			r := []rune(ln)
			c.emit(wrapped(string(r[:capacity])))
			ln = string(r[capacity:])
		}
		add := runes(ln)
		if len(cur) > 0 {
			add++
		}
		if curLen+add > capacity {
			flush()
			add = runes(ln)
		}
		cur = append(cur, ln)
		curLen += add
	}
	if len(cur) > 0 {
		c.emitFenceTail(it, strings.Join(cur, "\n"))
	}
}

func (c *chunker) addLines(lines []string) {
	for _, ln := range lines {
		c.addLine(ln)
	}
}

func (c *chunker) emitFenceTail(it item, body string) {
	if it.closed {
		c.emit(it.open + "\n" + body + "\n" + it.fence)
	} else {
		c.emit(it.open + "\n" + body)
	}
}

func Chunk(s string, max int) []string {
	if max <= 0 {
		max = 1
	}
	c := &chunker{max: max}
	for _, it := range parseItems(s) {
		if !it.fenced {
			c.addLine(it.lines[0])
			continue
		}
		if whole := strings.Join(it.lines, "\n"); runes(whole) <= max {
			c.addLine(whole)
			continue
		}
		c.flush()
		c.splitFence(it)
	}
	c.flush()
	return c.out
}
