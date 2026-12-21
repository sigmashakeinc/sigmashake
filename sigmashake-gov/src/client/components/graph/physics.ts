import type { GraphEdge, GraphNode } from "./types";

export const ROTATION_SPEED = (2 * Math.PI) / 60_000;

const GOLDEN_ANGLE = 2.39996322972865332;
const SPIRAL_R0 = 16;
const SPIRAL_STEP_MAX = 22;
const ARM_TWIST = 0.4;
const MIN_NODE_GAP = 14;
const ARM_FALLBACK_THRESHOLD = 8;
const CANVAS_MARGIN = 24;

function bucketBySession(nodes: GraphNode[]): Map<string, GraphNode[]> {
	const bySess = new Map<string, GraphNode[]>();
	for (const n of nodes) {
		if (n.exitingAt != null) continue;
		const list = bySess.get(n.session);
		if (list) list.push(n);
		else bySess.set(n.session, [n]);
	}
	for (const list of bySess.values()) {
		list.sort((a, b) => a.ts_ms - b.ts_ms);
	}
	return bySess;
}

interface SpiralParams {
	sessions: string[];
	canvasExtent: number;
	radialStep: number;
	effectiveTwist: number;
}

function spiralParams(
	bySess: Map<string, GraphNode[]>,
	cx: number,
	cy: number,
): SpiralParams {
	const canvasExtent = Math.min(cx, cy) - CANVAS_MARGIN;
	const sessions = Array.from(bySess.keys()).sort();

	let maxCount = 0;
	for (const list of bySess.values()) {
		if (list.length > maxCount) maxCount = list.length;
	}
	const radialStep = Math.max(
		1,
		Math.min(
			SPIRAL_STEP_MAX,
			(canvasExtent - SPIRAL_R0) / Math.max(1, maxCount - 1),
		),
	);

	const r0 = SPIRAL_R0;
	const r1 = SPIRAL_R0 + radialStep;
	const cosMaxVal =
		(r0 * r0 + r1 * r1 - MIN_NODE_GAP * MIN_NODE_GAP) / (2 * r0 * r1);
	const minTwist = Math.acos(Math.min(1, Math.max(-1, cosMaxVal)));
	const effectiveTwist = Math.max(ARM_TWIST, minTwist);
	return { sessions, canvasExtent, radialStep, effectiveTwist };
}

function eachArmNode(
	bySess: Map<string, GraphNode[]>,
	sessions: readonly string[],
	visit: (n: GraphNode, si: number, k: number) => void,
): void {
	for (let si = 0; si < sessions.length; si++) {
		const session = sessions[si];
		if (session === undefined) continue;
		const sessNodes = bySess.get(session);
		if (!sessNodes) continue;
		for (let k = 0; k < sessNodes.length; k++) {
			const n = sessNodes[k];
			if (!n) continue;
			visit(n, si, k);
		}
	}
}

function flattenByAge(bySess: Map<string, GraphNode[]>): GraphNode[] {
	const allNodes: GraphNode[] = [];
	for (const list of bySess.values()) {
		for (const n of list) allNodes.push(n);
	}
	allNodes.sort((a, b) => a.ts_ms - b.ts_ms);
	return allNodes;
}

function totalStepFor(canvasExtent: number, count: number): number {
	return Math.max(
		1,
		Math.min(
			SPIRAL_STEP_MAX,
			(canvasExtent - SPIRAL_R0) / Math.max(1, count - 1),
		),
	);
}

export function assignSpiralSlots(
	nodes: GraphNode[],
	cx: number,
	cy: number,
): void {
	const bySess = bucketBySession(nodes);
	if (bySess.size === 0) return;

	const { sessions, canvasExtent, radialStep, effectiveTwist } = spiralParams(
		bySess,
		cx,
		cy,
	);
	const numSessions = sessions.length;

	if (numSessions <= ARM_FALLBACK_THRESHOLD) {
		eachArmNode(bySess, sessions, (n, si, k) => {
			const armPhi = (si * 2 * Math.PI) / numSessions;
			n.slotPhi = armPhi + k * effectiveTwist;
			n.slotR = SPIRAL_R0 + k * radialStep;
		});
	} else {
		const allNodes = flattenByAge(bySess);
		const totalStep = totalStepFor(canvasExtent, allNodes.length);
		for (let k = 0; k < allNodes.length; k++) {
			const n = allNodes[k];
			if (!n) continue;
			n.slotPhi = k * GOLDEN_ANGLE;
			n.slotR = SPIRAL_R0 + k * totalStep;
		}
	}
}

export function applySpiralRotation(
	nodes: GraphNode[],
	cx: number,
	cy: number,
	rotationOffset: number,
): void {
	for (const n of nodes) {
		if (n.slotR == null || n.slotPhi == null) continue;
		n.x = cx + n.slotR * Math.cos(n.slotPhi + rotationOffset);
		n.y = cy + n.slotR * Math.sin(n.slotPhi + rotationOffset);
	}
}

export function assignSpiralTargets(
	nodes: GraphNode[],
	cx: number,
	cy: number,
	rotationOffset = 0,
): void {
	const bySess = bucketBySession(nodes);
	if (bySess.size === 0) return;

	const { sessions, canvasExtent, radialStep, effectiveTwist } = spiralParams(
		bySess,
		cx,
		cy,
	);
	const numSessions = sessions.length;

	if (numSessions <= ARM_FALLBACK_THRESHOLD) {
		eachArmNode(bySess, sessions, (n, si, k) => {
			const armPhi = (si * 2 * Math.PI) / numSessions + rotationOffset;
			const theta = armPhi + k * effectiveTwist;
			const r = SPIRAL_R0 + k * radialStep;
			n.tx = cx + r * Math.cos(theta);
			n.ty = cy + r * Math.sin(theta);
		});
	} else {
		const allNodes = flattenByAge(bySess);
		const totalStep = totalStepFor(canvasExtent, allNodes.length);
		for (let k = 0; k < allNodes.length; k++) {
			const n = allNodes[k];
			if (!n) continue;
			const theta = k * GOLDEN_ANGLE + rotationOffset;
			const r = SPIRAL_R0 + k * totalStep;
			n.tx = cx + r * Math.cos(theta);
			n.ty = cy + r * Math.sin(theta);
		}
	}
}

export function tickSpringToTargets(nodes: GraphNode[], _dt: number): void {
	for (const n of nodes) {
		if (n.tx == null || n.ty == null) continue;
		n.x = n.tx;
		n.y = n.ty;
		n.vx = 0;
		n.vy = 0;
	}
}

export function sessionCentroids(
	nodes: readonly GraphNode[],
): Map<string, { x: number; y: number; n: number }> {
	const m = new Map<string, { x: number; y: number; n: number }>();
	for (const n of nodes) {
		const prev = m.get(n.session);
		if (prev) {
			prev.x += n.x;
			prev.y += n.y;
			prev.n += 1;
		} else {
			m.set(n.session, { x: n.x, y: n.y, n: 1 });
		}
	}
	for (const c of m.values()) {
		c.x /= c.n;
		c.y /= c.n;
	}
	return m;
}

export function deriveSessionEdges(
	nodes: readonly GraphNode[],
	windowMs: number,
): GraphEdge[] {
	const edges: GraphEdge[] = [];
	const bySession = new Map<string, GraphNode[]>();
	for (const n of nodes) {
		const list = bySession.get(n.session);
		if (list) list.push(n);
		else bySession.set(n.session, [n]);
	}
	for (const list of bySession.values()) {
		list.sort((a, b) => a.ts_ms - b.ts_ms);
		for (let i = 1; i < list.length; i++) {
			const prev = list[i - 1];
			const cur = list[i];
			if (!prev || !cur) continue;
			if (cur.ts_ms - prev.ts_ms <= windowMs) {
				edges.push({ source: prev.id, target: cur.id, kind: "session" });
			}
		}
	}
	return edges;
}
