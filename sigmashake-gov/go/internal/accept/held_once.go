package accept

import (
	"regexp"
	"strings"
)

var onceLabelRe = regexp.MustCompile(`^(?:yes|yes, allow once|allow once)$`)

func onceLabel(label string) string {
	l := strings.ToLower(foldLabel(label))
	return strings.TrimSpace(strings.TrimSuffix(l, "(recommended)"))
}

var onceReasons = map[string]bool{
	SkipJudgeBudget: true,
	SkipJudgeError:  true,
	SkipDestructive: true,
	SkipRepeat:      true,
	SkipStepBound:   true,
	SkipNoYesOption: true,
	SkipPersistent:  true,
}

func OnceApproveDigit(d HeldDialog) (string, bool) {
	if d.DeclineOnly || !d.ToolPrompt || !onceReasons[d.Reason] {
		return "", false
	}
	digit := ""
	for _, o := range d.Options {
		if o.Persistent || !onceLabelRe.MatchString(onceLabel(o.Label)) {
			continue
		}
		if digit != "" {
			return "", false
		}
		digit = o.Digit
	}
	return digit, digit != ""
}

func OnceChoice(d HeldDialog, option string) bool {
	digit, ok := OnceApproveDigit(d)
	return ok && digit == strings.TrimSpace(option)
}
