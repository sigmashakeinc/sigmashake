export type ChartType =
	| "spiral"
	| "trace"
	| "timeline"
	| "flame"
	| "bars-h"
	| "bars-v"
	| "tree";

export const CHART_TYPES: readonly ChartType[] = [
	"spiral",
	"trace",
	"timeline",
	"flame",
	"bars-h",
	"bars-v",
	"tree",
] as const;

export const DEFAULT_CHART_TYPE: ChartType = "spiral";

export interface ChartMeta {
	label: string;
	short: string;
	hint: string;
	glyph: string;
}

export const CHART_META: Record<ChartType, ChartMeta> = {
	spiral: {
		label: "Spiral graph",
		short: "spiral",
		hint: "Single-arm tree-graph of tool calls (physics layout)",
		glyph: "✺",
	},
	trace: {
		label: "Trace waterfall",
		short: "trace",
		hint: "Wall-clock waterfall — one row per call, width by duration",
		glyph: "≣",
	},
	timeline: {
		label: "Event timeline",
		short: "time",
		hint: "Session bursts plotted over wall-clock time by decision",
		glyph: "⌁",
	},
	flame: {
		label: "Flame graph",
		short: "flame",
		hint: "Stacked tool → decision hierarchy, width by share",
		glyph: "🔥",
	},
	"bars-h": {
		label: "Horizontal bars",
		short: "bars ↔",
		hint: "Per-tool totals as horizontal bars, split by decision",
		glyph: "▤",
	},
	"bars-v": {
		label: "Vertical bars",
		short: "bars ↕",
		hint: "Per-tool totals as vertical columns, split by decision",
		glyph: "▥",
	},
	tree: {
		label: "Node tree",
		short: "tree",
		hint: "Linked node tree: root → tool → decision",
		glyph: "🌳",
	},
};

export function isChartType(v: unknown): v is ChartType {
	return (
		typeof v === "string" && (CHART_TYPES as readonly string[]).includes(v)
	);
}

export function nextChartType(t: ChartType): ChartType {
	const i = CHART_TYPES.indexOf(t);
	return CHART_TYPES[(i + 1) % CHART_TYPES.length] ?? DEFAULT_CHART_TYPE;
}

const DEFAULT_KEY = "graph.chartType.default.v1";
const BY_SESSION_KEY = "graph.chartType.bySession.v1";

export function loadDefaultChartType(): ChartType {
	if (typeof window === "undefined") return DEFAULT_CHART_TYPE;
	try {
		const v = window.localStorage.getItem(DEFAULT_KEY);
		return isChartType(v) ? v : DEFAULT_CHART_TYPE;
	} catch {
		return DEFAULT_CHART_TYPE;
	}
}

export function saveDefaultChartType(t: ChartType): void {
	if (typeof window === "undefined") return;
	try {
		window.localStorage.setItem(DEFAULT_KEY, t);
	} catch {
	}
}

export function loadSessionChartTypes(): Map<string, ChartType> {
	if (typeof window === "undefined") return new Map();
	try {
		const raw = window.localStorage.getItem(BY_SESSION_KEY);
		if (!raw) return new Map();
		const obj = JSON.parse(raw) as Record<string, unknown>;
		const m = new Map<string, ChartType>();
		for (const [k, v] of Object.entries(obj)) {
			if (isChartType(v)) m.set(k, v);
		}
		return m;
	} catch {
		return new Map();
	}
}

export function saveSessionChartTypes(m: Map<string, ChartType>): void {
	if (typeof window === "undefined") return;
	try {
		const obj: Record<string, ChartType> = {};
		for (const [k, v] of m) obj[k] = v;
		window.localStorage.setItem(BY_SESSION_KEY, JSON.stringify(obj));
	} catch {
	}
}
