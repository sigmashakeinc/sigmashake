import type { Layout, LayoutConfig } from "../components/grid-layout/types";

export const BUILTIN_LAYOUT_IDS = {
	default: "builtin-default",
	focusLatency: "builtin-focus-latency",
	focusApprovals: "builtin-focus-approvals",
	compact: "builtin-compact",
	securityOps: "builtin-security-ops",
	full: "builtin-full",
	rulesCompliance: "builtin-rules-compliance",
	minimal: "builtin-minimal",
} as const;

const DEFAULT_LAYOUT: Layout = {
	id: BUILTIN_LAYOUT_IDS.default,
	name: "Default",
	builtIn: true,
	panels: [
		{ id: "maintenance", x: 0, y: 0, w: 12, h: 3 },
		{ id: "hero-metrics", x: 0, y: 3, w: 12, h: 2 },
		{ id: "graph", x: 0, y: 5, w: 8, h: 5 },
		{ id: "decision-mix", x: 8, y: 5, w: 4, h: 2 },
		{ id: "pending-approvals", x: 8, y: 7, w: 4, h: 3 },
		{ id: "telemetry-feed", x: 0, y: 10, w: 12, h: 3 },
		{ id: "tool-decision-breakdown", x: 0, y: 13, w: 12, h: 3 },
	],
};

const FOCUS_LATENCY_LAYOUT: Layout = {
	id: BUILTIN_LAYOUT_IDS.focusLatency,
	name: "Focus · Latency",
	builtIn: true,
	panels: [
		{ id: "hero-metrics", x: 0, y: 0, w: 12, h: 2 },
		{ id: "latency-trace", x: 0, y: 2, w: 8, h: 5 },
		{ id: "graph", x: 8, y: 2, w: 4, h: 5 },
		{ id: "throughput", x: 0, y: 7, w: 6, h: 2 },
		{ id: "decision-mix", x: 6, y: 7, w: 6, h: 2 },
		{ id: "system-pulse", x: 0, y: 9, w: 12, h: 3 },
		{ id: "telemetry-feed", x: 0, y: 12, w: 12, h: 3 },
		{ id: "pending-approvals", x: 0, y: 15, w: 6, h: 2 },
		{ id: "recent-blocks", x: 6, y: 15, w: 6, h: 2 },
	],
};

const FOCUS_APPROVALS_LAYOUT: Layout = {
	id: BUILTIN_LAYOUT_IDS.focusApprovals,
	name: "Focus · Approvals",
	builtIn: true,
	panels: [
		{ id: "pending-approvals", x: 0, y: 0, w: 8, h: 4 },
		{ id: "graph", x: 8, y: 0, w: 4, h: 4 },
		{ id: "recent-blocks", x: 0, y: 4, w: 12, h: 3 },
		{ id: "hero-metrics", x: 0, y: 7, w: 12, h: 2 },
		{ id: "latency-trace", x: 0, y: 9, w: 6, h: 3 },
		{ id: "telemetry-feed", x: 6, y: 9, w: 6, h: 3 },
		{ id: "system-pulse", x: 0, y: 12, w: 12, h: 3 },
		{ id: "throughput", x: 0, y: 15, w: 6, h: 2 },
		{ id: "decision-mix", x: 6, y: 15, w: 6, h: 2 },
	],
};

const COMPACT_LAYOUT: Layout = {
	id: BUILTIN_LAYOUT_IDS.compact,
	name: "Compact",
	builtIn: true,
	panels: [
		{ id: "hero-metrics", x: 0, y: 0, w: 12, h: 2 },
		{ id: "graph", x: 0, y: 2, w: 8, h: 3 },
		{ id: "latency-trace", x: 8, y: 2, w: 4, h: 3 },
		{ id: "system-pulse", x: 0, y: 5, w: 12, h: 3 },
		{ id: "throughput", x: 0, y: 8, w: 4, h: 2 },
		{ id: "decision-mix", x: 4, y: 8, w: 4, h: 2 },
		{ id: "telemetry-feed", x: 0, y: 10, w: 12, h: 3 },
		{ id: "pending-approvals", x: 0, y: 13, w: 6, h: 2 },
		{ id: "recent-blocks", x: 6, y: 13, w: 6, h: 2 },
	],
};

const SECURITY_OPS_LAYOUT: Layout = {
	id: BUILTIN_LAYOUT_IDS.securityOps,
	name: "Security Ops",
	builtIn: true,
	panels: [
		{ id: "maintenance", x: 0, y: 0, w: 12, h: 3 },
		{ id: "pending-approvals", x: 0, y: 3, w: 6, h: 3 },
		{ id: "recent-blocks", x: 6, y: 3, w: 6, h: 3 },
		{ id: "guards-limits", x: 0, y: 6, w: 6, h: 3 },
		{ id: "audit-feed", x: 6, y: 6, w: 6, h: 4 },
	],
};

const FULL_LAYOUT: Layout = {
	id: BUILTIN_LAYOUT_IDS.full,
	name: "Full",
	builtIn: true,
	panels: [
		{ id: "maintenance", x: 0, y: 0, w: 12, h: 3 },
		{ id: "hero-metrics", x: 0, y: 3, w: 12, h: 2 },
		{ id: "graph", x: 0, y: 5, w: 8, h: 5 },
		{ id: "decision-mix", x: 8, y: 5, w: 4, h: 2 },
		{ id: "pending-approvals", x: 8, y: 7, w: 4, h: 3 },
		{ id: "latency-trace", x: 0, y: 10, w: 6, h: 3 },
		{ id: "recent-blocks", x: 6, y: 10, w: 6, h: 3 },
		{ id: "throughput", x: 0, y: 13, w: 4, h: 2 },
		{ id: "tool-decision-breakdown", x: 4, y: 13, w: 8, h: 3 },
		{ id: "system-pulse", x: 0, y: 16, w: 12, h: 3 },
		{ id: "telemetry-feed", x: 0, y: 19, w: 12, h: 4 },
		{ id: "sessions", x: 0, y: 23, w: 6, h: 3 },
		{ id: "rules-summary", x: 6, y: 23, w: 6, h: 3 },
		{ id: "adapters", x: 0, y: 26, w: 4, h: 3 },
		{ id: "guards-limits", x: 4, y: 26, w: 8, h: 3 },
		{ id: "audit-feed", x: 0, y: 29, w: 12, h: 4 },
	],
};

const RULES_COMPLIANCE_LAYOUT: Layout = {
	id: BUILTIN_LAYOUT_IDS.rulesCompliance,
	name: "Rules & Compliance",
	builtIn: true,
	panels: [
		{ id: "maintenance", x: 0, y: 0, w: 12, h: 3 },
		{ id: "rules-summary", x: 0, y: 3, w: 6, h: 3 },
		{ id: "guards-limits", x: 6, y: 3, w: 6, h: 3 },
		{ id: "decision-mix", x: 0, y: 6, w: 6, h: 2 },
		{ id: "tool-decision-breakdown", x: 6, y: 6, w: 6, h: 3 },
		{ id: "audit-feed", x: 0, y: 9, w: 12, h: 4 },
	],
};

const MINIMAL_LAYOUT: Layout = {
	id: BUILTIN_LAYOUT_IDS.minimal,
	name: "Minimal",
	builtIn: true,
	panels: [
		{ id: "maintenance", x: 0, y: 0, w: 12, h: 3 },
		{ id: "hero-metrics", x: 0, y: 3, w: 12, h: 2 },
		{ id: "graph", x: 0, y: 5, w: 12, h: 5 },
	],
};

export const BUILTIN_LAYOUTS: readonly Layout[] = Object.freeze([
	DEFAULT_LAYOUT,
	FOCUS_LATENCY_LAYOUT,
	FOCUS_APPROVALS_LAYOUT,
	COMPACT_LAYOUT,
	SECURITY_OPS_LAYOUT,
	FULL_LAYOUT,
	RULES_COMPLIANCE_LAYOUT,
	MINIMAL_LAYOUT,
]);

export function cloneBuiltins(): Layout[] {
	return BUILTIN_LAYOUTS.map((l) => ({
		...l,
		panels: l.panels.map((p) => ({ ...p })),
	}));
}

export function defaultLayoutConfig(): LayoutConfig {
	return {
		version: 1,
		activeLayoutId: BUILTIN_LAYOUT_IDS.default,
		layouts: cloneBuiltins(),
	};
}

export function isBuiltinLayoutId(id: string): boolean {
	return (Object.values(BUILTIN_LAYOUT_IDS) as string[]).includes(id);
}
