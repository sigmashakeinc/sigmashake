package cli

import (
	"os"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var loweringGuardUnderTest bool

func requireHumanForLowering(jsonOut bool, action string) error {
	if runningUnderGoTest() && !loweringGuardUnderTest {
		return nil
	}
	return requireHumanGovernance(jsonOut, action)
}

func levelIsLowering(name, current string) bool {
	if name == "monitor" || name == "minimal" {
		return true
	}
	rank := func(l string) int {
		for i, v := range config.GuardrailsLevels {
			if v == l {
				return i
			}
		}
		return -1
	}
	n, c := rank(name), rank(current)
	return n >= 0 && c >= 0 && n < c
}

func initPostureLowering(f *initFlags, installExists bool) string {
	if f.dryRun || f.jsonOut || f.list {
		return ""
	}
	flags := []struct {
		set  bool
		name string
	}{
		{f.profile == "observe", "--profile observe"},
		{strings.TrimSpace(f.hooks) == "none", "--hooks none"},
		{f.resetDB, "--reset-db"},
		{installExists && f.noRules, "--no-rules"},
		{installExists && f.noSelfProtect, "--no-self-protection"},
	}
	var what []string
	for _, fl := range flags {
		if fl.set {
			what = append(what, fl.name)
		}
	}
	return strings.Join(what, " ")
}

func initInstallExists() bool {
	_, err := os.Stat(config.DBPath())
	return err == nil
}
