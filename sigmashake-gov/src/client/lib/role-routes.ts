import type { RouteClass } from "./whoami";

export type RouteRow = readonly [method: string, pattern: string, cls: RouteClass];

export const MUTATING_ROUTES: readonly RouteRow[] = [
	["POST", "/api/agent-threads/settings", "config_admin"],
	["POST", "/api/allowed-domains/webfetch", "config_admin"],
	["POST", "/api/allowlist/batch", "approve"],
	["POST", "/api/allowlist/revoke", "approve"],
	["POST", "/api/auth/logout", "config_admin"],
	["POST", "/api/autopilot/allow-through", "approve"],
	["POST", "/api/autopilot/always-allow/{id}", "approve"],
	["POST", "/api/autopilot/always-deny/{id}", "approve"],
	["POST", "/api/chatbridge/mirror", "config_admin"],
	["POST", "/api/cloud/sessions", "exec"],
	["POST", "/api/cloud/sessions/{id}/send", "exec"],
	["POST", "/api/config-guard/accept", "config_admin"],
	["POST", "/api/config-guard/enabled", "config_admin"],
	["POST", "/api/config-guard/mode", "config_admin"],
	["POST", "/api/config-guard/policy", "config_admin"],
	["POST", "/api/config-guard/quarantine", "config_admin"],
	["POST", "/api/config-guard/restore", "config_admin"],
	["POST", "/api/config-guard/scan", "config_admin"],
	["POST", "/api/dashboard/rotate", "internal"],
	["POST", "/api/debug/profile", "config_admin"],
	["POST", "/api/debug/profile/{id}/client", "config_admin"],
	["POST", "/api/decide/{id}", "approve"],
	["POST", "/api/hub/device-start", "config_admin"],
	["POST", "/api/hub/disconnect", "config_admin"],
	["POST", "/api/hub/gh-connect", "config_admin"],
	["POST", "/api/hub/install", "config_admin"],
	["POST", "/api/hub/publish", "config_admin"],
	["POST", "/api/hub/uninstall", "config_admin"],
	["POST", "/api/internal/plugin-token/introspect", "internal"],
	["POST", "/api/internal/reexec", "internal"],
	["POST", "/api/internal/shutdown", "internal"],
	["POST", "/api/json/adapters/active", "config_admin"],
	["POST", "/api/json/adapters/install", "config_admin"],
	["POST", "/api/json/adapters/toggles", "config_admin"],
	["POST", "/api/json/ai/generate", "rules_write"],
	["POST", "/api/json/ask-mode", "config_admin"],
	["POST", "/api/json/audit-config", "config_admin"],
	["DELETE", "/api/json/audit-sinks", "config_admin"],
	["POST", "/api/json/audit-sinks", "config_admin"],
	["POST", "/api/json/audit-sinks/test", "config_admin"],
	["POST", "/api/json/audit/prune", "config_admin"],
	["POST", "/api/json/autostart", "config_admin"],
	["POST", "/api/json/budget", "config_admin"],
	["POST", "/api/json/config/import", "config_admin"],
	["POST", "/api/json/eval-dry-run", "read"],
	["POST", "/api/json/firewall/disable", "exec"],
	["POST", "/api/json/firewall/enable", "exec"],
	["POST", "/api/json/firewall/rule", "exec"],
	["POST", "/api/json/firewall/rule/delete", "exec"],
	["POST", "/api/json/graph/close-sessions", "config_admin"],
	["POST", "/api/json/limits", "config_admin"],
	["POST", "/api/json/mode", "config_admin"],
	["POST", "/api/json/notifications/config", "config_admin"],
	["POST", "/api/json/notifications/restart-listener", "config_admin"],
	["POST", "/api/json/notifications/test", "config_admin"],
	["POST", "/api/json/pick-dir", "config_admin"],
	["POST", "/api/json/pick-file", "config_admin"],
	["POST", "/api/json/plugins/disable", "config_admin"],
	["POST", "/api/json/plugins/enable", "config_admin"],
	["POST", "/api/json/plugins/grant", "config_admin"],
	["POST", "/api/json/plugins/install", "config_admin"],
	["POST", "/api/json/plugins/reload", "config_admin"],
	["POST", "/api/json/plugins/revoke", "config_admin"],
	["POST", "/api/json/plugins/uninstall", "config_admin"],
	["POST", "/api/json/plugins/update", "config_admin"],
	["POST", "/api/json/resource-limits", "config_admin"],
	["POST", "/api/json/rule-write-enforcement", "config_admin"],
	["POST", "/api/json/rules-dir", "config_admin"],
	["POST", "/api/json/security/firewall/disable", "exec"],
	["POST", "/api/json/security/firewall/enable", "exec"],
	["DELETE", "/api/json/security/firewall/rules", "exec"],
	["POST", "/api/json/security/firewall/rules", "exec"],
	["POST", "/api/json/security/sandbox/apply", "config_admin"],
	["POST", "/api/json/self-protection", "config_admin"],
	["POST", "/api/json/session-banner", "config_admin"],
	["POST", "/api/json/sleep-mode", "config_admin"],
	["PUT", "/api/json/tokenomics/target", "config_admin"],
	["POST", "/api/json/tokenomics/tools/{id}/run", "exec"],
	["POST", "/api/json/uninstall-everything", "exec"],
	["POST", "/api/json/wizard-state", "config_admin"],
	["POST", "/api/json/workspace/ai-assign", "config_admin"],
	["POST", "/api/json/workspace/api-deprecation/run", "exec"],
	["POST", "/api/json/workspace/create", "exec"],
	["POST", "/api/json/workspace/distribution/run", "exec"],
	["POST", "/api/json/workspace/distribution/run/{id}/finalize", "exec"],
	["POST", "/api/json/workspace/distribution/run/{id}/step", "exec"],
	["POST", "/api/json/workspace/distribution/sync", "exec"],
	["POST", "/api/json/workspace/edit", "exec"],
	["POST", "/api/json/workspace/fleet/auto-enroll", "config_admin"],
	["POST", "/api/json/workspace/harness-parity/attest", "config_admin"],
	["POST", "/api/json/workspace/harness-parity/run", "exec"],
	["POST", "/api/json/workspace/platform-parity/agent-attest", "exec"],
	["POST", "/api/json/workspace/platform-parity/agent-evidence", "exec"],
	["POST", "/api/json/workspace/platform-parity/agent-evidence/decide", "config_admin"],
	["POST", "/api/json/workspace/platform-parity/attest", "config_admin"],
	["POST", "/api/json/workspace/platform-parity/run", "exec"],
	["POST", "/api/json/workspace/refresh-sentinels", "exec"],
	["POST", "/api/json/workspace/run", "exec"],
	["POST", "/api/json/workspace/run/{jobId}/cancel", "exec"],
	["PUT", "/api/json/workspace/settings", "config_admin"],
	["POST", "/api/json/workspace/ssg-feature-parity/run", "exec"],
	["POST", "/api/memory-guard/accept", "config_admin"],
	["POST", "/api/memory-guard/enabled", "config_admin"],
	["POST", "/api/memory-guard/mode", "config_admin"],
	["POST", "/api/memory-guard/policy", "config_admin"],
	["POST", "/api/memory-guard/quarantine", "config_admin"],
	["POST", "/api/memory-guard/restore", "config_admin"],
	["POST", "/api/memory-guard/scan", "config_admin"],
	["POST", "/api/notify-daemon-ready", "internal"],
	["POST", "/api/notify-desktop-update", "internal"],
	["POST", "/api/notify-eval", "internal"],
	["POST", "/api/notify-tool-complete", "internal"],
	["POST", "/api/pending", "internal"],
	["DELETE", "/api/remote/push-device", "approve"],
	["POST", "/api/remote/push-device", "approve"],
	["POST", "/api/rules/bulk-delete", "config_admin"],
	["POST", "/api/rules/bulk-set-enabled", "config_admin"],
	["POST", "/api/rules/bulk-update-decision", "config_admin"],
	["POST", "/api/rules/customize", "rules_write"],
	["POST", "/api/rules/delete", "rules_write"],
	["POST", "/api/rules/dictate", "rules_write"],
	["POST", "/api/rules/dictate/save", "rules_write"],
	["POST", "/api/rules/dictate/voice", "rules_write"],
	["POST", "/api/rules/disable-all", "config_admin"],
	["POST", "/api/rules/enable-all", "config_admin"],
	["POST", "/api/rules/force-reload", "config_admin"],
	["POST", "/api/rules/inbox/{id}/dismiss", "rules_write"],
	["POST", "/api/rules/inbox/{id}/hold", "rules_write"],
	["POST", "/api/rules/inbox/{id}/install", "rules_write"],
	["POST", "/api/rules/inbox/{id}/read", "rules_write"],
	["POST", "/api/rules/inbox/{id}/restore", "config_admin"],
	["POST", "/api/rules/inbox/{id}/undo", "rules_write"],
	["POST", "/api/rules/inbox/{id}/unread", "rules_write"],
	["PUT", "/api/rules/inbox/auto", "config_admin"],
	["POST", "/api/rules/inbox/batch/archive", "config_admin"],
	["POST", "/api/rules/inbox/batch/dismiss", "config_admin"],
	["POST", "/api/rules/inbox/batch/install", "config_admin"],
	["POST", "/api/rules/inbox/batch/read", "rules_write"],
	["POST", "/api/rules/inbox/batch/unarchive", "config_admin"],
	["POST", "/api/rules/inbox/batch/undismiss", "config_admin"],
	["POST", "/api/rules/inbox/batch/undo", "config_admin"],
	["POST", "/api/rules/reset-db", "config_admin"],
	["POST", "/api/rules/set-enabled", "rules_write"],
	["POST", "/api/rules/sync-to-db", "config_admin"],
	["POST", "/api/rules/toggle", "rules_write"],
	["POST", "/api/rules/uninstall-all", "config_admin"],
	["POST", "/api/rules/update-decision", "rules_write"],
	["POST", "/api/rules/upsert-block", "rules_write"],
	["POST", "/api/save-rule", "rules_write"],
	["POST", "/api/scan/redact", "config_admin"],
	["POST", "/api/scan/run", "config_admin"],
	["POST", "/api/session/code", "read"],
	["POST", "/api/session/logout", "read"],
	["POST", "/api/support/feedback", "config_admin"],
	["POST", "/api/test-rule", "read"],
	["POST", "/api/update/apply", "exec"],
	["POST", "/api/update/check", "config_admin"],
	["POST", "/api/update/rollback", "exec"],
	["POST", "/api/voice/s2s/settings", "config_admin"],
	["POST", "/session/login", "public"],
];

export const PREFIX_RULES: readonly (readonly [prefix: string, cls: RouteClass])[] = [
	["/api/terminal/", "exec"],
	["/api/mono/mailbox/", "exec"],
];

const MUTATING = new Set(["POST", "PUT", "PATCH", "DELETE"]);

interface Index {
	exact: Map<string, RouteClass>;
	patterns: { method: string; re: RegExp; cls: RouteClass }[];
}

let index: Index | null = null;

function patternRegExp(pattern: string): RegExp {
	const body = pattern
		.split(/(\{[^}]*\})/)
		.map((part) => {
			if (!part.startsWith("{")) return part.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
			return part.endsWith("...}") ? ".+" : "[^/]+";
		})
		.join("");
	return new RegExp(`^${body}$`);
}

function buildIndex(): Index {
	const built: Index = { exact: new Map(), patterns: [] };
	for (const [method, pattern, cls] of MUTATING_ROUTES) {
		if (pattern.includes("{")) built.patterns.push({ method, re: patternRegExp(pattern), cls });
		else built.exact.set(`${method} ${pattern}`, cls);
	}
	return built;
}

export function routeClassOf(method: string, path: string): RouteClass | null {
	const verb = method.toUpperCase();
	if (!MUTATING.has(verb)) return null;
	index ??= buildIndex();
	const exact = index.exact.get(`${verb} ${path}`);
	if (exact) return exact;
	for (const row of index.patterns) {
		if (row.method === verb && row.re.test(path)) return row.cls;
	}
	for (const [prefix, cls] of PREFIX_RULES) {
		if (path.startsWith(prefix)) return cls;
	}
	return null;
}
