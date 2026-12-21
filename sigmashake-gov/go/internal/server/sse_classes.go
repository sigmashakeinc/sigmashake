package server

var sseEventRoutes = map[string]string{
	"rules-changed":    "GET /api/json/rules",
	"activity-updated": "GET /api/state/activity",
	"counters-updated": "GET /api/state/counters",
	"pending-changed":  "GET /api/json/pending",
	"runtime-tick":     "GET /api/state/runtime",
	"limits-breach":    "GET /api/json/limits",
	"budget-changed":   "GET /api/json/budget",

	"mode-changed":       "GET /api/json/mode",
	"sleep-mode-changed": "GET /api/json/sleep-mode",
	"auth-changed":       "GET /api/auth/status",
	"spa-updated":        "GET /",

	"eval-burst":          "GET /api/json/graph/backfill",
	"session-lifecycle":   "GET /api/json/graph/backfill",
	"eval-burst-complete": "GET /api/json/token-usage",
	"debug-frame":         "GET /api/json/debug",

	"terminal-exec": "GET /api/terminal/sessions",
	"gate-state":    "GET /api/terminal/gate-state",

	"config-integrity": "GET /api/config-guard/history",
	"memory-integrity": "GET /api/memory-guard/history",

	"scan-updated": "GET /api/scan/report",

	"rule-inbox-value": "GET /api/rules/inbox/value",

	"guard-mode-failed": "POST /api/config-guard/mode",

	"perf-capture": "POST /api/debug/profile/{id}/client",
}

var sseEventNoRoute = map[string]routeClass{
	"origin-main-pushed": classConfigAdmin,
	"release-published":  classConfigAdmin,

	"desktop-update-ready": classInternal,
}

const sseUnclassifiedRoute = "UNCLASSIFIED"

type sseKind struct {
	class routeClass
}

var sseUnknownKind = sseKind{class: requiredClass(sseUnclassifiedRoute)}

var sseKinds = buildSSEKinds()

func buildSSEKinds() map[string]sseKind {
	kinds := make(map[string]sseKind, len(sseEventRoutes)+len(sseEventNoRoute))
	for event, pattern := range sseEventRoutes {
		kinds[event] = sseKind{class: requiredClass(pattern)}
	}
	for event, class := range sseEventNoRoute {
		kinds[event] = sseKind{class: class}
	}
	return kinds
}

func sseKindOf(event string) sseKind {
	if kind, ok := sseKinds[event]; ok {
		return kind
	}
	return sseUnknownKind
}

func sseEventClass(event string) routeClass {
	return sseKindOf(event).class
}

func sseKindVisible(kind sseKind, role string) bool {
	return roleAllows(role, kind.class)
}
