package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

const OwnedRuleRefusal = "owned-domain rules can be added only from the dashboard Network tab"

var ErrOwnedRule = errors.New(OwnedRuleRefusal)

const ownedOperatorPrefix = "OWNED_EGRESS"

func GroupsUseOwnedOperator(groupsJSON string) bool {
	var groups []struct {
		Conditions []struct {
			Operator string `json:"operator"`
			Data     *struct {
				Op string `json:"op"`
			} `json:"data"`
		} `json:"conditions"`
	}
	if err := json.Unmarshal([]byte(groupsJSON), &groups); err != nil {
		return strings.Contains(strings.ToUpper(groupsJSON), ownedOperatorPrefix)
	}
	for _, g := range groups {
		for _, c := range g.Conditions {
			if isOwnedOperatorName(c.Operator) || (c.Data != nil && isOwnedOperatorName(c.Data.Op)) {
				return true
			}
		}
	}
	return false
}

func isOwnedOperatorName(name string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(name)), ownedOperatorPrefix)
}

func refuseOwnedWrite(ctx context.Context, x execer, r Rule) error {
	if GroupsUseOwnedOperator(r.Groups) {
		return ErrOwnedRule
	}
	if !strings.EqualFold(strings.TrimSpace(r.Decision), "allow") {
		return nil
	}
	var stored string
	err := x.QueryRowContext(ctx, `SELECT groups FROM rules WHERE id = ?`, r.ID).Scan(&stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	case GroupsUseOwnedOperator(stored):
		return ErrOwnedRule
	}
	return nil
}

func (d *DB) UpsertOwnedRule(ctx context.Context, r Rule) error {
	return upsertRule(ctx, d.sql, r, true)
}
