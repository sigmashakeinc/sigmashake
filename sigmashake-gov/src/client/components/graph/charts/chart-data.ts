import type { Decision } from "../../../core/types";
import type { EvalBurst } from "../../../core/eval-burst";

export const DECISION_ORDER: readonly Decision[] = [
	"allow",
	"ask",
	"force",
	"block",
	"log",
	"shadow",
] as const;

export function burstId(b: EvalBurst): string {
	return b.audit_id ?? `${b.ts_ms}:${b.tool}`;
}

function emptyDecisionTally(): Record<Decision, number> {
	return { allow: 0, block: 0, log: 0, shadow: 0, ask: 0, force: 0 };
}

export interface ToolAggregate {
	tool: string;
	count: number;
	totalDurationNs: number;
	byDecision: Record<Decision, number>;
	dominant: Decision;
}

function dominantDecision(tally: Record<Decision, number>): Decision {
	let best: Decision = "allow";
	let bestN = -1;
	for (const d of DECISION_ORDER) {
		if (tally[d] > bestN) {
			bestN = tally[d];
			best = d;
		}
	}
	return best;
}

function foldToolTail(tail: readonly ToolAggregate[]): ToolAggregate {
	const more: ToolAggregate = {
		tool: `+${tail.length} more`,
		count: 0,
		totalDurationNs: 0,
		byDecision: emptyDecisionTally(),
		dominant: "shadow",
	};
	for (const t of tail) {
		more.count += t.count;
		more.totalDurationNs += t.totalDurationNs;
		for (const d of DECISION_ORDER) more.byDecision[d] += t.byDecision[d];
	}
	return more;
}

function toolAggregateFor(
	map: Map<string, ToolAggregate>,
	b: EvalBurst,
): ToolAggregate {
	const found = map.get(b.tool);
	if (found) return found;
	const agg: ToolAggregate = {
		tool: b.tool,
		count: 0,
		totalDurationNs: 0,
		byDecision: emptyDecisionTally(),
		dominant: b.decision,
	};
	map.set(b.tool, agg);
	return agg;
}

export function aggregateByTool(
	bursts: readonly EvalBurst[],
	limit = 0,
): ToolAggregate[] {
	const map = new Map<string, ToolAggregate>();
	for (const b of bursts) {
		const agg = toolAggregateFor(map, b);
		agg.count += 1;
		agg.totalDurationNs += b.duration_ns;
		agg.byDecision[b.decision] += 1;
	}
	const all = Array.from(map.values());
	for (const agg of all) agg.dominant = dominantDecision(agg.byDecision);
	all.sort((a, b) => b.count - a.count || a.tool.localeCompare(b.tool));
	if (limit > 0 && all.length > limit) {
		const head = all.slice(0, limit - 1);
		head.push(foldToolTail(all.slice(limit - 1)));
		return head;
	}
	return all;
}

export interface TraceRow {
	id: string;
	tool: string;
	decision: Decision;
	rule_id: string | null;
	ts_ms: number;
	durationNs: number;
	startFrac: number;
	widthFrac: number;
}

export interface TraceModel {
	rows: TraceRow[];
	t0: number;
	t1: number;
	maxDurationNs: number;
}

export function buildTraceModel(bursts: readonly EvalBurst[]): TraceModel {
	if (bursts.length === 0) {
		return { rows: [], t0: 0, t1: 0, maxDurationNs: 0 };
	}
	const sorted = [...bursts].sort((a, b) => a.ts_ms - b.ts_ms);
	const t0 = sorted[0]!.ts_ms;
	const t1 = sorted[sorted.length - 1]!.ts_ms;
	const span = Math.max(1, t1 - t0);
	let maxDurationNs = 0;
	for (const b of sorted) {
		if (b.duration_ns > maxDurationNs) maxDurationNs = b.duration_ns;
	}
	const logMax = Math.log10(Math.max(1, maxDurationNs) + 1);
	const rows: TraceRow[] = sorted.map((b) => {
		const startFrac = (b.ts_ms - t0) / span;
		const logDur = Math.log10(Math.max(0, b.duration_ns) + 1);
		const ratio = logMax > 0 ? logDur / logMax : 0;
		const widthFrac = 0.04 + ratio * 0.96;
		return {
			id: burstId(b),
			tool: b.tool,
			decision: b.decision,
			rule_id: b.rule_id,
			ts_ms: b.ts_ms,
			durationNs: b.duration_ns,
			startFrac,
			widthFrac,
		};
	});
	return { rows, t0, t1, maxDurationNs };
}

export interface FlameNode {
	name: string;
	value: number;
	depth: number;
	x0: number;
	x1: number;
	decision?: Decision;
	id?: string;
	children: FlameNode[];
}

export type FlameMetric = "count" | "duration";

type ToolGroup = {
	value: number;
	byDecision: Map<Decision, { value: number; ids: string[] }>;
};

function addToToolGroups(
	tools: Map<string, ToolGroup>,
	b: EvalBurst,
	v: number,
): void {
	let t = tools.get(b.tool);
	if (!t) {
		t = { value: 0, byDecision: new Map() };
		tools.set(b.tool, t);
	}
	t.value += v;
	let d = t.byDecision.get(b.decision);
	if (!d) {
		d = { value: 0, ids: [] };
		t.byDecision.set(b.decision, d);
	}
	d.value += v;
	d.ids.push(burstId(b));
}

function buildFlameLeaves(
	t: ToolGroup,
	x0: number,
	x1: number,
): FlameNode[] {
	const leaves: FlameNode[] = [];
	const decEntries = Array.from(t.byDecision.entries()).sort(
		(a, b) => b[1].value - a[1].value,
	);
	let dcursor = x0;
	const toolSpan = x1 - x0;
	for (const [decision, d] of decEntries) {
		const dw = (d.value / t.value) * toolSpan;
		const dx0 = dcursor;
		const dx1 = Math.min(x1, dcursor + dw);
		dcursor = dx1;
		const leaf: FlameNode = {
			name: decision,
			value: d.value,
			depth: 2,
			x0: dx0,
			x1: dx1,
			decision,
			children: [],
		};
		const onlyId = d.ids.length === 1 ? d.ids[0] : undefined;
		if (onlyId !== undefined) leaf.id = onlyId;
		leaves.push(leaf);
	}
	return leaves;
}

export function buildFlameModel(
	bursts: readonly EvalBurst[],
	rootName: string,
	metric: FlameMetric = "count",
): FlameNode {
	const valueOf = (b: EvalBurst): number =>
		metric === "duration" ? Math.max(0, b.duration_ns) : 1;

	const root: FlameNode = {
		name: rootName,
		value: 0,
		depth: 0,
		x0: 0,
		x1: 1,
		children: [],
	};
	if (bursts.length === 0) return root;

	const tools = new Map<string, ToolGroup>();
	for (const b of bursts) {
		const v = valueOf(b);
		root.value += v;
		addToToolGroups(tools, b, v);
	}
	if (root.value <= 0) return root;

	const toolEntries = Array.from(tools.entries()).sort(
		(a, b) => b[1].value - a[1].value || a[0].localeCompare(b[0]),
	);
	let cursor = 0;
	for (const [toolName, t] of toolEntries) {
		const w = t.value / root.value;
		const x0 = cursor;
		const x1 = Math.min(1, cursor + w);
		cursor = x1;
		const toolNode: FlameNode = {
			name: toolName,
			value: t.value,
			depth: 1,
			x0,
			x1,
			children: buildFlameLeaves(t, x0, x1),
		};
		root.children.push(toolNode);
	}
	return root;
}

export function flattenFlame(root: FlameNode): FlameNode[] {
	const out: FlameNode[] = [];
	const walk = (n: FlameNode): void => {
		out.push(n);
		for (const c of n.children) walk(c);
	};
	walk(root);
	return out;
}

export interface TreeNode {
	id: string;
	label: string;
	depth: number;
	x: number;
	y: number;
	value: number;
	decision?: Decision;
	burstId?: string;
	parent: string | null;
}

export interface TreeModel {
	nodes: TreeNode[];
	maxDepth: number;
}

const TREE_MAX_TOOLS = 8;

interface ToolLayout {
	name: string;
	value: number;
	dominant: Decision;
	leaves: { decision: Decision; value: number; ids: string[] }[];
}

function capToolEntries(tools: Map<string, ToolGroup>): {
	toolEntries: [string, ToolGroup][];
	folded: number;
} {
	let toolEntries = Array.from(tools.entries()).sort(
		(a, b) => b[1].value - a[1].value || a[0].localeCompare(b[0]),
	);
	let folded = 0;
	if (toolEntries.length > TREE_MAX_TOOLS) {
		const tail = toolEntries.slice(TREE_MAX_TOOLS - 1);
		for (const [, t] of tail) folded += t.value;
		toolEntries = toolEntries.slice(0, TREE_MAX_TOOLS - 1);
	}
	return { toolEntries, folded };
}

function buildToolLayouts(
	toolEntries: readonly [string, ToolGroup][],
	folded: number,
	toolCount: number,
): ToolLayout[] {
	const layouts: ToolLayout[] = toolEntries.map(([name, t]) => {
		const leaves = Array.from(t.byDecision.entries())
			.sort((a, b) => b[1].value - a[1].value)
			.map(([decision, d]) => ({ decision, value: d.value, ids: d.ids }));
		return {
			name,
			value: t.value,
			dominant: leaves[0]?.decision ?? "allow",
			leaves,
		};
	});
	if (folded > 0) {
		layouts.push({
			name: `+${toolCount - (TREE_MAX_TOOLS - 1)} more`,
			value: folded,
			dominant: "shadow",
			leaves: [],
		});
	}
	return layouts;
}

function makeLeafNode(
	leaf: ToolLayout["leaves"][number],
	toolId: string,
	li: number,
	x: number,
): TreeNode {
	const leafNode: TreeNode = {
		id: `${toolId}d${li}`,
		label: leaf.decision,
		depth: 2,
		x,
		y: 0.88,
		value: leaf.value,
		decision: leaf.decision,
		parent: toolId,
	};
	const onlyId = leaf.ids.length === 1 ? leaf.ids[0] : undefined;
	if (onlyId !== undefined) leafNode.burstId = onlyId;
	return leafNode;
}

function pushToolNodes(layouts: readonly ToolLayout[], nodes: TreeNode[]): number[] {
	const PAD = 0.06;
	const span = 1 - 2 * PAD;
	const totalSlots = layouts.reduce(
		(n, l) => n + Math.max(1, l.leaves.length),
		0,
	);
	let slot = 0;
	const toolXs: number[] = [];
	layouts.forEach((l, ti) => {
		const slotCount = Math.max(1, l.leaves.length);
		const leafXs: number[] = [];
		for (let i = 0; i < slotCount; i++) {
			leafXs.push(PAD + ((slot + 0.5) / totalSlots) * span);
			slot += 1;
		}
		const toolX = leafXs.reduce((a, b) => a + b, 0) / leafXs.length;
		toolXs.push(toolX);
		const toolId = `t${ti}`;
		nodes.push({
			id: toolId,
			label: l.name,
			depth: 1,
			x: toolX,
			y: 0.5,
			value: l.value,
			decision: l.dominant,
			parent: "root",
		});
		l.leaves.forEach((leaf, li) => {
			nodes.push(makeLeafNode(leaf, toolId, li, leafXs[li] ?? toolX));
		});
	});
	return toolXs;
}

export function buildTreeModel(
	bursts: readonly EvalBurst[],
	rootName: string,
): TreeModel {
	const root: TreeNode = {
		id: "root",
		label: rootName,
		depth: 0,
		x: 0.5,
		y: 0.12,
		value: bursts.length,
		parent: null,
	};
	if (bursts.length === 0) return { nodes: [root], maxDepth: 0 };

	const tools = new Map<string, ToolGroup>();
	for (const b of bursts) addToToolGroups(tools, b, 1);

	const { toolEntries, folded } = capToolEntries(tools);
	const layouts = buildToolLayouts(toolEntries, folded, tools.size);
	const nodes: TreeNode[] = [root];
	const toolXs = pushToolNodes(layouts, nodes);
	if (toolXs.length > 0) {
		root.x = toolXs.reduce((a, b) => a + b, 0) / toolXs.length;
	}

	const maxDepth = nodes.reduce((m, n) => Math.max(m, n.depth), 0);
	return { nodes, maxDepth };
}

export interface ThroughputBucket {
	bucketStart: number;
	count: number;
	byDecision: Record<Decision, number>;
}

export function buildThroughput(
	bursts: readonly EvalBurst[],
	bucketMs: number,
): ThroughputBucket[] {
	if (bursts.length === 0 || bucketMs <= 0) return [];
	const buckets = new Map<number, ThroughputBucket>();
	for (const b of bursts) {
		const key = Math.floor(b.ts_ms / bucketMs) * bucketMs;
		let bucket = buckets.get(key);
		if (!bucket) {
			bucket = { bucketStart: key, count: 0, byDecision: emptyDecisionTally() };
			buckets.set(key, bucket);
		}
		bucket.count += 1;
		bucket.byDecision[b.decision] += 1;
	}
	return Array.from(buckets.values()).sort(
		(a, b) => a.bucketStart - b.bucketStart,
	);
}

export function formatNs(ns: number): string {
	if (!Number.isFinite(ns) || ns <= 0) return "—";
	if (ns < 1_000) return `${Math.round(ns)}ns`;
	if (ns < 1_000_000) return `${(ns / 1000).toFixed(1)}µs`;
	return `${(ns / 1_000_000).toFixed(2)}ms`;
}
