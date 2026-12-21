package server

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

func upsertFinalCheck(fullPath, block, ruleID string) func(old, updated string) error {
	return func(_, updated string) error {
		if msg := upsertWrittenInvalid(updated, fullPath, block, ruleID); msg != "" {
			return &allowrule.WriteRefusedError{Reason: msg}
		}
		return nil
	}
}

func upsertBlockInvalid(fullPath, block, ruleID string) string {
	existing, _ := os.ReadFile(fullPath)
	written := block + "\n"
	updated, _ := allowrule.UpsertedText(string(existing), ruleID, written)
	return upsertWrittenInvalid(updated, fullPath, written, ruleID)
}

func upsertWrittenInvalid(updated, fullPath, block, ruleID string) string {
	errs, _, parsed := rulechain.Diagnose(updated, fullPath)
	spans := blockSpans(updated, block)
	if len(spans) == 0 {
		return "block is invalid: the block is not in the text that the write makes"
	}
	for _, s := range spans {
		if mine := blockErrors(errs, ruleID, s); len(mine) > 0 {
			return "block is invalid: " + rulesInvalidText(mine)
		}
		if msg := blockCountRefusal(parsed, errs, ruleID, fullPath, s); msg != "" {
			return msg
		}
	}
	return ""
}

type lineSpan struct{ start, end int }

func blockSpans(text, block string) []lineSpan {
	var spans []lineSpan
	lines := strings.Count(strings.TrimRight(block, "\n"), "\n")
	for from := 0; ; {
		i := strings.Index(text[from:], block)
		if i < 0 {
			return spans
		}
		start := strings.Count(text[:from+i], "\n") + 1
		spans = append(spans, lineSpan{start: start, end: start + lines})
		from += i + len(block)
	}
}

func blockCountRefusal(parsed []rules.ParsedRule, errs []*rules.RuleError, ruleID, fullPath string, s lineSpan) string {
	n, other := blockRuleCount(parsed, ruleID, s)
	switch {
	case other != "":
		return `block is invalid: the block must be exactly one rule; it also holds rule "` + other + `"`
	case n == 1:
		return ""
	}
	reason := rulesInvalidText(errs)
	if reason == "" {
		reason = "the block does not parse as rule " + ruleID + " in this file (an earlier block takes its lines)"
	}
	return "block is invalid: the file " + filepath.Base(fullPath) + " does not parse with the block: " + reason
}

func blockErrors(errs []*rules.RuleError, ruleID string, s lineSpan) []*rules.RuleError {
	var mine []*rules.RuleError
	for _, e := range errs {
		switch {
		case e.Code == rulechain.CodeDuplicateID && e.RuleID == ruleID:
		case e.Line >= s.start && e.Line <= s.end, e.Line == 0 && (e.RuleID == ruleID || e.RuleID == ""):
			mine = append(mine, e)
		}
	}
	return mine
}

func blockRuleCount(parsed []rules.ParsedRule, ruleID string, s lineSpan) (n int, other string) {
	for _, pr := range parsed {
		if pr.StartLine < s.start || pr.StartLine > s.end {
			continue
		}
		if pr.ID != ruleID {
			return n, pr.ID
		}
		n++
	}
	return n, ""
}

const rulesInvalidMessageMax = 240

func rulesInvalidForAPI(dir string, errs []*rules.RuleError) []rulesync.InvalidRule {
	out := rulesync.InvalidRules(errs, func(file string) string {
		if rel := rulesRelSourceFile(dir, &file); rel != "" {
			return rel
		}
		return filepath.Base(file)
	})
	for i := range out {
		out[i].Message = rulesCutBytes(out[i].Message, rulesInvalidMessageMax)
	}
	return out
}

func rulesCutBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func rulesInvalidText(errs []*rules.RuleError) string {
	parts := make([]string, 0, len(errs))
	for _, e := range errs {
		parts = append(parts, e.Error())
	}
	return strings.Join(parts, "\n")
}

func miscInvalidBundleRules(dir string, files []miscBundleFile) string {
	errs := make([]*rules.RuleError, 0, len(files))
	for _, f := range files {
		bad, _, _ := rulechain.Diagnose(f.Content, dir+"/"+f.Name)
		errs = append(errs, bad...)
	}
	if len(errs) == 0 {
		return ""
	}
	return "Bundle refused: it holds an invalid rule.\n" + rulesInvalidText(errs)
}
