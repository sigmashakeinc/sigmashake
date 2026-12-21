package cli

import (
	"fmt"
	"os"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

func oneShotEffectiveRules(surface string, database *db.DB, showNotes bool) []db.Rule {
	ruleset, notes := rulesync.EffectiveRules(database, nil)
	if showNotes {
		for _, msg := range notes {
			fmt.Fprintf(os.Stderr, "[ssg] %s: %s\n", surface, msg)
		}
	}
	return ruleset
}
