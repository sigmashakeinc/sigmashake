package cli

import (
	"errors"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/hook"
)

var errTermSendGuardLift = errors.New("refused: the text has a line that names a governance command only a person may run " +
	"(rule sync, hub pull, rule install or uninstall, mode off). The guard of a pane would treat it as typed by a person. " +
	"If it is a prompt for an agent CLI, write the text to a file and send a short line that names the file")

func termSendCheckGuardLift(text string) error {
	if text == "" {
		return nil
	}
	for _, v := range termSendKeystrokeViews(text) {
		if hook.TTYGuardLiftable(v) {
			return errTermSendGuardLift
		}
		for _, line := range splitKeystrokeLines(v) {
			if hook.TTYGuardLiftable(line) {
				return errTermSendGuardLift
			}
		}
	}
	return nil
}

func termSendGuardedFrames(text string, enter bool) ([][]byte, error) {
	if err := termSendCheckGuardLift(text); err != nil {
		return nil, err
	}
	return termSendFrames(text, enter)
}

func splitKeystrokeLines(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
}

func termSendKeystrokeViews(text string) []string {
	views := []string{text}
	cleaned := termSendApplyEditKeys(text)
	if cleaned != text {
		views = append(views, cleaned)
	}
	return views
}

func termSendApplyEditKeys(text string) string {
	var ed lineEditor
	rs := []rune(text)
	for i := 0; i < len(rs); i++ {
		if rs[i] == 0x1b {
			i = skipEscapeSequence(rs, i)
			continue
		}
		ed.key(rs[i])
	}
	return string(ed.out)
}

type lineEditor struct {
	out       []rune
	lineStart int
}

func (e *lineEditor) key(r rune) {
	switch r {
	case '\n', '\r':
		e.out = append(e.out, r)
		e.lineStart = len(e.out)
	case 0x7f, 0x08:
		if len(e.out) > e.lineStart {
			e.out = e.out[:len(e.out)-1]
		}
	case 0x15:
		e.out = e.out[:e.lineStart]
	case 0x17:
		e.deleteWord()
	default:
		if r >= 0x20 || r == '\t' {
			e.out = append(e.out, r)
		}
	}
}

func (e *lineEditor) deleteWord() {
	j := len(e.out)
	for j > e.lineStart && e.out[j-1] == ' ' {
		j--
	}
	for j > e.lineStart && e.out[j-1] != ' ' {
		j--
	}
	e.out = e.out[:j]
}

func skipEscapeSequence(rs []rune, i int) int {
	if i+1 >= len(rs) {
		return i
	}
	switch rs[i+1] {
	case '[':
		return csiEnd(rs, i)
	case ']':
		return oscEnd(rs, i)
	case 'O':
		return ss3End(rs, i)
	}
	return i + 1
}

func csiEnd(rs []rune, i int) int {
	j := i + 2
	for j < len(rs) && rs[j] >= 0x20 && rs[j] <= 0x3f {
		j++
	}
	if j < len(rs) {
		return j
	}
	return len(rs) - 1
}

func oscEnd(rs []rune, i int) int {
	for j := i + 2; j < len(rs); j++ {
		if rs[j] == 0x07 {
			return j
		}
		if rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\' {
			return j + 1
		}
	}
	return len(rs) - 1
}

func ss3End(rs []rune, i int) int {
	if i+2 < len(rs) {
		return i + 2
	}
	return len(rs) - 1
}
