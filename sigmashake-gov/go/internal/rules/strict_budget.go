package rules

import "fmt"

const (
	maxStrictGroupAllocations     = 8 * 1024
	maxStrictConditionAllocations = 64 * 1024
)

type ParseLimitError struct {
	File string
	Line int
	Msg  string
}

func (e *ParseLimitError) Error() string {
	file := e.File
	if file == "" {
		file = "<input>"
	}
	line := "?"
	if e.Line > 0 {
		line = fmt.Sprint(e.Line)
	}
	return fmt.Sprintf("%s:%s: %s", file, line, e.Msg)
}

type strictParseBudget struct {
	groups     int
	conditions int
}

func (b *strictParseBudget) reserve(groups, conditions int, file string, line int) error {
	if b == nil {
		return nil
	}
	if groups < 0 || conditions < 0 ||
		groups > maxStrictGroupAllocations-b.groups ||
		conditions > maxStrictConditionAllocations-b.conditions {
		return &ParseLimitError{
			File: file,
			Line: line,
			Msg:  "strict condition expansion exceeds its allocation budget",
		}
	}
	b.groups += groups
	b.conditions += conditions
	return nil
}

func strictProductShape(leftGroups, leftConditions, rightGroups, rightConditions int) (int, int, bool) {
	if leftGroups <= 0 || rightGroups <= 0 || leftConditions < 0 || rightConditions < 0 {
		return 0, 0, false
	}
	if leftGroups > maxStrictGroupAllocations/rightGroups {
		return 0, 0, false
	}
	groups := leftGroups * rightGroups
	if leftConditions > maxStrictConditionAllocations/rightGroups {
		return 0, 0, false
	}
	leftCells := leftConditions * rightGroups
	if rightConditions > maxStrictConditionAllocations/leftGroups {
		return 0, 0, false
	}
	rightCells := rightConditions * leftGroups
	if leftCells > maxStrictConditionAllocations-rightCells {
		return 0, 0, false
	}
	return groups, leftCells + rightCells, true
}

func strictRawConditionCount(groups [][]Condition) (int, bool) {
	total := 0
	for _, group := range groups {
		if len(group) > maxStrictConditionAllocations-total {
			return 0, false
		}
		total += len(group)
	}
	return total, true
}

func strictGroupConditionCount(groups []ConditionGroup) (int, bool) {
	total := 0
	for _, group := range groups {
		if len(group.Conditions) > maxStrictConditionAllocations-total {
			return 0, false
		}
		total += len(group.Conditions)
	}
	return total, true
}
