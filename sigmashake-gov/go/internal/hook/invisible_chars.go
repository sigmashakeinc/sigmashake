package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	gmode "github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const invisibleCharRuleID = "ssg_invisible_char_ask"

var invisibleCharProseExt = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true, ".csv": true,
	".tsv": true, ".po": true, ".pot": true, ".lock": true,
}

var invisibleCharRanges = [...][2]rune{
	{0x7F, 0x7F},
	{0x80, 0x9F},
	{0xAD, 0xAD}, {0x180E, 0x180E}, {0x061C, 0x061C}, {0x034F, 0x034F},
	{0x115F, 0x115F}, {0x1160, 0x1160}, {0x3164, 0x3164},
	{0xFFF9, 0xFFFB},
	{0x200B, 0x200F},
	{0x2028, 0x202E},
	{0x2060, 0x206F},
	{0xFEFF, 0xFEFF},
	{0xE0000, 0xE007F},
}

func isFlaggedRune(r rune) bool {
	if r < 0x20 {
		return r != '\t' && r != '\n' && r != '\r'
	}
	for _, rg := range invisibleCharRanges {
		if r >= rg[0] && r <= rg[1] {
			return true
		}
	}
	return false
}

func findFlaggedRune(s string, allowLeadingBOM bool) (r rune, offset, line int, found bool) {
	line = 1
	for i, c := range s {
		if c == '\n' {
			line++
			continue
		}
		if c == 0xFEFF && i == 0 && allowLeadingBOM {
			continue
		}
		if isFlaggedRune(c) {
			return c, i, line, true
		}
	}
	return 0, 0, 0, false
}

func invisibleCharTexts(tool string, input json.RawMessage) (texts []string, path string, isWrite, mismatch bool) {
	var in struct {
		FilePath     string `json:"file_path"`
		Path         string `json:"path"`
		NotebookPath string `json:"notebook_path"`
		Content      string `json:"content"`
		NewString    string `json:"new_string"`
		NewSource    string `json:"new_source"`
		Edits        []struct {
			NewString string `json:"new_string"`
		} `json:"edits"`
	}
	switch {
	case strings.EqualFold(tool, "Write"), strings.EqualFold(tool, "Edit"),
		strings.EqualFold(tool, "MultiEdit"), strings.EqualFold(tool, "NotebookEdit"):
	default:
		return nil, "", false, false
	}
	if err := json.Unmarshal(input, &in); err != nil {
		var typeErr *json.UnmarshalTypeError
		return nil, "", false, errors.As(err, &typeErr)
	}
	path = in.FilePath
	if path == "" {
		path = in.Path
	}
	if path == "" {
		path = in.NotebookPath
	}
	texts = append(texts, in.Content, in.NewString, in.NewSource)
	for _, e := range in.Edits {
		texts = append(texts, e.NewString)
	}
	return texts, path, strings.EqualFold(tool, "Write"), false
}

func invisibleCharRewriteAllowed(opts EvalOptions, res *wire.EvalResult) bool {
	if res == nil {
		return true
	}
	return !(opts.RequireCompleteGovernance && !res.DegradedKnown)
}

func applyInvisibleCharAsk(opts EvalOptions, req *wire.Request, res *wire.EvalResult) *wire.EvalResult {
	if !invisibleCharRewriteAllowed(opts, res) {
		return res
	}
	if gmode.Effective() == gmode.Off {
		return res
	}
	return rewriteInvisibleCharAsk(req, res)
}

func RewriteInvisibleCharAsk(tool string, input []byte, res *wire.EvalResult) *wire.EvalResult {
	return rewriteInvisibleCharAsk(&wire.Request{Tool: tool, Input: input}, res)
}

func rewriteInvisibleCharAsk(req *wire.Request, res *wire.EvalResult) *wire.EvalResult {
	if req == nil || res == nil {
		return res
	}
	if res.Degraded {
		return res
	}
	switch res.Decision {
	case wire.Allow, wire.Log, wire.Shadow:
	default:
		return res
	}
	texts, path, isWrite, mismatch := invisibleCharTexts(req.Tool, req.Input)
	if mismatch {
		out := *res
		out.Decision = wire.Ask
		out.RuleID = invisibleCharRuleID
		out.Reason = "A field of this write call has an unexpected JSON type, so the new text cannot be checked for raw " +
			"control or invisible characters. RISK: the text can hide a character that changes what the code does. " +
			"FIX: send the fields as strings. Approve only when you have read the call."
		return &out
	}
	if len(texts) == 0 {
		return res
	}
	if invisibleCharProseExt[strings.ToLower(filepath.Ext(path))] {
		return res
	}
	for _, text := range texts {
		r, offset, line, found := findFlaggedRune(text, isWrite)
		if !found {
			continue
		}
		out := *res
		out.Decision = wire.Ask
		out.RuleID = invisibleCharRuleID
		out.Reason = fmt.Sprintf(
			"Raw control or invisible character U+%04X at byte %d (line %d) in the new text for %s. "+
				"RISK: the character cannot be seen in a review and can change what the code does or stop a compiler. "+
				"FIX: write it as an escape inside a string, for example \\u%04X, or remove it. "+
				"Approve only when the raw character is wanted.",
			r, offset, line, displayPath(path), r)
		return &out
	}
	return res
}

func displayPath(path string) string {
	if path == "" {
		return "the file"
	}
	var b strings.Builder
	for _, c := range path {
		if c < 0x20 || c > 0x7E {
			b.WriteByte('?')
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}
