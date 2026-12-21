package allowrule

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

type StoredDomainFunc func(ruleID string) (display string, found bool, err error)

func DBStoredDomain(ctx context.Context, database *db.DB) StoredDomainFunc {
	if database == nil {
		return nil
	}
	return func(ruleID string) (string, bool, error) {
		rows, err := database.ListRules(ctx)
		if err != nil {
			return "", false, err
		}
		for _, row := range rows {
			if row.ID == ruleID {
				display, owned := storedGroupsDomain(row.Groups)
				if owned && display != "" {
					display += ownedDisplaySuffix
				}
				return display, true, nil
			}
		}
		return "", false, nil
	}
}

func storedGroupsDomain(groupsJSON string) (display string, owned bool) {
	var groups []rules.ConditionGroup
	if json.Unmarshal([]byte(groupsJSON), &groups) != nil {
		return "", false
	}
	shellDomain := ""
	for _, g := range groups {
		for _, c := range g.Conditions {
			if c.Negate {
				continue
			}
			switch strings.ToUpper(c.Operator) {
			case "OWNED_EGRESS":
				owned = true
			case "OWNED_EGRESS_PIPE_SHELL":
				owned = true
				if shellDomain == "" {
					shellDomain = c.Value
				}
			}
		}
	}
	display, ok := DomainFromGroups(groupsJSON)
	if !ok {
		display = shellDomain
	}
	return display, owned
}

func DomainFromGroups(groupsJSON string) (display string, ok bool) {
	var groups []rules.ConditionGroup
	if json.Unmarshal([]byte(groupsJSON), &groups) != nil {
		return "", false
	}
	for _, g := range groups {
		for _, c := range g.Conditions {
			if c.Negate || (c.Field != "input.url" && c.Field != "url") || !strings.EqualFold(c.Operator, "REGEX") {
				continue
			}
			if d, found := DomainDisplayFromRegex(c.Value); found {
				return d, true
			}
		}
	}
	return "", false
}
