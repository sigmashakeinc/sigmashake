package db

import (
	"errors"

	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const BuiltinRuleIDRefusal = "rule id uses a reserved built-in block prefix (ssg_hardblock_, ssg_guard_)"

var ErrBuiltinRuleID = errors.New(BuiltinRuleIDRefusal)

func refuseBuiltinID(id string) error {
	if wire.IsBuiltinBlockID(id) {
		return ErrBuiltinRuleID
	}
	return nil
}
