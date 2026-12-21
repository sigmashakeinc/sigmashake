package goengine

type coarseMatches struct {
	paren, brace []int32
}

func (m *coarseMatches) span(s string, i int) int {
	tab := &m.paren
	open, closeB := byte('('), byte(')')
	if s[i+1] == '{' {
		tab, open, closeB = &m.brace, '{', '}'
	}
	if *tab == nil {
		*tab = coarseMatchTable(s, open, closeB)
	}
	if end := (*tab)[i+1]; end > 0 {
		return int(end) - i
	}
	return 0
}

func coarseMatchTable(s string, open, closeB byte) []int32 {
	t := make([]int32, len(s))
	var stack []int32
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case open:
			stack = append(stack, int32(i))
		case closeB:
			if n := len(stack); n > 0 {
				t[stack[n-1]] = int32(i + 1)
				stack = stack[:n-1]
			}
		}
	}
	return t
}
