package server

import (
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

type routeClass string

const (
	classPublic        routeClass = "public"
	classRead          routeClass = "read"
	classAuditRead     routeClass = "audit_read"
	classApprove       routeClass = "approve"
	classRulesWrite    routeClass = "rules_write"
	classConfigAdmin   routeClass = "config_admin"
	classExec          routeClass = "exec"
	classOperatorAdmin routeClass = "operator_admin"
	classInternal      routeClass = "internal"
)

var allRouteClasses = []routeClass{
	classPublic,
	classRead,
	classAuditRead,
	classApprove,
	classRulesWrite,
	classConfigAdmin,
	classExec,
	classOperatorAdmin,
	classInternal,
}

const roleOwner = "owner"

var rbacRoles = []string{
	string(operators.RoleViewer),
	string(operators.RoleAuditor),
	string(operators.RoleOperator),
	string(operators.RoleAdmin),
	roleOwner,
}

func rbacGrant(viewer, auditor, operator, admin, owner bool) map[string]bool {
	flags := []bool{viewer, auditor, operator, admin, owner}
	row := make(map[string]bool, len(rbacRoles))
	for i, role := range rbacRoles {
		row[role] = flags[i]
	}
	return row
}

var rbacMatrix = map[routeClass]map[string]bool{
	classPublic:        rbacGrant(true, true, true, true, true),
	classRead:          rbacGrant(true, true, true, true, true),
	classAuditRead:     rbacGrant(false, true, true, true, true),
	classApprove:       rbacGrant(false, false, true, true, true),
	classRulesWrite:    rbacGrant(false, false, true, true, true),
	classConfigAdmin:   rbacGrant(false, false, false, true, true),
	classExec:          rbacGrant(false, false, false, true, true),
	classOperatorAdmin: rbacGrant(false, false, false, true, true),
	classInternal:      rbacGrant(false, false, false, false, true),
}

func roleAllows(role string, class routeClass) bool {
	return role == roleOwner || rbacMatrix[class][role]
}

type rbacPrefixRule struct {
	prefix string
	class  routeClass
}

var rbacPrefixRules = []rbacPrefixRule{
	{prefix: "/api/terminal/", class: classExec},
	{prefix: monoMailboxPrefix, class: classExec},
}

func rbacPatternPath(pattern string) string {
	if i := strings.IndexByte(pattern, ' '); i >= 0 {
		return pattern[i+1:]
	}
	return pattern
}

func classOfPattern(pattern string) (routeClass, bool) {
	if class, ok := rbacRoutes[pattern]; ok {
		return class, true
	}
	path := rbacPatternPath(pattern)
	for _, rule := range rbacPrefixRules {
		if strings.HasPrefix(path, rule.prefix) {
			return rule.class, true
		}
	}
	return "", false
}

func requiredClass(pattern string) routeClass {
	if class, ok := classOfPattern(pattern); ok {
		return class
	}
	return classConfigAdmin
}
