export type PanelId =
	| "hero-metrics"
	| "graph"
	| "latency-trace"
	| "throughput"
	| "decision-mix"
	| "tool-decision-breakdown"
	| "telemetry-feed"
	| "system-pulse"
	| "pending-approvals"
	| "recent-blocks"
	| "maintenance"
	| "rules-summary"
	| "sessions"
	| "adapters"
	| "audit-feed"
	| "guards-limits";

export const PANEL_IDS: readonly PanelId[] = [
	"hero-metrics",
	"graph",
	"latency-trace",
	"throughput",
	"decision-mix",
	"tool-decision-breakdown",
	"telemetry-feed",
	"system-pulse",
	"pending-approvals",
	"recent-blocks",
	"maintenance",
	"rules-summary",
	"sessions",
	"adapters",
	"audit-feed",
	"guards-limits",
] as const;

export const PANEL_LABELS: Record<PanelId, string> = {
	"hero-metrics": "Hero metrics",
	graph: "Graph intelligence",
	"latency-trace": "Latency trace",
	throughput: "Throughput",
	"decision-mix": "Decision mix",
	"tool-decision-breakdown": "Tool use by decision",
	"telemetry-feed": "Telemetry feed",
	"system-pulse": "System pulse",
	"pending-approvals": "Pending approvals",
	"recent-blocks": "Recent blocks",
	maintenance: "Maintenance",
	"rules-summary": "Rules & enforcement",
	sessions: "Recent sessions",
	adapters: "Connected adapters",
	"audit-feed": "Audit activity",
	"guards-limits": "Guards & limits",
};

export interface PanelLayout {
	id: PanelId;
	x: number;
	y: number;
	w: number;
	h: number;
}

export interface Layout {
	id: string;
	name: string;
	builtIn: boolean;
	panels: PanelLayout[];
}

export interface LayoutConfig {
	version: 1;
	activeLayoutId: string;
	layouts: Layout[];
}

export interface PanelConstraint {
	minW: number;
	minH: number;
	defaultW: number;
	defaultH: number;
}

export const PANEL_CONSTRAINTS: Record<PanelId, PanelConstraint> = {
	"hero-metrics": { minW: 6, minH: 2, defaultW: 12, defaultH: 2 },
	graph: { minW: 4, minH: 3, defaultW: 8, defaultH: 5 },
	"latency-trace": { minW: 4, minH: 3, defaultW: 8, defaultH: 4 },
	throughput: { minW: 2, minH: 2, defaultW: 4, defaultH: 2 },
	"decision-mix": { minW: 2, minH: 2, defaultW: 4, defaultH: 2 },
	"tool-decision-breakdown": { minW: 3, minH: 2, defaultW: 6, defaultH: 3 },
	"telemetry-feed": { minW: 6, minH: 3, defaultW: 12, defaultH: 4 },
	"system-pulse": { minW: 4, minH: 3, defaultW: 12, defaultH: 3 },
	"pending-approvals": { minW: 3, minH: 2, defaultW: 6, defaultH: 3 },
	"recent-blocks": { minW: 3, minH: 2, defaultW: 6, defaultH: 3 },
	maintenance: { minW: 6, minH: 2, defaultW: 12, defaultH: 3 },
	"rules-summary": { minW: 3, minH: 2, defaultW: 6, defaultH: 3 },
	sessions: { minW: 3, minH: 2, defaultW: 6, defaultH: 3 },
	adapters: { minW: 3, minH: 2, defaultW: 4, defaultH: 3 },
	"audit-feed": { minW: 6, minH: 3, defaultW: 12, defaultH: 4 },
	"guards-limits": { minW: 3, minH: 2, defaultW: 6, defaultH: 3 },
};

export const GRID_COLS = 12;
export const GRID_ROW_HEIGHT_PX = 72;
export const GRID_GAP_PX = 20;
export const MAX_USER_LAYOUTS = 12;
export const MAX_LAYOUT_NAME_LENGTH = 40;
