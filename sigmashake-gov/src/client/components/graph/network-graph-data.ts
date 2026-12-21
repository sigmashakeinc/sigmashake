import type { Decision } from "../../core/types";
import type { EvalBurst } from "../../core/eval-burst";
import { isInternalTool } from "../../lib/tool-explainer";
import { sessionKeyOf } from "./types";

export const MAX_NETWORK_SESSIONS = 40;

export const MAX_NETWORK_TOOLS = 18;

export const MAX_NETWORK_EDGES = 400;

export interface NetworkSessionNode {
	kind: "session";
	id: string;
	sessionKey: string;
	label: string;
	count: number;
	lastTs: number;
	lastDecision: Decision;
	x: number;
	y: number;
}

export interface NetworkToolNode {
	kind: "tool";
	id: string;
	tool: string;
	label: string;
	count: number;
	lastTs: number;
	lastDecision: Decision;
	x: number;
	y: number;
}

export type NetworkNode = NetworkSessionNode | NetworkToolNode;

export interface NetworkEdge {
	id: string;
	source: string;
	target: string;
	sessionKey: string;
	tool: string;
	count: number;
	lastDecision: Decision;
}

export interface NetworkGraphData {
	nodes: NetworkNode[];
	edges: NetworkEdge[];
	totalSessions: number;
	totalTools: number;
	overflowSessions: number;
	overflowTools: number;
	overflowEdges: number;
}

export interface NetworkGraphOptions {
	maxSessions?: number;
	maxTools?: number;
	maxEdges?: number;
}

interface SessionAgg {
	sessionKey: string;
	count: number;
	lastTs: number;
	lastDecision: Decision;
	tools: Map<string, { count: number; lastTs: number; lastDecision: Decision }>;
}

function sessionNodeId(sessionKey: string): string {
	return `session:${sessionKey}`;
}

function toolNodeId(tool: string): string {
	return `tool:${tool}`;
}

function ringPositions(n: number, radius: number): { x: number; y: number }[] {
	if (n <= 0) return [];
	const out: { x: number; y: number }[] = [];
	for (let i = 0; i < n; i++) {
		const angle = -Math.PI / 2 + (i / n) * 2 * Math.PI;
		out.push({
			x: 0.5 + radius * Math.cos(angle),
			y: 0.5 + radius * Math.sin(angle),
		});
	}
	return out;
}

type ToolAgg = { count: number; lastTs: number; lastDecision: Decision };

function touchLast(
	agg: { lastTs: number; lastDecision: Decision },
	ts: number,
	decision: Decision,
): void {
	if (ts >= agg.lastTs) {
		agg.lastTs = ts;
		agg.lastDecision = decision;
	}
}

function foldSessions(allBursts: readonly EvalBurst[]): Map<string, SessionAgg> {
	const sessions = new Map<string, SessionAgg>();
	for (const b of allBursts) {
		if (isInternalTool(b.tool)) continue;
		const key = sessionKeyOf(b);
		let s = sessions.get(key);
		if (!s) {
			s = { sessionKey: key, count: 0, lastTs: 0, lastDecision: b.decision, tools: new Map() };
			sessions.set(key, s);
		}
		s.count += 1;
		touchLast(s, b.ts_ms, b.decision);
		let t = s.tools.get(b.tool);
		if (!t) {
			t = { count: 0, lastTs: 0, lastDecision: b.decision };
			s.tools.set(b.tool, t);
		}
		t.count += 1;
		touchLast(t, b.ts_ms, b.decision);
	}
	return sessions;
}

function sumToolTotals(kept: readonly SessionAgg[]): Map<string, ToolAgg> {
	const toolTotals = new Map<string, ToolAgg>();
	for (const s of kept) {
		for (const [tool, agg] of s.tools) {
			let t = toolTotals.get(tool);
			if (!t) {
				t = { count: 0, lastTs: 0, lastDecision: agg.lastDecision };
				toolTotals.set(tool, t);
			}
			t.count += agg.count;
			touchLast(t, agg.lastTs, agg.lastDecision);
		}
	}
	return toolTotals;
}

interface LayoutNodes {
	nodes: NetworkNode[];
	sessionIdByKey: Map<string, string>;
	toolIdByName: Map<string, string>;
}

function layoutNodes(
	keptSessionAggs: readonly SessionAgg[],
	keptToolEntries: readonly [string, ToolAgg][],
): LayoutNodes {
	const sessionsForLayout = [...keptSessionAggs].sort((a, b) =>
		a.sessionKey.localeCompare(b.sessionKey),
	);
	const toolsForLayout = [...keptToolEntries].sort((a, b) =>
		a[0].localeCompare(b[0]),
	);

	const sessionPositions = ringPositions(sessionsForLayout.length, 0.44);
	const toolPositions = ringPositions(toolsForLayout.length, 0.2);

	const nodes: NetworkNode[] = [];
	const sessionIdByKey = new Map<string, string>();
	sessionsForLayout.forEach((s, i) => {
		const id = sessionNodeId(s.sessionKey);
		sessionIdByKey.set(s.sessionKey, id);
		const pos = sessionPositions[i] ?? { x: 0.5, y: 0.5 };
		nodes.push({
			kind: "session",
			id,
			sessionKey: s.sessionKey,
			label: s.sessionKey,
			count: s.count,
			lastTs: s.lastTs,
			lastDecision: s.lastDecision,
			x: pos.x,
			y: pos.y,
		});
	});
	const toolIdByName = new Map<string, string>();
	toolsForLayout.forEach(([tool, agg], i) => {
		const id = toolNodeId(tool);
		toolIdByName.set(tool, id);
		const pos = toolPositions[i] ?? { x: 0.5, y: 0.5 };
		nodes.push({
			kind: "tool",
			id,
			tool,
			label: tool,
			count: agg.count,
			lastTs: agg.lastTs,
			lastDecision: agg.lastDecision,
			x: pos.x,
			y: pos.y,
		});
	});
	return { nodes, sessionIdByKey, toolIdByName };
}

function buildEdges(
	keptSessionAggs: readonly SessionAgg[],
	keptToolNames: ReadonlySet<string>,
	sessionIdByKey: ReadonlyMap<string, string>,
	toolIdByName: ReadonlyMap<string, string>,
): NetworkEdge[] {
	const allEdges: NetworkEdge[] = [];
	for (const s of keptSessionAggs) {
		const sourceId = sessionIdByKey.get(s.sessionKey);
		if (!sourceId) continue;
		for (const [tool, agg] of s.tools) {
			if (!keptToolNames.has(tool)) continue;
			const targetId = toolIdByName.get(tool);
			if (!targetId) continue;
			allEdges.push({
				id: `${sourceId}->${targetId}`,
				source: sourceId,
				target: targetId,
				sessionKey: s.sessionKey,
				tool,
				count: agg.count,
				lastDecision: agg.lastDecision,
			});
		}
	}
	allEdges.sort((a, b) => b.count - a.count || a.id.localeCompare(b.id));
	return allEdges;
}

export function aggregateNetworkGraph(
	allBursts: readonly EvalBurst[],
	opts: NetworkGraphOptions = {},
): NetworkGraphData {
	const maxSessions = opts.maxSessions ?? MAX_NETWORK_SESSIONS;
	const maxTools = opts.maxTools ?? MAX_NETWORK_TOOLS;
	const maxEdges = opts.maxEdges ?? MAX_NETWORK_EDGES;

	const sessions = foldSessions(allBursts);
	const totalSessions = sessions.size;

	const byRecency = Array.from(sessions.values()).sort(
		(a, b) => b.lastTs - a.lastTs || a.sessionKey.localeCompare(b.sessionKey),
	);
	const keptSessionAggs = byRecency.slice(0, maxSessions);
	const overflowSessions = Math.max(0, totalSessions - keptSessionAggs.length);

	const toolTotals = sumToolTotals(keptSessionAggs);
	const totalTools = toolTotals.size;

	const byCount = Array.from(toolTotals.entries()).sort(
		(a, b) => b[1].count - a[1].count || a[0].localeCompare(b[0]),
	);
	const keptToolEntries = byCount.slice(0, maxTools);
	const overflowTools = Math.max(0, totalTools - keptToolEntries.length);
	const keptToolNames = new Set(keptToolEntries.map(([tool]) => tool));

	const { nodes, sessionIdByKey, toolIdByName } = layoutNodes(
		keptSessionAggs,
		keptToolEntries,
	);

	const allEdges = buildEdges(
		keptSessionAggs,
		keptToolNames,
		sessionIdByKey,
		toolIdByName,
	);
	const edges = allEdges.slice(0, maxEdges);
	const overflowEdges = Math.max(0, allEdges.length - edges.length);

	return {
		nodes,
		edges,
		totalSessions,
		totalTools,
		overflowSessions,
		overflowTools,
		overflowEdges,
	};
}
