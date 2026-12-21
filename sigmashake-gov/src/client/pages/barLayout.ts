export type BarRowId = "home" | "workspace";

export interface BarLayout {
	rows: BarRowId[];
	items: Record<BarRowId, string[]>;
}

export const BAR_LAYOUT_PREF_KEY = "bar_layout";

export const BAR_DEFAULT_ROWS: readonly BarRowId[] = ["workspace", "home"];

export const BAR_TOOL_IDS = [
	"tool-status",
	"capture",
	"attach",
	"rule-lock",
	"config-guard",
	"memory-guard",
	"sync-rules",
] as const;

export type BarToolId = (typeof BAR_TOOL_IDS)[number];

export const BAR_METRIC_KEYS = ["allowed", "blocked", "asks", "force", "total", "sessions", "agents", "workspaces"] as const;

export type BarMetricKey = (typeof BAR_METRIC_KEYS)[number];

export type BarMetricId = `metric-${BarMetricKey}`;

export function metricItemId(key: BarMetricKey): BarMetricId {
	return `metric-${key}`;
}

export const BAR_METRIC_IDS: readonly BarMetricId[] = BAR_METRIC_KEYS.map(metricItemId);

export const BAR_HOST_IDS = [
	"host-note",
	"host-build",
	"host-test",
	"host-push",
	"host-light",
	"host-sessions",
	"host-cpu",
	"host-mem",
	"host-gpu",
	"host-disk",
	"host-worktrees",
	"host-scion",
	"host-dev-speed",
] as const;

export type BarHostId = (typeof BAR_HOST_IDS)[number];

export const BAR_RUN_IDS = ["run-play", "run-mute"] as const;

export const BAR_HEAD_IDS = ["sidebar-toggle"] as const;

export type BarHeadId = (typeof BAR_HEAD_IDS)[number];

export type BarRunId = (typeof BAR_RUN_IDS)[number];

const BAR_PLACE_IDS: ReadonlySet<string> = new Set<string>([...BAR_METRIC_IDS, ...BAR_HOST_IDS, "tool-status", "sidebar-toggle"]);

export function barHoldsPlace(id: string): boolean {
	return BAR_PLACE_IDS.has(id);
}

export const BAR_DEFAULT_ITEMS: Readonly<Record<BarRowId, readonly string[]>> = {
	home: ["leader", "help", "palette", "overflow"],
	workspace: [
		...BAR_HEAD_IDS,
		...BAR_METRIC_IDS,
		...BAR_HOST_IDS,
		...BAR_TOOL_IDS,
		"clock",
		"graph-panel",
		"graph-bg",
		...BAR_RUN_IDS,
		"fullscreen",
	],
};

const BAR_LEGACY_GROUP_PARTS: ReadonlyMap<string, readonly string[]> = new Map<string, readonly string[]>([
	["tools", BAR_TOOL_IDS],
	["metrics", BAR_METRIC_IDS],
	["host-status", BAR_HOST_IDS],
	["run", BAR_RUN_IDS],
]);

export const BAR_LABELS: Readonly<Record<string, string>> = {
	home: "Home row",
	workspace: "Workspace row",
	"sidebar-toggle": "Toggle sidebar",
	leader: "Leader key",
	help: "Help",
	palette: "Command palette",
	overflow: "More terminal actions",
	"metric-allowed": "Allowed metric",
	"metric-blocked": "Blocked metric",
	"metric-asks": "Asks metric",
	"metric-force": "Force metric",
	"metric-total": "Total metric",
	"metric-sessions": "Sessions metric",
	"metric-agents": "Agents metric",
	"metric-workspaces": "Workspaces metric",
	"host-note": "Gate note",
	"host-build": "Build gate",
	"host-test": "Test gate",
	"host-push": "Push gate",
	"host-light": "Light side street",
	"host-sessions": "Gate sessions",
	"host-cpu": "CPU load",
	"host-mem": "Memory load",
	"host-gpu": "GPU load",
	"host-disk": "Disk usage",
	"host-worktrees": "Worktrees",
	"host-scion": "Scion",
	"host-dev-speed": "Dev speed",
	"tool-status": "Tool status message",
	capture: "Capture screenshot",
	attach: "Attach files",
	"rule-lock": "Rule lock",
	"config-guard": "Config Guard",
	"memory-guard": "Memory Guard",
	"sync-rules": "Sync rules",
	clock: "Clock",
	"graph-panel": "Graph panel",
	"graph-bg": "Graph background",
	"run-play": "Play run",
	"run-mute": "Mute run sound",
	fullscreen: "Fullscreen",
};

export function defaultBarLayout(): BarLayout {
	return {
		rows: [...BAR_DEFAULT_ROWS],
		items: {home: [...BAR_DEFAULT_ITEMS.home], workspace: [...BAR_DEFAULT_ITEMS.workspace]},
	};
}

function mergeRows(saved: unknown): BarRowId[] {
	const out: BarRowId[] = [];
	const list: readonly unknown[] = Array.isArray(saved) ? saved : [];
	for (const id of list) {
		const known = BAR_DEFAULT_ROWS.find((d) => d === id);
		if (known !== undefined && !out.includes(known)) out.push(known);
	}
	for (const id of BAR_DEFAULT_ROWS) if (!out.includes(id)) out.push(id);
	return out;
}

function savedItemIds(saved: unknown): string[] {
	const list: readonly unknown[] = Array.isArray(saved) ? saved : [];
	const out: string[] = [];
	for (const id of list) {
		if (typeof id === "string") out.push(...(BAR_LEGACY_GROUP_PARTS.get(id) ?? [id]));
	}
	return out;
}

function isHeadId(id: string): boolean {
	return BAR_HEAD_IDS.some((head) => head === id);
}

function mergeItems(saved: Readonly<Record<string, unknown>>): Record<BarRowId, string[]> {
	const known = new Set<string>([...BAR_DEFAULT_ITEMS.home, ...BAR_DEFAULT_ITEMS.workspace]);
	const taken = new Set<string>();
	const out: Record<BarRowId, string[]> = {home: [], workspace: []};
	for (const row of BAR_DEFAULT_ROWS) {
		for (const id of savedItemIds(saved[row])) {
			if (!known.has(id) || taken.has(id)) continue;
			taken.add(id);
			out[row].push(id);
		}
	}
	for (const row of BAR_DEFAULT_ROWS) {
		for (const id of BAR_DEFAULT_ITEMS[row]) {
			if (!taken.has(id) && !isHeadId(id)) out[row].push(id);
		}
	}
	out.workspace.unshift(...BAR_HEAD_IDS.filter((id) => !taken.has(id)));
	return out;
}

export function mergeBarLayout(saved: unknown): BarLayout {
	if (typeof saved !== "object" || saved === null || Array.isArray(saved)) return defaultBarLayout();
	const doc = saved as Record<string, unknown>;
	const items = typeof doc["items"] === "object" && doc["items"] !== null ? (doc["items"] as Record<string, unknown>) : {};
	return {rows: mergeRows(doc["rows"]), items: mergeItems(items)};
}

function moveId<T>(list: readonly T[], id: T, toIndex: number): readonly T[] {
	const from = list.indexOf(id);
	const to = Math.max(0, Math.min(list.length - 1, toIndex));
	if (from < 0 || from === to) return list;
	const next = [...list];
	next.splice(from, 1);
	next.splice(to, 0, id);
	return next;
}

export function moveBarItem(layout: BarLayout, row: BarRowId, id: string, toIndex: number): BarLayout {
	const next = moveId(layout.items[row], id, toIndex);
	if (next === layout.items[row]) return layout;
	return {...layout, items: {...layout.items, [row]: [...next]}};
}

export function moveBarRow(layout: BarLayout, row: BarRowId, toIndex: number): BarLayout {
	const next = moveId(layout.rows, row, toIndex);
	if (next === layout.rows) return layout;
	return {...layout, rows: [...next]};
}

export function rowOf(layout: BarLayout, id: string): BarRowId | null {
	return layout.rows.find((row) => layout.items[row].includes(id)) ?? null;
}

export function moveBarItemTo(layout: BarLayout, id: string, toRow: BarRowId, beforeId: string | null): BarLayout {
	const fromRow = rowOf(layout, id);
	if (fromRow === null || beforeId === id) return layout;
	const rest = layout.items[fromRow].filter((x) => x !== id);
	const base = fromRow === toRow ? rest : [...layout.items[toRow]];
	const at = beforeId === null ? -1 : base.indexOf(beforeId);
	const list = [...base];
	list.splice(at < 0 ? list.length : at, 0, id);
	const unchanged = fromRow === toRow && list.every((x, i) => x === layout.items[toRow][i]);
	if (unchanged) return layout;
	return {...layout, items: {...layout.items, [fromRow]: fromRow === toRow ? list : rest, [toRow]: list}};
}

export interface BarPlace {
	row: BarRowId;
	target: string | null;
}

export function acrossTarget(
	layout: BarLayout,
	visible: readonly string[],
	row: BarRowId,
	id: string,
	step: -1 | 1,
): BarPlace | null {
	const toRow = layout.rows[layout.rows.indexOf(row) + step];
	if (toRow === undefined) return null;
	const position = layout.items[row].filter((x) => visible.includes(x)).indexOf(id);
	const shown = layout.items[toRow].filter((x) => visible.includes(x));
	return {row: toRow, target: shown[Math.max(0, position)] ?? null};
}

export type BarSide = "before" | "after";

export function dropSide(layout: BarLayout, held: BarHold, targetRow: BarRowId, targetId: string): BarSide {
	if (held.kind === "row") return layout.rows.indexOf(held.row) < layout.rows.indexOf(targetRow) ? "after" : "before";
	if (held.row !== targetRow) return "before";
	const list = layout.items[targetRow];
	return list.indexOf(held.id) < list.indexOf(targetId) ? "after" : "before";
}

export function stepTarget(list: readonly string[], visible: readonly string[], id: string, step: -1 | 1): string {
	const shown = list.filter((x) => visible.includes(x));
	const at = shown.indexOf(id);
	if (at < 0) return id;
	return shown[Math.max(0, Math.min(shown.length - 1, at + step))] ?? id;
}

export type BarStored = {state: "failed"} | {state: "none"} | {state: "stored"; layout: BarLayout};

export function readStoredLayout(prefs: Readonly<Record<string, unknown>> | null): BarStored {
	if (prefs === null) return {state: "failed"};
	const stored = prefs[BAR_LAYOUT_PREF_KEY];
	if (stored === undefined || stored === null) return {state: "none"};
	return {state: "stored", layout: mergeBarLayout(stored)};
}

export type BarKind = "row" | "item";

export interface BarHold {
	kind: BarKind;
	row: BarRowId;
	id: string;
}

export function barName(id: string): string {
	return BAR_LABELS[id] ?? id;
}

export function handleKey(kind: BarKind, row: BarRowId, id: string): string {
	return kind === "row" ? `row:${row}` : `item:${row}:${id}`;
}

export function placeBar(
	layout: BarLayout,
	kind: BarKind,
	row: BarRowId,
	id: string,
	targetId: string | null,
	targetRow: BarRowId = row,
): BarLayout {
	if (kind === "row") return targetId === null ? layout : moveBarRow(layout, row, layout.rows.findIndex((r) => r === targetId));
	if (targetRow === row && targetId !== null) return moveBarItem(layout, row, id, layout.items[row].indexOf(targetId));
	return moveBarItemTo(layout, id, targetRow, targetId);
}

export function moveWords(
	before: BarLayout,
	next: BarLayout,
	kind: BarKind,
	row: BarRowId,
	id: string,
	visible: readonly string[],
): string {
	const at = kind === "row" ? row : (rowOf(next, id) ?? row);
	const shown = (kind === "row" ? next.rows : next.items[at]).filter((x) => visible.includes(x));
	const verb = next === before ? "is at" : "moved to";
	const where = kind === "item" && at !== row ? ` in the ${barName(at).toLowerCase()}` : "";
	return `${barName(id)} ${verb} position ${shown.indexOf(id) + 1} of ${shown.length}${where}.`;
}

export type BarClick = {act: "pickup"} | {act: "putdown"} | {act: "move"; from: BarHold} | {act: "refuse"; from: BarHold};

export function decideClick(held: BarHold | null, at: BarHold): BarClick {
	if (held === null) return {act: "pickup"};
	if (held.kind === at.kind && held.row === at.row && held.id === at.id) return {act: "putdown"};
	return held.kind === at.kind ? {act: "move", from: held} : {act: "refuse", from: held};
}

export function refusalWords(held: BarHold): string {
	const where = held.kind === "item" ? "a button or the end of a row" : "a row";
	return `${barName(held.id)} is still picked up. Choose ${where}.`;
}

export function editOffWords(held: BarHold | null): string {
	return held === null ? "Bar edit mode off." : `${barName(held.id)} put down. Bar edit mode off.`;
}

const ROW_STEPS: ReadonlyMap<string, -1 | 1> = new Map<string, -1 | 1>([
	["ArrowUp", -1],
	["ArrowDown", 1],
]);
const ITEM_ALONG_STEPS: ReadonlyMap<string, -1 | 1> = new Map<string, -1 | 1>([
	["ArrowLeft", -1],
	["ArrowRight", 1],
]);

export interface BarKeyEvent {
	key: string;
	altKey: boolean;
	ctrlKey: boolean;
	metaKey: boolean;
	shiftKey: boolean;
}

export type BarKeyAction =
	| {act: "ignore"}
	| {act: "release"}
	| {act: "step"; step: -1 | 1}
	| {act: "step"; step: -1 | 1; across: true};

const IGNORE: BarKeyAction = {act: "ignore"};

export function hasModifier(e: BarKeyEvent): boolean {
	return e.altKey || e.ctrlKey || e.metaKey || e.shiftKey;
}

export function decideKey(e: BarKeyEvent, kind: BarKind, holding: boolean): BarKeyAction {
	if (hasModifier(e)) return IGNORE;
	if (e.key === "Escape") return holding ? {act: "release"} : IGNORE;
	if (kind === "row") {
		const rowStep = ROW_STEPS.get(e.key);
		return rowStep === undefined ? IGNORE : {act: "step", step: rowStep};
	}
	const along = ITEM_ALONG_STEPS.get(e.key);
	if (along !== undefined) return {act: "step", step: along};
	const across = ROW_STEPS.get(e.key);
	return across === undefined ? IGNORE : {act: "step", step: across, across: true};
}
