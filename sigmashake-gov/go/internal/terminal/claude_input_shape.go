package terminal

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const claudeShapeRowCap = 8

type claudeBoxShape struct {
	belowRunes    []int
	faintBelow    []int
	promptRunes   int
	belowRows     int
	faintPrompt   int
	faintOnlyRows int
	found         bool
	faintKnown    bool
}

func (sh claudeBoxShape) droppedFaint() bool {
	return sh.found && sh.faintKnown && (sh.faintPrompt > 0 || sh.faintOnlyRows > 0)
}

func claudeInputBoxShapeOf(screen string, faint []int) claudeBoxShape {
	lines := strings.Split(screen, "\n")
	sh := claudeBoxShape{faintKnown: len(faint) == len(lines)}
	for i := len(lines) - 1; i >= 1; i-- {
		rest, prompt := claudePromptText(lines[i])
		if !prompt || !isClaudeRule(lines[i-1]) {
			continue
		}
		sh.found = true
		sh.notePromptRow(rest, faint, i)
		sh.noteRowsBelow(lines, faint, i+1)
		return sh
	}
	return sh
}

func (sh *claudeBoxShape) notePromptRow(rest string, faint []int, i int) {
	sh.promptRunes = utf8.RuneCountInString(rest)
	if sh.faintKnown {
		sh.faintPrompt = faint[i]
	}
}

func (sh *claudeBoxShape) noteRowsBelow(lines []string, faint []int, from int) {
	for j := from; j < len(lines) && !isClaudeRule(lines[j]); j++ {
		if t := claudeBoxText(lines[j]); t != "" {
			sh.noteRowBelow(t, faint, j)
		} else if sh.faintKnown && faint[j] > 0 {
			sh.faintOnlyRows++
		}
	}
}

func (sh *claudeBoxShape) noteRowBelow(t string, faint []int, j int) {
	sh.belowRows++
	if len(sh.belowRunes) >= claudeShapeRowCap {
		return
	}
	sh.belowRunes = append(sh.belowRunes, utf8.RuneCountInString(t))
	if sh.faintKnown {
		sh.faintBelow = append(sh.faintBelow, faint[j])
	}
}

func claudeShapeInts(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func (sh claudeBoxShape) fields() (promptRunes, belowRows, belowRunes, faintPrompt, faintBelow string) {
	promptRunes, belowRows, belowRunes, faintPrompt, faintBelow = "n/a", "n/a", "n/a", "n/a", "n/a"
	if !sh.found {
		return
	}
	promptRunes = strconv.Itoa(sh.promptRunes)
	belowRows = strconv.Itoa(sh.belowRows)
	belowRunes = claudeShapeInts(sh.belowRunes)
	if sh.faintKnown {
		faintPrompt = strconv.Itoa(sh.faintPrompt)
		faintBelow = claudeShapeInts(sh.faintBelow)
	}
	return
}

func (sh claudeBoxShape) faintOnlyField() string {
	if !sh.found || !sh.faintKnown {
		return "n/a"
	}
	return strconv.Itoa(sh.faintOnlyRows)
}

func claudeShapeKeyAge(keyAt, now time.Time) string {
	if keyAt.IsZero() {
		return "none"
	}
	return max(now.Sub(keyAt), 0).Round(time.Second).String()
}

func claudeShapeLine(id, class, first string, sh claudeBoxShape, textPending bool, keyAge string) string {
	if class == "" {
		class = "none"
	}
	if first == "" {
		first = "unrecorded"
	}
	pr, br, bn, fp, fb := sh.fields()
	return fmt.Sprintf("[terminal/claude-failover] session %s: input-box shape class=%s first_read=%s prompt_runes=%s below_rows=%s below_runes=%s faint_prompt=%s faint_below=%s faint_only_rows=%s text_pending=%t last_operator_key=%s",
		id, class, first, pr, br, bn, fp, fb, sh.faintOnlyField(), textPending, keyAge)
}

func (s *Session) logClaudeInputBoxShape(class, first string) {
	screen, faint, ok := claudeScreenFaintFresh(s)
	if !ok {
		screen, ok = claudeScreenFresh(s)
		faint = nil
	}
	sh := claudeBoxShape{}
	if ok {
		sh = claudeInputBoxShapeOf(screen, faint)
	}
	pending := s.OperatorTextPending()
	s.snapshotMu.Lock()
	keyAt := s.operatorKeyAt
	s.snapshotMu.Unlock()
	log.Print(claudeShapeLine(s.ID, class, first, sh, pending, claudeShapeKeyAge(keyAt, claudeFailoverNow())))
}
