import type { LivingEdge, LivingNode, LivingNodeKind } from "./living-graph-model";
import type { LayoutEngine } from "./living-layout-engine";

export interface LayoutPoint {
	x: number;
	y: number;
	tx: number;
	ty: number;
	r: number;
}

const CANVAS_MARGIN = 28;

const ICON_SPRITE_SCALE = 2.3;
const ICON_MIN_PX = 11;

const LABEL_PILL_GAP_PX = 6;
const LABEL_PILL_H_PX = 16;
const LABEL_ALWAYS_ON_NODE_THRESHOLD = 28;

const RANK_OF: Readonly<Record<LivingNodeKind, 0 | 1 | 2>> = Object.freeze({
	agent: 0,
	host: 0,
	tool: 1,
	fs: 2,
	net: 2,
	rule: 2,
});

const RANK_GAP_SAFETY = 1.1;

const RANK_VISIBLE_CAP = 48;

const RADIUS_BY_KIND: Readonly<Record<LivingNodeKind, number>> = Object.freeze({
	agent: 10,
	host: 12,
	tool: 7,
	fs: 5,
	net: 6,
	rule: 5,
});

const RADIUS_COUNT_SCALE = 0.7;
const RADIUS_COUNT_FLOOR = 4;
const RADIUS_MAX_BONUS = 5;

function radiusFromKindCount(kind: LivingNodeKind, count: number): number {
	const base = RADIUS_BY_KIND[kind];
	if (count <= 1) return base;
	const bonus = Math.min(
		RADIUS_MAX_BONUS,
		Math.log2(1 + count / RADIUS_COUNT_FLOOR) * RADIUS_COUNT_SCALE,
	);
	return base + Math.max(0, bonus);
}

export function nodeRadius(node: LivingNode): number {
	return radiusFromKindCount(node.kind, node.count);
}

function drawnVerticalHalfExtent(node: LivingNode, accountForLabel: boolean): number {
	const r = nodeRadius(node);
	const icon = Math.max(ICON_MIN_PX, r * ICON_SPRITE_SCALE) / 2;
	if (!accountForLabel) return Math.max(r, icon);
	return Math.max(r, icon, icon + LABEL_PILL_GAP_PX + LABEL_PILL_H_PX);
}

function drawnHalfWidth(
	node: LivingNode,
	labelHalfWidths?: ReadonlyMap<string, number>,
): number {
	const r = nodeRadius(node);
	const icon = Math.max(ICON_MIN_PX, r * ICON_SPRITE_SCALE) / 2;
	const label = labelHalfWidths?.get(node.id) ?? 0;
	return Math.max(r, icon, label);
}

function rankHalfWidth(
	rankNodes: readonly LivingNode[],
	labelHalfWidths?: ReadonlyMap<string, number>,
): number {
	let max = 0;
	for (const n of rankNodes) {
		const half = drawnHalfWidth(n, labelHalfWidths);
		if (half > max) max = half;
	}
	return max;
}

const RANK2_FS_SIBLING_CLUSTER_THRESHOLD = 3;

const RANK2_RULE_SIBLING_CLUSTER_THRESHOLD = 3;

const FS_MORE_MARK = "::fs-more::";

export function ruleFamilyKey(ruleId: string): string {
	const idx = Math.max(ruleId.lastIndexOf("-"), ruleId.lastIndexOf("_"));
	if (idx <= 0) return ruleId;
	return ruleId.slice(0, idx);
}

interface SiblingFold {
	visible: LivingNode[];
	clusters: Array<{ id: string; count: number }>;
}

function foldSiblingsByGroup(
	rankNodes: readonly LivingNode[],
	threshold: number,
	groupKeyOf: (node: LivingNode) => string | null,
	clusterKind: LivingNodeKind,
): SiblingFold {
	const { byGroup, passthrough } = bucketByGroup(rankNodes, groupKeyOf);
	if (byGroup.size === 0) return { visible: passthrough, clusters: [] };

	const out = passthrough;
	const clusters: Array<{ id: string; count: number }> = [];
	const groupIds = Array.from(byGroup.keys()).sort();
	for (const groupId of groupIds) {
		const siblings = byGroup.get(groupId);
		if (!siblings) continue;
		if (siblings.length <= threshold) {
			out.push(...siblings);
			continue;
		}
		const cluster = foldOneGroup(out, groupId, siblings, threshold, clusterKind);
		clusters.push(cluster);
	}
	return { visible: out, clusters };
}

function bucketByGroup(
	rankNodes: readonly LivingNode[],
	groupKeyOf: (node: LivingNode) => string | null,
): { byGroup: Map<string, LivingNode[]>; passthrough: LivingNode[] } {
	const byGroup = new Map<string, LivingNode[]>();
	const passthrough: LivingNode[] = [];
	for (const n of rankNodes) {
		const key = groupKeyOf(n);
		if (key === null) {
			passthrough.push(n);
			continue;
		}
		const arr = byGroup.get(key);
		if (arr) arr.push(n);
		else byGroup.set(key, [n]);
	}
	return { byGroup, passthrough };
}

function foldOneGroup(
	out: LivingNode[],
	groupId: string,
	siblings: LivingNode[],
	threshold: number,
	clusterKind: LivingNodeKind,
): { id: string; count: number } {
	siblings.sort((a, b) => a.id.localeCompare(b.id));
	const keepCount = Math.max(1, threshold - 1);
	const keep = siblings.slice(0, keepCount);
	const folded = siblings.slice(keepCount);
	out.push(...keep);
	const latestSeenMs = folded.reduce(
		(m, s) => Math.max(m, s.lastSeenMs),
		keep[0]?.lastSeenMs ?? 0,
	);
	const parentId = keep[0]?.parentId;
	const clusterId = `${groupId}${FS_MORE_MARK}cluster`;
	out.push({
		id: clusterId,
		kind: clusterKind,
		label: `+${String(folded.length)} more`,
		...(parentId !== undefined ? { parentId } : {}),
		heat: 0,
		count: folded.length,
		firstSeenMs: latestSeenMs,
		lastSeenMs: latestSeenMs,
	});
	return { id: clusterId, count: folded.length };
}

function splitByRank(nodes: readonly LivingNode[]): {
	rank0: LivingNode[];
	rank1: LivingNode[];
	rank2: LivingNode[];
} {
	const rank0: LivingNode[] = [];
	const rank1: LivingNode[] = [];
	const rank2: LivingNode[] = [];
	for (const n of nodes) {
		const rank = RANK_OF[n.kind];
		if (rank === 0) rank0.push(n);
		else if (rank === 1) rank1.push(n);
		else rank2.push(n);
	}
	return { rank0, rank1, rank2 };
}

function fsParentGroupKey(node: LivingNode): string | null {
	return node.kind === "fs" && node.parentId ? node.parentId : null;
}

function ruleFamilyGroupKey(node: LivingNode): string | null {
	return node.kind === "rule" ? `rule-family:${ruleFamilyKey(node.label)}` : null;
}

function hashPhase(id: string): number {
	let h = 2166136261;
	for (let i = 0; i < id.length; i++) {
		h ^= id.charCodeAt(i);
		h = Math.imul(h, 16777619);
	}
	return ((h >>> 0) % 6283) / 1000;
}

interface InternalPoint extends LayoutPoint {
	baseX: number;
	baseY: number;
	phase: number;
}

const EASE_HALF_LIFE_MS = 180;
const BREATHE_AMPLITUDE_PX = 2;
const BREATHE_FREQ = 0.6;

export class LivingLayout implements LayoutEngine {
	private w = 0;
	private h = 0;
	private readonly points = new Map<string, InternalPoint>();
	private internalClockMs = 0;

	update(
		nodes: readonly LivingNode[],
		_edges: readonly LivingEdge[],
		w: number,
		h: number,
		labelHalfWidths?: ReadonlyMap<string, number>,
		dtMs?: number,
	): void {
		this.w = w;
		this.h = h;
		const cx = w / 2;
		const cy = h / 2;

		this.dropStalePoints(nodes);

		const { rank0, rank1, rank2: splitRank2 } = splitByRank(nodes);
		let rank2 = splitRank2;
		rank0.sort((a, b) => a.id.localeCompare(b.id));
		rank1.sort((a, b) => a.id.localeCompare(b.id));
		const fsFold = foldSiblingsByGroup(
			rank2,
			RANK2_FS_SIBLING_CLUSTER_THRESHOLD,
			fsParentGroupKey,
			"fs",
		);
		rank2 = fsFold.visible;
		const ruleFold = foldSiblingsByGroup(
			rank2,
			RANK2_RULE_SIBLING_CLUSTER_THRESHOLD,
			ruleFamilyGroupKey,
			"rule",
		);
		rank2 = ruleFold.visible;
		rank2.sort((a, b) => a.id.localeCompare(b.id));
		for (const c of fsFold.clusters) this.syntheticCounts.set(c.id, c.count);
		for (const c of ruleFold.clusters) this.syntheticCounts.set(c.id, c.count);

		let colX0 = CANVAS_MARGIN + rankHalfWidth(rank0, labelHalfWidths);
		let colX2 = w - CANVAS_MARGIN - rankHalfWidth(rank2, labelHalfWidths);
		if (colX2 <= colX0) {
			colX0 = CANVAS_MARGIN;
			colX2 = Math.max(CANVAS_MARGIN, w - CANVAS_MARGIN);
		}
		const colX1 = (colX0 + colX2) / 2;
		const yTop = CANVAS_MARGIN;
		const yBottom = Math.max(CANVAS_MARGIN, h - CANVAS_MARGIN);

		const rank2LabelsLikelyVisible = nodes.length <= LABEL_ALWAYS_ON_NODE_THRESHOLD;

		this.layoutRank(rank0, colX0, yTop, yBottom, cx, cy, "agent", false);
		this.layoutRank(rank1, colX1, yTop, yBottom, cx, cy, "tool", false);
		this.layoutRank(rank2, colX2, yTop, yBottom, cx, cy, "targets", rank2LabelsLikelyVisible);

		if (dtMs !== undefined) {
			this.internalClockMs += Math.max(0, dtMs);
			this.step(dtMs, this.internalClockMs / 1000);
		}
	}

	private dropStalePoints(nodes: readonly LivingNode[]): void {
		const liveIds = new Set<string>();
		for (const n of nodes) liveIds.add(n.id);
		for (const id of [...this.points.keys()]) {
			if (!liveIds.has(id)) {
				this.points.delete(id);
				this.syntheticCounts.delete(id);
			}
		}
	}

	step(dtMs: number, breathePhase: number): void {
		const dt = Math.max(0, dtMs);
		const decay = Math.pow(0.5, dt / EASE_HALF_LIFE_MS);
		const alpha = 1 - decay;
		const cx = this.w / 2;
		const cy = this.h / 2;
		const clampW = Math.max(0, this.w);
		const clampH = Math.max(0, this.h);

		for (const p of this.points.values()) {
			p.baseX += (p.tx - p.baseX) * alpha;
			p.baseY += (p.ty - p.baseY) * alpha;

			const dx = p.tx - cx;
			const dy = p.ty - cy;
			const dist = Math.hypot(dx, dy);
			let bx = 0;
			let by = 0;
			if (dist > 1e-6) {
				const breathe = Math.sin(breathePhase * BREATHE_FREQ + p.phase) * BREATHE_AMPLITUDE_PX;
				bx = (dx / dist) * breathe;
				by = (dy / dist) * breathe;
			}
			p.x = clamp(p.baseX + bx, 4, Math.max(4, clampW - 4));
			p.y = clamp(p.baseY + by, 4, Math.max(4, clampH - 4));
		}
	}

	get(id: string): LayoutPoint | undefined {
		return this.points.get(id);
	}

	private syntheticCounts = new Map<string, number>();

	syntheticCount(id: string): number | undefined {
		return this.syntheticCounts.get(id);
	}

	forEach(cb: (id: string, point: LayoutPoint) => void): void {
		for (const [id, p] of this.points) cb(id, p);
	}

	reset(): void {
		this.points.clear();
		this.syntheticCounts.clear();
		this.internalClockMs = 0;
		this.w = 0;
		this.h = 0;
	}

	private setTarget(
		node: LivingNode,
		tx: number,
		ty: number,
		cx: number,
		cy: number,
	): void {
		const r = nodeRadius(node);
		let p = this.points.get(node.id);
		if (!p) {
			const parent = node.parentId ? this.points.get(node.parentId) : undefined;
			const startX = parent ? parent.x : cx;
			const startY = parent ? parent.y : cy;
			p = {
				x: startX,
				y: startY,
				baseX: startX,
				baseY: startY,
				tx,
				ty,
				r,
				phase: hashPhase(node.id),
			};
			this.points.set(node.id, p);
			return;
		}
		p.tx = tx;
		p.ty = ty;
		p.r = r;
	}

	private setSyntheticTarget(
		id: string,
		r: number,
		tx: number,
		ty: number,
		parentId: string | undefined,
		cx: number,
		cy: number,
		count: number,
	): void {
		this.syntheticCounts.set(id, count);
		let p = this.points.get(id);
		if (!p) {
			const parent = parentId ? this.points.get(parentId) : undefined;
			const startX = parent ? parent.x : cx;
			const startY = parent ? parent.y : cy;
			p = {
				x: startX,
				y: startY,
				baseX: startX,
				baseY: startY,
				tx,
				ty,
				r,
				phase: hashPhase(id),
			};
			this.points.set(id, p);
			return;
		}
		p.tx = tx;
		p.ty = ty;
		p.r = r;
	}

	private layoutRank(
		rankNodes: readonly LivingNode[],
		colX: number,
		yTop: number,
		yBottom: number,
		cx: number,
		cy: number,
		rankKey: string,
		labelsLikelyVisible: boolean,
	): void {
		const total = rankNodes.length;
		if (total === 0) return;
		const usableH = Math.max(1e-6, yBottom - yTop);

		let maxR = 4;
		for (const n of rankNodes) {
			const r = drawnVerticalHalfExtent(n, labelsLikelyVisible);
			if (r > maxR) maxR = r;
		}
		const minGap = 2 * maxR * RANK_GAP_SAFETY;
		const geomCapacity = minGap > 1e-6 ? Math.max(1, Math.floor(usableH / minGap)) : total;
		const capacity = Math.min(geomCapacity, RANK_VISIBLE_CAP);

		let visible: readonly LivingNode[] = rankNodes;
		let collapsedCount = 0;
		if (total > capacity) {
			const visibleCount = Math.max(1, capacity - 1);
			visible = rankNodes.slice(0, visibleCount);
			collapsedCount = total - visibleCount;
		}

		const slotCount = visible.length + (collapsedCount > 0 ? 1 : 0);
		visible.forEach((node, i) => {
			const y = yTop + ((i + 0.5) / slotCount) * usableH;
			this.setTarget(node, colX, y, cx, cy);
		});

		if (collapsedCount > 0) {
			const y = yTop + ((visible.length + 0.5) / slotCount) * usableH;
			const id = `${rankKey}::fs-more::0`;
			const r = radiusFromKindCount("fs", collapsedCount);
			this.setSyntheticTarget(id, r, colX, y, undefined, cx, cy, collapsedCount);
		}
	}
}

function clamp(v: number, min: number, max: number): number {
	if (max < min) return min;
	if (v < min) return min;
	if (v > max) return max;
	return v;
}
