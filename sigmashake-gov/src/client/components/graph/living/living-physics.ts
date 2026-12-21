import type { Decision } from "../../../core/types";
import { makeRng } from "../effects";
import type {
	LivingEdge,
	LivingEdgeKind,
	LivingNode,
	LivingNodeKind,
	LivingTreeRole,
} from "./living-graph-model";
import { nodeRadius } from "./living-layout";
import type { EnginePoint, LayoutEngine } from "./living-layout-engine";

export interface PhysicsPoint extends EnginePoint {
	readonly vitality: number;
	readonly age: number;
	readonly fade: number;
	readonly dormant: boolean;
}

export interface ActorBeam {
	readonly from: string;
	readonly to: string;
	readonly decision: Decision;
	readonly startedAt: number;
	readonly chargeMs: number;
	readonly lifeMs: number;
}

export type ActorPhase = "seek" | "orbit" | "home";

export interface ActorSnapshot extends PhysicsPoint {
	readonly targetId?: string;
	readonly phase: ActorPhase;
	readonly beam?: ActorBeam;
	readonly anchorId?: string;
	readonly standoffAngle: number;
	readonly standoffRadius: number;
	readonly goalX: number;
	readonly goalY: number;
	readonly orbitAngle: number;
	readonly ringRadius: number;
}

export interface LivingPhysicsOpts {
	seed?: number;
	maxNodes?: number;
	idleStartMs?: number;
	fadeMs?: number;
	dropFadeMs?: number;
	idleTimeoutMs?: number;
	beamLifeMs?: number;
	settleGate?: boolean;
}

const DEFAULT_SEED = 0xa53f9c21;
const DEFAULT_MAX_NODES = 6_000;
const DEFAULT_IDLE_START_MS = 5_000;
const DEFAULT_FADE_MS = 8_000;
const DEFAULT_DROP_FADE_MS = 1_600;
const DEFAULT_IDLE_TIMEOUT_MS = 6_000;
const DEFAULT_BEAM_LIFE_MS = 1_400;

export const IDLE_VITALITY_FLOOR = 0.35;

export const DORMANT_VITALITY_FLOOR = 0.15;

const DEFAULT_DT_MS = 16;
const MAX_DT_MS = 50;

const PRUNE_SAFETY = 1 - 1e-9;

const SETTLE_SPEED_EPS = 0.2;
const SETTLE_GAIN_EPS = 8e-6;
const SETTLE_FRAMES = 12;
const HOLD_AFTER_MS = 12_000;

export const REF_MIN_DIM = 600;
const SCALE_MIN = 0.15;
const SCALE_MAX = 4;

const TARGET_FILL = 0.76;
const SPREAD_RATE = 1.8;
const SPREAD_STEP_MAX = 0.5;
const SPREAD_GAIN_MIN = 0.18;
const SPREAD_GAIN_MAX = 3.5;

const SPREAD_HOLD_AFTER_MS = 10_000;
const SPREAD_FILL_TAU_MS = 3000;
const SPREAD_DEADBAND = 0.05;
const SPREAD_HOLD_RATE = 0.12;

const MIN_PAIR_DIST = 0.5;

const STRUCTURAL_EDGE_KIND: LivingEdgeKind = "contains";

const DISC_GAP_BASE = 3;
const DISC_GAP_MIN = 1.5;
const DISC_GAP_MAX = 10;

const SATELLITE_GAP_BASE = 13;
const SATELLITE_GAP_MIN = 6;
const SATELLITE_GAP_MAX = 40;
const CLUSTER_LABEL_PAD_BASE = 7;
const RING_SOLVE_STEPS = 48;
const RING_SOLVE_GROWTH = 1.25;
const PACK_GAIN_MIN = 0.42;

const ANCHOR_K = 14;
const CLUSTER_REPEL_K = 26;
const CLUSTER_REPEL_GAP_BASE = 10;

const GOLDEN_ANGLE = Math.PI * (3 - Math.sqrt(5));
const HOST_RING_FRAC = 0.32;
const HOST_RING_GAIN_MIN = 0.55;
const HOST_RING_GAIN_MAX = 1.5;
const HOST_RING_SLOTS = 8;
const HOST_RING_STEP_FRAC = 0.62;
const HOST_RING_ASPECT_MAX = 1.9;
const HOST_EASE_HALF_LIFE_MS = 380;
const HOST_ANCHOR_MARGIN = 28;
const HOST_ANCHOR_MIN_FRAC = 0.13;

const BOUNDARY_MARGIN = 24;
const BOUNDARY_K = 1.5;

const DAMPING_HALF_LIFE_MS = 90;
const MAX_SPEED_TREE = 340;

const ACTOR_RING_MARGIN_BASE = 54;
const ACTOR_RING_MIN_BASE = 90;

export const ACTOR_STANDOFF_CLEARANCE_BASE = 30;
const ACTOR_REST_EXTRA_BASE = 34;
const ACTOR_FAN_ARC_BASE = 26;
const ACTOR_RADIAL_JITTER_BASE = 9;
const ACTOR_ARRIVE_TOL_BASE = 8;
const ACTOR_SEEK_K = 12;
const ACTOR_DAMPING_HALF_LIFE_MS = 110;
const ACTOR_MAX_SPEED_BASE = 620;
const ACTOR_RING_ASPECT_MAX = 1.9;
const ACTOR_IDLE_ANGULAR_SPEED = 0.22;
const ACTOR_FIRE_MAX_WAIT_MS = 500;
const BEAM_CHARGE_MS = 150;
const ACTOR_RING_RESERVE_FRAC = 0.12;

const ALWAYS_DIRECTORY_KINDS: ReadonlySet<LivingNodeKind> = new Set([
	"host",
	"tool",
]);

function isDirectoryRole(tree: LivingTreeRole | undefined): boolean {
	return tree === "repo" || tree === "dir";
}

function isRootKind(kind: LivingNodeKind, tree: LivingTreeRole | undefined): boolean {
	return kind === "host" || tree === "repo";
}

const SPAWN_JITTER_PX = 6;

const TAU = Math.PI * 2;

function hashUnit(seed: string): number {
	let h = 2166136261;
	for (let i = 0; i < seed.length; i++) {
		h ^= seed.charCodeAt(i);
		h = Math.imul(h, 16777619);
	}
	return (h >>> 0) / 4294967296;
}

function clamp(v: number, min: number, max: number): number {
	if (max < min) return min;
	if (v < min) return min;
	if (v > max) return max;
	return v;
}

function finiteOr(v: number, fallback: number): number {
	return Number.isFinite(v) ? v : fallback;
}

export function viewportSpaceScale(w: number, h: number): number {
	const minDim = Math.min(
		Math.max(1, finiteOr(w, 1)),
		Math.max(1, finiteOr(h, 1)),
	);
	return clamp(minDim / REF_MIN_DIM, SCALE_MIN, SCALE_MAX);
}

export interface TreeBounds {
	minX: number;
	minY: number;
	maxX: number;
	maxY: number;
	count: number;
}

export interface DiscGeometry {
	inner: number;
	step: number;
	leafR: number;
}

export function discGeometry(
	parentR: number,
	leafR: number,
	gap: number,
): DiscGeometry {
	const out: DiscGeometry = { inner: 0, step: 0, leafR: 0 };
	fillDiscGeometry(out, parentR, leafR, gap);
	return out;
}

function fillDiscGeometry(
	out: DiscGeometry,
	parentR: number,
	leafR: number,
	gap: number,
): void {
	const lr = Math.max(0.5, finiteOr(leafR, 1));
	const g = Math.max(0, finiteOr(gap, 0));
	const step = 2 * lr + g;
	out.inner = Math.max(step, Math.max(0, finiteOr(parentR, 0)) + lr + g);
	out.step = step;
	out.leafR = lr;
}

export function discRingCount(count: number): number {
	const n = Math.floor(finiteOr(count, 0));
	if (n <= 0) return 0;
	let k = 1;
	while (3 * k * (k + 1) < n) k++;
	return k;
}

export function discRadius(count: number, g: DiscGeometry): number {
	const rings = discRingCount(count);
	if (rings === 0) return 0;
	return g.inner + (rings - 1) * g.step + g.leafR;
}

export function discOffset(
	index: number,
	g: DiscGeometry,
): { dx: number; dy: number } {
	const out = { dx: 0, dy: 0 };
	discOffsetInto(out, index, g.inner, g.step);
	return out;
}

function discOffsetInto(
	out: { dx: number; dy: number },
	index: number,
	inner: number,
	step: number,
): void {
	const slot = discSlotInto(discSlotScratch, index);
	const radius = inner + slot.ring * step;
	out.dx = slot.cos * radius;
	out.dy = slot.sin * radius;
}

interface DiscSlot {
	cos: number;
	sin: number;
	ring: number;
}

const discSlotScratch: DiscSlot = { cos: 0, sin: 0, ring: 0 };

function discSlotInto(out: DiscSlot, index: number): DiscSlot {
	const i = Math.max(0, Math.floor(finiteOr(index, 0)));
	let k = 1;
	while (3 * k * (k + 1) <= i) k++;
	const before = 3 * k * (k - 1);
	const slots = 6 * k;
	const slot = i - before;
	const phase = k % 2 === 0 ? Math.PI / slots : 0;
	const theta = (slot / slots) * TAU + phase;
	out.cos = Math.cos(theta);
	out.sin = Math.sin(theta);
	out.ring = k - 1;
	return out;
}

export function satelliteRingRadius(
	radii: readonly number[],
	gap: number,
	minRadius: number,
): number {
	lastRingSum = Number.NaN;
	if (radii.length === 0) return Math.max(0, finiteOr(minRadius, 0));
	const g = Math.max(0, finiteOr(gap, 0));
	let maxR = 0;
	for (const r of radii) maxR = Math.max(maxR, Math.max(0, finiteOr(r, 0)));
	let radius = Math.max(
		Math.max(0, finiteOr(minRadius, 0)),
		maxR + g,
		1e-3,
	);
	if (radii.length === 1) return radius;
	fillPadded(radii, g);
	for (let i = 0; i < RING_SOLVE_STEPS; i++) {
		const sum = paddedAngularSum(radii.length, radius);
		if (sum <= TAU) {
			lastRingSum = sum;
			break;
		}
		radius *= RING_SOLVE_GROWTH;
	}
	return radius;
}

let lastRingSum = Number.NaN;

export function satelliteAngularSum(
	radii: readonly number[],
	gap: number,
	ringRadius: number,
): number {
	fillPadded(radii, gap);
	return paddedAngularSum(radii.length, ringRadius);
}

let paddedScratch = new Float64Array(64);

function fillPadded(radii: readonly number[], gap: number): void {
	const n = radii.length;
	if (paddedScratch.length < n) {
		paddedScratch = new Float64Array(Math.max(n, paddedScratch.length * 2));
	}
	const halfGap = Math.max(0, finiteOr(gap, 0)) / 2;
	let i = 0;
	for (const r of radii) {
		paddedScratch[i++] = Math.max(0, finiteOr(r, 0)) + halfGap;
	}
}

function paddedAngularSum(n: number, ringRadius: number): number {
	const R = Math.max(1e-6, finiteOr(ringRadius, 1e-6));
	let sum = 0;
	for (let i = 0; i < n; i++) {
		sum += 2 * Math.asin(Math.min(0.999999, (paddedScratch[i] ?? 0) / R));
	}
	return sum;
}

interface BaseState {
	id: string;
	kind: LivingNodeKind;
	x: number;
	y: number;
	vx: number;
	vy: number;
	fx: number;
	fy: number;
	r: number;
	age: number;
	vitality: number;
	fade: number;
	dropMs: number;
	dropping: boolean;
	idleMs: number;
	lastTouchMsSeen: number;
	seen: number;
	gone: boolean;
	agedStamp: number;
	radiusCount: number;
	radiusValue: number;
	slot: number;
	spawnSeq: number;
	host: string | undefined;
	tree?: LivingTreeRole | undefined;
	dormant: boolean;
	groupKey?: string | undefined;
	lastDecision: Decision | undefined;
}

interface TreeState extends BaseState {
	anchorDx: number;
	anchorDy: number;
	parentId?: string | undefined;
	modelParentId?: string | undefined;
	simulated: boolean;
	parentState: TreeState | undefined;
	leafList: TreeState[] | undefined;
	kidList: TreeState[] | undefined;
	parentRaw: TreeState | undefined;
	childEpoch: number;
	alwaysDir: boolean;
	discIndex: number;
	discR: number;
	ringR: number;
	clusterR: number;
	slotAngle: number;
	slotWidth: number;
	fanHalf: number;
	discInner: number;
	discStep: number;
	offIndex: number;
	offCos: number;
	offSin: number;
	offRing: number;
	fireKey: string;
	fireKeyTouch: number;
}

interface MutableBeam {
	from: string;
	to: string;
	decision: Decision;
	startedAt: number;
	expiresAtClock: number;
}

interface ActorState extends BaseState {
	kind: "agent";
	targetId?: string | undefined;
	phase: ActorPhase;
	orbitAngle: number;
	ringRadius: number;
	goalX: number;
	goalY: number;
	anchorId?: string | undefined;
	standoffAngle: number;
	standoffRadius: number;
	restAnchorId?: string | undefined;
	restAngle: number;
	pendingKey?: string | undefined;
	pendingWaitMs: number;
	beam?: MutableBeam | undefined;
	lastFiredKey?: string;
	fanHash: number;
	standoffUnit: number;
}

interface ActorSite {
	x: number;
	y: number;
	angle: number;
	radius: number;
	anchorId?: string | undefined;
}

interface EdgeIndex {
	latestCallByAgent: Map<string, string>;
	latestTargetByTool: Map<string, string>;
	containsParentOf: Map<string, string>;
	spawnParentOf: Map<string, string>;
}

function sameMap(a: ReadonlyMap<string, string>, b: ReadonlyMap<string, string>): boolean {
	if (a.size !== b.size) return false;
	for (const [k, v] of a) {
		if (b.get(k) !== v) return false;
	}
	return true;
}

const EDGE_PATCH_MAX = 24;

function isTargetEdgeKind(kind: LivingEdge["kind"]): boolean {
	return kind === "touch" || kind === "reach" || kind === "governs";
}

class EdgeIndexCache {
	structureVersion = 0;
	private snapEdges: LivingEdge[] = [];
	private snapTs: number[] = [];
	private valid = false;
	private readonly callBest = new Map<string, number>();
	private readonly targetBest = new Map<string, number>();
	private readonly spawnBest = new Map<string, number>();
	private readonly containsBest = new Map<string, number>();
	private readonly changed: number[] = [];
	private spareContains = new Map<string, string>();
	private readonly index: EdgeIndex = {
		latestCallByAgent: new Map<string, string>(),
		latestTargetByTool: new Map<string, string>(),
		containsParentOf: new Map<string, string>(),
		spawnParentOf: new Map<string, string>(),
	};

	invalidate(): void {
		this.valid = false;
	}

	get(edges: readonly LivingEdge[]): EdgeIndex {
		if (!this.valid) {
			this.rebuild(edges);
			return this.index;
		}
		const n = edges.length;
		const old = this.snapEdges.length;
		if (n < old || !this.scanChanged(edges, old)) {
			this.rebuild(edges);
			return this.index;
		}
		const changed = this.changed;
		if (changed.length === 0 && n === old) return this.index;
		if (n - old + changed.length > EDGE_PATCH_MAX || !this.patch(edges, n, old)) {
			this.rebuild(edges);
		}
		return this.index;
	}

	private scanChanged(edges: readonly LivingEdge[], old: number): boolean {
		const snap = this.snapEdges;
		const ts = this.snapTs;
		const changed = this.changed;
		changed.length = 0;
		for (let i = 0; i < old; i++) {
			const e = edges[i];
			if (e !== snap[i] || e === undefined) return false;
			if (e.lastSeenMs !== ts[i]) {
				if (changed.length >= EDGE_PATCH_MAX) return false;
				changed.push(i);
			}
		}
		return true;
	}

	private patch(edges: readonly LivingEdge[], n: number, old: number): boolean {
		const changed = this.changed;
		for (let k = 0; k < changed.length; k++) {
			const i = changed[k];
			if (i === undefined) return false;
			const e = edges[i];
			if (e === undefined || !this.patchOne(e, i, true)) return false;
			this.snapTs[i] = e.lastSeenMs;
		}
		for (let i = old; i < n; i++) {
			const e = edges[i];
			if (e === undefined) return false;
			this.snapEdges[i] = e;
			this.snapTs[i] = e.lastSeenMs;
			if (!this.patchOne(e, i, false)) return false;
		}
		return true;
	}

	private patchOne(e: LivingEdge, i: number, existing: boolean): boolean {
		const ts = e.lastSeenMs;
		if (!Number.isFinite(ts)) return false;
		const idx = this.index;
		const old = existing ? (this.snapTs[i] ?? ts) : ts;
		if (e.kind === "call") {
			return this.patchKey(this.callBest, e.from, i, ts, old, existing, () =>
				idx.latestCallByAgent.set(e.from, e.to),
			);
		}
		if (isTargetEdgeKind(e.kind)) {
			if (
				!this.patchKey(this.targetBest, e.from, i, ts, old, existing, () =>
					idx.latestTargetByTool.set(e.from, e.to),
				)
			) {
				return false;
			}
		}
		if (e.kind === STRUCTURAL_EDGE_KIND && !this.patchContains(e, i, old, existing)) {
			return false;
		}
		return this.patchKey(this.spawnBest, e.to, i, ts, old, existing, () =>
			idx.spawnParentOf.set(e.to, e.from),
		);
	}

	private patchContains(
		e: LivingEdge,
		i: number,
		old: number,
		existing: boolean,
	): boolean {
		const idx = this.index;
		return this.patchKey(
			this.containsBest,
			e.to,
			i,
			e.lastSeenMs,
			old,
			existing,
			() => {
				if (idx.containsParentOf.get(e.to) !== e.from) {
					idx.containsParentOf.set(e.to, e.from);
					this.structureVersion++;
				}
			},
		);
	}

	private patchKey(
		best: Map<string, number>,
		key: string,
		i: number,
		ts: number,
		oldTs: number,
		existing: boolean,
		apply: () => void,
	): boolean {
		const winner = best.get(key);
		if (winner === undefined) {
			best.set(key, i);
			apply();
			return true;
		}
		if (winner === i) {
			if (existing && ts < oldTs) return false;
			apply();
			return true;
		}
		const winnerTs = this.snapTs[winner] ?? -Infinity;
		if (ts > winnerTs || (ts === winnerTs && i > winner)) {
			best.set(key, i);
			apply();
		}
		return true;
	}

	private wins(best: Map<string, number>, key: string, lastSeenMs: number): boolean {
		const b = best.get(key);
		return b === undefined || lastSeenMs >= (this.snapTs[b] ?? -Infinity);
	}

	private indexEdge(
		e: LivingEdge,
		i: number,
		contains: Map<string, string>,
	): void {
		const idx = this.index;
		if (e.kind === "call") {
			if (this.wins(this.callBest, e.from, e.lastSeenMs)) {
				this.callBest.set(e.from, i);
				idx.latestCallByAgent.set(e.from, e.to);
			}
			return;
		}
		if (isTargetEdgeKind(e.kind) && this.wins(this.targetBest, e.from, e.lastSeenMs)) {
			this.targetBest.set(e.from, i);
			idx.latestTargetByTool.set(e.from, e.to);
		}
		if (
			e.kind === STRUCTURAL_EDGE_KIND &&
			this.wins(this.containsBest, e.to, e.lastSeenMs)
		) {
			this.containsBest.set(e.to, i);
			contains.set(e.to, e.from);
		}
		if (this.wins(this.spawnBest, e.to, e.lastSeenMs)) {
			this.spawnBest.set(e.to, i);
			idx.spawnParentOf.set(e.to, e.from);
		}
	}

	private rebuild(edges: readonly LivingEdge[]): void {
		const idx = this.index;
		const ts = this.snapTs;
		this.callBest.clear();
		this.targetBest.clear();
		this.containsBest.clear();
		this.spawnBest.clear();
		idx.latestCallByAgent.clear();
		idx.latestTargetByTool.clear();
		idx.spawnParentOf.clear();
		const contains = this.spareContains;
		contains.clear();
		const n = edges.length;
		this.snapEdges.length = n;
		ts.length = n;

		for (let i = 0; i < n; i++) {
			const e = edges[i];
			if (e === undefined) continue;
			this.snapEdges[i] = e;
			ts[i] = e.lastSeenMs;
			this.indexEdge(e, i, contains);
		}
		this.valid = true;
		if (!sameMap(contains, idx.containsParentOf)) {
			this.spareContains = idx.containsParentOf;
			idx.containsParentOf = contains;
			this.structureVersion++;
		}
	}
}

function evictionScore(n: BaseState): number {
	return n.idleMs + (n.dropping ? 1e12 : 0);
}

function isDirectoryNode(n: TreeState, epoch: number): boolean {
	return (
		n.alwaysDir ||
		isDirectoryRole(n.tree) ||
		n.childEpoch === epoch ||
		n.parentId === undefined
	);
}

function at(arr: ArrayLike<number>, i: number): number {
	return arr[i] ?? 0;
}

function mergeRuns(
	src: Int32Array,
	dst: Int32Array,
	left: ArrayLike<number>,
	lo: number,
	mid: number,
	hi: number,
): void {
	let a = lo;
	let b = mid;
	let o = lo;
	while (a < mid && b < hi) {
		const ia = at(src, a);
		const ib = at(src, b);
		if (at(left, ia) <= at(left, ib)) {
			dst[o++] = ia;
			a++;
		} else {
			dst[o++] = ib;
			b++;
		}
	}
	while (a < mid) dst[o++] = at(src, a++);
	while (b < hi) dst[o++] = at(src, b++);
}

const REPEL_ACC = { fx: 0, fy: 0 };

function fixBaseState(n: BaseState, cx: number, cy: number): void {
	if (!Number.isFinite(n.x) || !Number.isFinite(n.y)) {
		n.x = cx;
		n.y = cy;
	}
	if (!Number.isFinite(n.vx) || !Number.isFinite(n.vy)) {
		n.vx = 0;
		n.vy = 0;
	}
	if (!Number.isFinite(n.r) || n.r <= 0) n.r = 1;
	if (!Number.isFinite(n.vitality)) {
		n.vitality = n.dormant ? DORMANT_VITALITY_FLOOR : IDLE_VITALITY_FLOOR;
	}
	if (!Number.isFinite(n.fade)) n.fade = 1;
}

function fixActorSteering(a: ActorState): void {
	if (!Number.isFinite(a.goalX) || !Number.isFinite(a.goalY)) {
		a.goalX = a.x;
		a.goalY = a.y;
	}
	if (!Number.isFinite(a.standoffAngle)) a.standoffAngle = 0;
	if (!Number.isFinite(a.standoffRadius) || a.standoffRadius < 0) {
		a.standoffRadius = a.r;
	}
	if (!Number.isFinite(a.restAngle)) a.restAngle = 0;
	if (!Number.isFinite(a.orbitAngle)) a.orbitAngle = 0;
	if (!Number.isFinite(a.ringRadius) || a.ringRadius < 0) a.ringRadius = 0;
}

interface ActorStep {
	dt: number;
	dtMs: number;
	damp: number;
	maxSpeed: number;
	clearance: number;
	gain: number;
	arriveTol: number;
}

function actorPhaseOf(
	target: TreeState | undefined,
	arrived: boolean,
): ActorState["phase"] {
	if (!target) return "home";
	return arrived ? "orbit" : "seek";
}

export class LivingPhysics implements LayoutEngine {
	private readonly rng: () => number;
	private readonly maxNodes: number;
	private readonly idleStartMs: number;
	private readonly fadeMs: number;
	private readonly dropFadeMs: number;
	private readonly idleTimeoutMs: number;
	private readonly beamLifeMs: number;

	private readonly tree = new Map<string, TreeState>();
	private readonly actors = new Map<string, ActorState>();
	private readonly rootSlots = new Map<string, number>();
	private readonly rootDeltas = new Map<string, { dx: number; dy: number }>();
	private readonly activeLists: TreeState[][] = [];
	private classifyEpoch = 0;
	private simulated: TreeState[] = [];
	private readonly roots: TreeState[] = [];
	private readonly draggers: TreeState[] = [];

	private readonly edgeCache = new EdgeIndexCache();
	private frameStamp = 0;
	private reportedCount = 0;
	private readonly listPool: TreeState[][] = [];
	private repX = new Float64Array(0);
	private repY = new Float64Array(0);
	private repR = new Float64Array(0);
	private repLeft = new Float64Array(0);
	private repRoot = new Uint8Array(0);
	private sweepOrder = new Int32Array(0);
	private sweepAux = new Int32Array(0);
	private sweepX = new Float64Array(0);
	private sweepY = new Float64Array(0);
	private sweepR = new Float64Array(0);
	private sweepLeft = new Float64Array(0);
	private sweepFx = new Float64Array(0);
	private sweepFy = new Float64Array(0);
	private sweepRoot = new Uint8Array(0);
	private readonly sweepNodes: Array<TreeState | undefined> = [];
	private readonly radiiScratch: number[] = [];
	private readonly hostRadiiScratch: number[] = [];
	private readonly geomScratch: DiscGeometry = { inner: 0, step: 0, leafR: 0 };
	private readonly slotScratch: DiscSlot = { cos: 0, sin: 0, ring: 0 };
	private readonly actorOrder: ActorState[] = [];
	private readonly liveTarget = new Map<string, TreeState>();
	private readonly fanIndex = new Map<string, number>();
	private readonly fanCount = new Map<string, number>();

	private readonly settleGate: boolean;
	private layoutDirty = true;
	private structureDirty = true;
	private seenStructureVersion = -1;
	private nodeSlots: Array<BaseState | undefined> = [];
	private lookupCursor = 0;
	private quietFrames = 0;
	private calmMs = 0;
	private held = false;
	private spreadSteady = false;
	private lastFullFrameZeroDt = false;
	private frameMaxSpeed = 0;
	private frameGainDelta = 0;
	private rootSpawnCount = 0;
	private spawnSeqCounter = 0;
	private hostRingBase = 0;
	private hostExtent = 0;
	private measuredScale = Number.NaN;
	private measuredGain = Number.NaN;

	private w = 1;
	private h = 1;
	private clock = 0;
	private spreadGain = 1;
	private spreadFill = Number.NaN;
	private scale = 1;
	private rootCount = 0;
	private hasTreeRoots = false;
	private actorRing = 0;

	constructor(opts: LivingPhysicsOpts = {}) {
		this.rng = makeRng(opts.seed ?? DEFAULT_SEED);
		this.maxNodes = opts.maxNodes ?? DEFAULT_MAX_NODES;
		this.idleStartMs = opts.idleStartMs ?? DEFAULT_IDLE_START_MS;
		this.fadeMs = opts.fadeMs ?? DEFAULT_FADE_MS;
		this.dropFadeMs = Math.max(1, opts.dropFadeMs ?? DEFAULT_DROP_FADE_MS);
		this.idleTimeoutMs = opts.idleTimeoutMs ?? DEFAULT_IDLE_TIMEOUT_MS;
		this.beamLifeMs = opts.beamLifeMs ?? DEFAULT_BEAM_LIFE_MS;
		this.settleGate = opts.settleGate ?? true;
	}

	update(
		nodes: readonly LivingNode[],
		edges: readonly LivingEdge[],
		w: number,
		h: number,
		_labelHalfWidths?: ReadonlyMap<string, number>,
		dtMs?: number,
	): void {
		const rawDt = dtMs ?? DEFAULT_DT_MS;
		const dtMsClamped = clamp(finiteOr(rawDt, DEFAULT_DT_MS), 0, MAX_DT_MS);
		const dt = dtMsClamped / 1000;
		this.clock += Math.max(0, finiteOr(rawDt, DEFAULT_DT_MS));
		const prevW = this.w;
		const prevH = this.h;
		this.w = Math.max(1, finiteOr(w, this.w));
		this.h = Math.max(1, finiteOr(h, this.h));
		if (this.w !== prevW || this.h !== prevH) this.layoutDirty = true;

		this.scale = viewportSpaceScale(this.w, this.h) * this.spreadGain;
		this.countRoots(nodes);

		const index = this.edgeCache.get(edges);
		if (this.edgeCache.structureVersion !== this.seenStructureVersion) {
			this.seenStructureVersion = this.edgeCache.structureVersion;
			this.layoutDirty = true;
			this.structureDirty = true;
		}

		this.frameStamp++;
		this.reportedCount = 0;
		this.syncNodes(nodes, index, dtMsClamped);
		this.markDropped(dtMsClamped);
		this.enforceMaxNodes();

		const wasDirty = this.layoutDirty;
		if (wasDirty) {
			this.quietFrames = 0;
			this.calmMs = 0;
			this.held = false;
		} else {
			this.calmMs += dtMsClamped;
		}
		const atRest = this.isAtRest(wasDirty, dtMsClamped);

		if (!atRest) this.stepTree(wasDirty, dt, dtMsClamped, index);
		this.steerActors(index, dtMsClamped);
		this.sanitize(!atRest);
		if (!atRest) this.finishFullStep(wasDirty, dtMsClamped);
	}

	private countRoots(nodes: readonly LivingNode[]): void {
		let roots = 0;
		let treeRoots = 0;
		for (let i = 0; i < nodes.length; i++) {
			const n = nodes[i];
			if (n === undefined) continue;
			if (!isRootKind(n.kind, n.tree)) continue;
			roots++;
			if (n.tree === "repo") treeRoots++;
		}
		this.rootCount = roots;
		this.hasTreeRoots = treeRoots > 0;
	}

	private isAtRest(wasDirty: boolean, dtMsClamped: number): boolean {
		return (
			this.settleGate &&
			!wasDirty &&
			(this.quietFrames >= SETTLE_FRAMES ||
				this.held ||
				(dtMsClamped === 0 && this.lastFullFrameZeroDt))
		);
	}

	private stepTree(
		wasDirty: boolean,
		dt: number,
		dtMsClamped: number,
		index: EdgeIndex,
	): void {
		if (wasDirty) {
			this.layoutDirty = false;
			if (this.structureDirty) {
				this.structureDirty = false;
				this.classify(index);
			}
		}
		this.measureClusters(
			wasDirty ||
				this.scale !== this.measuredScale ||
				this.spreadGain !== this.measuredGain,
		);

		this.resetForces();
		this.applyAnchorForces();
		this.applyClusterRepulsion();
		this.applyBoundary();
		this.frameMaxSpeed = 0;
		this.integrate(dt);
		this.easeRoots(dtMsClamped);
		this.placeDiscLeaves();
		this.measureActorRing();
	}

	private finishFullStep(wasDirty: boolean, dtMsClamped: number): void {
		this.lastFullFrameZeroDt = dtMsClamped === 0;
		this.frameGainDelta = 0;
		this.adaptSpread(dtMsClamped);
		if (!wasDirty && this.spreadSteady && this.calmMs >= HOLD_AFTER_MS) {
			this.holdTree();
		}
		if (dtMsClamped > 0) {
			const quiet =
				!wasDirty &&
				this.frameMaxSpeed < SETTLE_SPEED_EPS &&
				this.frameGainDelta < SETTLE_GAIN_EPS;
			this.quietFrames = quiet ? this.quietFrames + 1 : 0;
		}
	}

	settled(): boolean {
		return (
			this.settleGate &&
			!this.layoutDirty &&
			(this.quietFrames >= SETTLE_FRAMES || this.held)
		);
	}

	private holdTree(): void {
		if (!this.settleGate) return;
		this.held = true;
		for (const n of this.simulated) {
			n.vx = 0;
			n.vy = 0;
		}
	}

	get(id: string): PhysicsPoint | undefined {
		return this.lookup(id) as PhysicsPoint | undefined;
	}

	private lookup(id: string): TreeState | ActorState | undefined {
		const slots = this.nodeSlots;
		const at = this.lookupCursor;
		let rec = slots[at];
		if (rec !== undefined && rec.id === id && !rec.gone) {
			this.lookupCursor = at + 1;
			return rec as TreeState | ActorState;
		}
		rec = slots[at - 1];
		if (rec !== undefined && rec.id === id && !rec.gone) {
			return rec as TreeState | ActorState;
		}
		rec = this.tree.get(id) ?? this.actors.get(id);
		if (rec === undefined) return undefined;
		this.lookupCursor = rec.slot + 1;
		return rec as TreeState | ActorState;
	}

	forEach(cb: (id: string, point: EnginePoint) => void): void {
		for (const [id, n] of this.tree) cb(id, n);
		for (const [id, n] of this.actors) cb(id, n);
	}

	syntheticCount(_id: string): number | undefined {
		return undefined;
	}

	reset(): void {
		this.tree.clear();
		this.actors.clear();
		this.rootSlots.clear();
		this.activeLists.length = 0;
		this.simulated = [];
		this.roots.length = 0;
		this.draggers.length = 0;
		this.actorOrder.length = 0;
		this.sweepNodes.length = 0;
		this.liveTarget.clear();
		this.listPool.length = 0;
		this.edgeCache.invalidate();
		this.seenStructureVersion = -1;
		this.nodeSlots.length = 0;
		this.lookupCursor = 0;
		this.layoutDirty = true;
		this.structureDirty = true;
		this.quietFrames = 0;
		this.calmMs = 0;
		this.held = false;
		this.spreadSteady = false;
		this.lastFullFrameZeroDt = false;
		this.frameMaxSpeed = 0;
		this.frameGainDelta = 0;
		this.rootSpawnCount = 0;
		this.spawnSeqCounter = 0;
		this.hostRingBase = 0;
		this.hostExtent = 0;
		this.measuredScale = Number.NaN;
		this.measuredGain = Number.NaN;
		this.hasTreeRoots = false;
		this.actorRing = 0;
		this.clock = 0;
		this.w = 1;
		this.h = 1;
		this.spreadGain = 1;
		this.spreadFill = Number.NaN;
		this.scale = 1;
		this.rootCount = 0;
	}

	bounds(): TreeBounds {
		let minX = Infinity;
		let minY = Infinity;
		let maxX = -Infinity;
		let maxY = -Infinity;
		let count = 0;
		for (const n of this.tree.values()) {
			if (n.x < minX) minX = n.x;
			if (n.y < minY) minY = n.y;
			if (n.x > maxX) maxX = n.x;
			if (n.y > maxY) maxY = n.y;
			count++;
		}
		if (count === 0) return { minX: 0, minY: 0, maxX: 0, maxY: 0, count: 0 };
		return { minX, minY, maxX, maxY, count };
	}

	spaceScale(): number {
		return this.scale;
	}

	isDiscLeaf(id: string): boolean {
		const n = this.lookup(id);
		return n !== undefined && n.kind !== "agent" && !(n as TreeState).simulated;
	}

	clusterRadius(id: string): number {
		return this.tree.get(id)?.clusterR ?? 0;
	}

	actor(id: string): ActorSnapshot | undefined {
		const a = this.actors.get(id);
		if (!a) return undefined;
		return {
			x: a.x,
			y: a.y,
			r: a.r,
			vitality: a.vitality,
			age: a.age,
			fade: a.fade,
			dormant: a.dormant,
			...(a.targetId !== undefined ? { targetId: a.targetId } : {}),
			phase: a.phase,
			...(a.beam ? { beam: toBeam(a.beam, this.beamLifeMs) } : {}),
			...(a.anchorId !== undefined ? { anchorId: a.anchorId } : {}),
			standoffAngle: a.standoffAngle,
			standoffRadius: a.standoffRadius,
			goalX: a.goalX,
			goalY: a.goalY,
			orbitAngle: a.orbitAngle,
			ringRadius: a.ringRadius,
		};
	}

	clockMs(): number {
		return this.clock;
	}

	actorRingRadius(): number {
		return this.actorRing;
	}

	actorMaxSpeed(): number {
		return ACTOR_MAX_SPEED_BASE * clamp(this.scale, 0.5, 2);
	}

	size(): number {
		return this.tree.size + this.actors.size;
	}

	private markDropped(dtMs: number): void {
		if (this.reportedCount === this.tree.size + this.actors.size) return;
		const stamp = this.frameStamp;
		for (const n of this.tree.values()) {
			if (n.seen === stamp) continue;
			if (!n.dropping) {
				n.dropping = true;
				n.dropMs = 0;
				this.layoutDirty = true;
				this.structureDirty = true;
			}
			if (n.dropMs >= this.dropFadeMs) {
				n.gone = true;
				this.tree.delete(n.id);
				this.layoutDirty = true;
				this.structureDirty = true;
				continue;
			}
			this.ageState(n, dtMs);
		}
		for (const a of this.actors.values()) {
			if (a.seen === stamp) continue;
			if (!a.dropping) {
				a.dropping = true;
				a.dropMs = 0;
				this.layoutDirty = true;
				this.structureDirty = true;
			}
			if (a.dropMs >= this.dropFadeMs) {
				a.gone = true;
				this.actors.delete(a.id);
				this.layoutDirty = true;
				this.structureDirty = true;
				continue;
			}
			this.ageState(a, dtMs);
		}
	}

	private syncNodes(
		nodes: readonly LivingNode[],
		index: EdgeIndex,
		dtMs: number,
	): void {
		const cx = this.w / 2;
		const cy = this.h / 2;
		const slots = this.nodeSlots;
		for (let i = 0; i < nodes.length; i++) {
			const n = nodes[i];
			if (n === undefined) continue;
			const isAgent = n.kind === "agent";
			const known = this.recordForSlot(i, n, isAgent);
			if (isAgent) {
				if (known) {
					this.touchExisting(known, n);
					this.ageReported(known, dtMs);
					continue;
				}
				this.spawnActor(n, i, dtMs, cx, cy);
				continue;
			}

			const existingTree = known as TreeState | undefined;
			if (existingTree) {
				this.touchExistingTree(existingTree, n, dtMs);
				continue;
			}
			this.spawnTreeNode(n, i, index, dtMs, cx, cy);
		}
		slots.length = nodes.length;
	}

	private recordForSlot(
		i: number,
		n: LivingNode,
		isAgent: boolean,
	): TreeState | ActorState | undefined {
		const slots = this.nodeSlots;
		let known = slots[i];
		if (
			known === undefined ||
			known.gone ||
			known.id !== n.id ||
			(known.kind === "agent") !== isAgent
		) {
			known = isAgent ? this.actors.get(n.id) : this.tree.get(n.id);
			slots[i] = known;
			if (known !== undefined) known.slot = i;
		}
		return known as TreeState | ActorState | undefined;
	}

	private touchExistingTree(
		existingTree: TreeState,
		n: LivingNode,
		dtMs: number,
	): void {
		this.touchExisting(existingTree, n);
		if (existingTree.modelParentId !== n.parentId) {
			existingTree.modelParentId = n.parentId;
			this.layoutDirty = true;
			this.structureDirty = true;
		}
		this.ageReported(existingTree, dtMs);
	}

	private spawnActor(
		n: LivingNode,
		i: number,
		dtMs: number,
		cx: number,
		cy: number,
	): void {
		const restAngle = hashUnit(n.id + "|orbit") * TAU;
		const ring = Math.max(
			this.actorRing,
			ACTOR_RING_MIN_BASE * clamp(this.scale, 0.5, 2),
		);
		const spawnX = cx + Math.cos(restAngle) * ring;
		const spawnY = cy + Math.sin(restAngle) * ring;
		const actorState: ActorState = {
			...this.baseState(n, spawnX, spawnY),
			kind: "agent",
			phase: "home",
			orbitAngle: restAngle,
			ringRadius: ring,
			goalX: spawnX,
			goalY: spawnY,
			standoffAngle: restAngle,
			standoffRadius: ring,
			restAngle,
			pendingWaitMs: 0,
			fanHash: hashUnit(n.id + "|fan"),
			standoffUnit: hashUnit(n.id + "|standoff"),
		};
		this.actors.set(n.id, actorState);
		this.nodeSlots[i] = actorState;
		actorState.slot = i;
		this.ageReported(actorState, dtMs);
		this.layoutDirty = true;
		this.structureDirty = true;
	}

	private spawnTreeNode(
		n: LivingNode,
		i: number,
		index: EdgeIndex,
		dtMs: number,
		cx: number,
		cy: number,
	): void {
		const spawn = this.resolveSpawnAnchor(n, index, cx, cy);
		const jitter = this.spawnJitter();
		const treeState: TreeState = {
			...this.baseState(n, spawn.x + jitter.dx, spawn.y + jitter.dy),
			modelParentId: n.parentId,
			simulated: true,
			parentState: undefined,
			leafList: undefined,
			kidList: undefined,
			parentRaw: undefined,
			anchorDx: 0,
			anchorDy: 0,
			childEpoch: 0,
			alwaysDir: ALWAYS_DIRECTORY_KINDS.has(n.kind),
			discIndex: 0,
			discR: 0,
			ringR: 0,
			clusterR: nodeRadius(n),
			slotAngle: 0,
			slotWidth: 0,
			fanHalf: 0,
			discInner: 0,
			discStep: 0,
			offIndex: -1,
			offCos: 0,
			offSin: 0,
			offRing: 0,
			fireKey: "",
			fireKeyTouch: NaN,
		};
		if (isRootKind(n.kind, n.tree)) {
			const offset = this.rootAnchorOffset(n.id);
			treeState.anchorDx = offset.dx;
			treeState.anchorDy = offset.dy;
			treeState.x = cx + offset.dx;
			treeState.y = cy + offset.dy;
		}
		this.tree.set(n.id, treeState);
		this.nodeSlots[i] = treeState;
		treeState.slot = i;
		this.ageReported(treeState, dtMs);
		this.layoutDirty = true;
		this.structureDirty = true;
	}

	private baseState(n: LivingNode, x: number, y: number): BaseState {
		const radius = nodeRadius(n);
		return {
			id: n.id,
			kind: n.kind,
			x,
			y,
			vx: 0,
			vy: 0,
			fx: 0,
			fy: 0,
			r: radius,
			radiusCount: n.count,
			radiusValue: radius,
			age: 0,
			vitality: 1,
			fade: 1,
			dropMs: 0,
			dropping: false,
			idleMs: 0,
			lastTouchMsSeen: n.lastSeenMs,
			seen: this.frameStamp,
			gone: false,
			agedStamp: 0,
			slot: -1,
			spawnSeq: this.spawnSeqCounter++,
			dormant: n.dormant === true,
			tree: n.tree,
			groupKey: n.project ?? n.host,
			host: n.host,
			lastDecision: n.lastDecision,
		};
	}

	private touchExisting(state: BaseState, n: LivingNode): void {
		state.seen = this.frameStamp;
		const r = this.refreshRadius(state, n);
		const groupKey = n.project ?? n.host;
		if (n.tree !== state.tree || groupKey !== state.groupKey) {
			this.layoutDirty = true;
			this.structureDirty = true;
		} else if (r !== state.r) {
			this.layoutDirty = true;
		}
		state.r = r;
		state.dormant = n.dormant === true;
		state.tree = n.tree;
		state.groupKey = groupKey;
		if (n.host !== undefined) state.host = n.host;
		if (n.lastDecision !== undefined) state.lastDecision = n.lastDecision;
		if (state.dropping) {
			state.dropping = false;
			state.dropMs = 0;
			this.layoutDirty = true;
			this.structureDirty = true;
		}
		if (n.lastSeenMs !== state.lastTouchMsSeen) {
			state.lastTouchMsSeen = n.lastSeenMs;
			state.idleMs = 0;
			state.vitality = 1;
		}
	}

	private refreshRadius(state: BaseState, n: LivingNode): number {
		let r = state.radiusValue;
		if (n.count !== state.radiusCount || n.kind !== state.kind) {
			r = nodeRadius(n);
			state.radiusCount = n.count;
			state.radiusValue = r;
		}
		return r;
	}

	private spawnJitter(): { dx: number; dy: number } {
		const angle = this.rng() * TAU;
		const mag = this.rng() * SPAWN_JITTER_PX * this.scale;
		return { dx: Math.cos(angle) * mag, dy: Math.sin(angle) * mag };
	}

	private rootAnchorOffset(hostId: string): { dx: number; dy: number } {
		let slot = this.rootSlots.get(hostId);
		if (slot === undefined) {
			slot = this.rootSpawnCount++;
			this.rootSlots.set(hostId, slot);
		}
		if (this.rootCount <= 1) return { dx: 0, dy: 0 };

		const ring = Math.floor(slot / HOST_RING_SLOTS);
		const inRing = slot % HOST_RING_SLOTS;
		const remaining = this.rootCount - ring * HOST_RING_SLOTS;
		const slots = Math.max(1, Math.min(HOST_RING_SLOTS, remaining));
		const theta = (inRing / slots) * TAU + ring * GOLDEN_ANGLE;

		const minDim = Math.min(this.w, this.h);
		const ringGain = clamp(
			this.spreadGain,
			HOST_RING_GAIN_MIN,
			HOST_RING_GAIN_MAX,
		);
		const viewportBase = minDim * HOST_RING_FRAC * ringGain;
		const base =
			Math.max(viewportBase, this.hostRingBase) *
			(1 + ring * HOST_RING_STEP_FRAC);
		const rx = base * clamp(this.w / minDim, 1, HOST_RING_ASPECT_MAX);
		const ry = base * clamp(this.h / minDim, 1, HOST_RING_ASPECT_MAX);
		const fan = this.hostExtent;
		const maxDx = Math.max(
			this.w * HOST_ANCHOR_MIN_FRAC,
			this.w / 2 - HOST_ANCHOR_MARGIN - fan,
		);
		const maxDy = Math.max(
			this.h * HOST_ANCHOR_MIN_FRAC,
			this.h / 2 - HOST_ANCHOR_MARGIN - fan,
		);
		return {
			dx: clamp(Math.cos(theta) * rx, -maxDx, maxDx),
			dy: clamp(Math.sin(theta) * ry, -maxDy, maxDy),
		};
	}

	private easeRoots(dtMs: number): void {
		const cx = this.w / 2;
		const cy = this.h / 2;
		const t = 1 - Math.pow(0.5, Math.max(0, dtMs) / HOST_EASE_HALF_LIFE_MS);
		this.rootDeltas.clear();
		const roots = this.roots;
		const dtSec = Math.max(0, dtMs) / 1000;
		for (let i = 0; i < roots.length; i++) {
			const n = roots[i];
			if (n === undefined) continue;
			this.easeOneRoot(n, cx, cy, t, dtSec);
		}
		if (this.rootDeltas.size === 0) return;
		this.dragSubtrees();
	}

	private easeOneRoot(
		n: TreeState,
		cx: number,
		cy: number,
		t: number,
		dtSec: number,
	): void {
		const offset = this.rootAnchorOffset(n.id);
		n.anchorDx = offset.dx;
		n.anchorDy = offset.dy;
		n.vx = 0;
		n.vy = 0;
		const dx = (cx + offset.dx - n.x) * t;
		const dy = (cy + offset.dy - n.y) * t;
		n.x += dx;
		n.y += dy;
		if (dtSec > 0) {
			const speed = Math.hypot(dx, dy) / dtSec;
			if (speed > this.frameMaxSpeed) this.frameMaxSpeed = speed;
		}
		if (n.groupKey !== undefined && (dx !== 0 || dy !== 0)) {
			this.rootDeltas.set(n.groupKey, { dx, dy });
		}
	}

	private dragSubtrees(): void {
		const draggers = this.draggers;
		for (let i = 0; i < draggers.length; i++) {
			const n = draggers[i];
			if (n === undefined || n.groupKey === undefined) continue;
			const d = this.rootDeltas.get(n.groupKey);
			if (!d) continue;
			n.x += d.dx;
			n.y += d.dy;
		}
	}

	private adaptSpread(dtMs: number): void {
		this.spreadSteady = false;
		const b = this.bounds();
		if (b.count < 2) return;
		const fill = Math.max(
			(b.maxX - b.minX) / Math.max(1, this.w),
			(b.maxY - b.minY) / Math.max(1, this.h),
		);
		if (!Number.isFinite(fill)) return;
		const target =
			this.hasTreeRoots && this.actors.size > 0
				? TARGET_FILL - ACTOR_RING_RESERVE_FRAC
				: TARGET_FILL;
		this.filterSpreadFill(fill, dtMs);
		const hold = this.clock >= SPREAD_HOLD_AFTER_MS;
		const error = target - (hold ? this.spreadFill : fill);
		if (hold && Math.abs(error) < SPREAD_DEADBAND) {
			this.spreadSteady = Math.abs(target - fill) < SPREAD_DEADBAND;
			return;
		}
		if (this.gainIsPinned(error)) {
			this.spreadSteady = true;
			return;
		}
		this.stepSpreadGain(error, hold, dtMs);
	}

	private filterSpreadFill(fill: number, dtMs: number): void {
		const alpha = 1 - Math.exp(-Math.max(0, dtMs) / SPREAD_FILL_TAU_MS);
		this.spreadFill = Number.isFinite(this.spreadFill)
			? this.spreadFill + (fill - this.spreadFill) * alpha
			: fill;
	}

	private gainIsPinned(error: number): boolean {
		return (
			(error < 0 && this.spreadGain <= SPREAD_GAIN_MIN) ||
			(error > 0 && this.spreadGain >= SPREAD_GAIN_MAX)
		);
	}

	private stepSpreadGain(error: number, hold: boolean, dtMs: number): void {
		const rate = hold ? SPREAD_RATE * SPREAD_HOLD_RATE : SPREAD_RATE;
		const step = clamp((dtMs / 1000) * rate, 0, SPREAD_STEP_MAX);
		const next = this.spreadGain * (1 + error * step);
		const prev = this.spreadGain;
		this.spreadGain = clamp(
			finiteOr(next, this.spreadGain),
			SPREAD_GAIN_MIN,
			SPREAD_GAIN_MAX,
		);
		this.frameGainDelta = Math.abs(this.spreadGain - prev) / prev;
	}

	private resolveSpawnAnchor(
		n: LivingNode,
		index: EdgeIndex,
		cx: number,
		cy: number,
	): { x: number; y: number } {
		if (n.parentId) {
			const p = this.tree.get(n.parentId);
			if (p) return { x: p.x, y: p.y };
		}
		const containsParentId = index.containsParentOf.get(n.id);
		if (containsParentId) {
			const p = this.tree.get(containsParentId);
			if (p) return { x: p.x, y: p.y };
		}
		const spawnParentId = index.spawnParentOf.get(n.id);
		if (spawnParentId) {
			const p = this.tree.get(spawnParentId);
			if (p) return { x: p.x, y: p.y };
		}
		if (isRootKind(n.kind, n.tree)) {
			const offset = this.rootAnchorOffset(n.id);
			return { x: cx + offset.dx, y: cy + offset.dy };
		}
		return { x: cx, y: cy };
	}

	private ageState(n: BaseState, dtMs: number): void {
		n.age += dtMs;
		n.idleMs += dtMs;
		n.vitality = vitalityFromIdle(
			n.idleMs,
			this.idleStartMs,
			this.fadeMs,
			n.dormant ? DORMANT_VITALITY_FLOOR : IDLE_VITALITY_FLOOR,
		);
		if (n.dropping) {
			n.dropMs += dtMs;
			n.fade = clamp(1 - n.dropMs / this.dropFadeMs, 0, 1);
		} else {
			n.fade = 1;
		}
	}

	private ageReported(n: BaseState, dtMs: number): void {
		if (n.agedStamp === this.frameStamp) return;
		n.agedStamp = this.frameStamp;
		this.reportedCount++;
		this.ageState(n, dtMs);
	}

	private enforceMaxNodes(): void {
		while (this.tree.size + this.actors.size > this.maxNodes) {
			const worst = this.pickWorstRecord();
			if (!worst) break;
			const worstId = worst.id;
			const record = worst.isActor
				? this.actors.get(worstId)
				: this.tree.get(worstId);
			if (record) record.gone = true;
			if (worst.isActor) this.actors.delete(worstId);
			else this.tree.delete(worstId);
			this.layoutDirty = true;
			this.structureDirty = true;
		}
	}

	private pickWorstRecord(): { id: string; isActor: boolean } | null {
		let worstId: string | null = null;
		let worstIsActor = false;
		let worstScore = -Infinity;
		for (const [id, n] of this.tree) {
			const s = evictionScore(n);
			if (s > worstScore) {
				worstScore = s;
				worstId = id;
				worstIsActor = false;
			}
		}
		for (const [id, n] of this.actors) {
			const s = evictionScore(n);
			if (s > worstScore) {
				worstScore = s;
				worstId = id;
				worstIsActor = true;
			}
		}
		return worstId ? { id: worstId, isActor: worstIsActor } : null;
	}

	private classify(index: EdgeIndex): void {
		const epoch = ++this.classifyEpoch;
		const tree = this.tree;
		const sims = this.simulated;
		this.releaseChildLists();
		sims.length = 0;

		this.resolveLiveParents(index, epoch);

		this.roots.length = 0;
		this.draggers.length = 0;
		let unsorted = false;
		let lastSim: TreeState | undefined;
		for (const n of tree.values()) {
			if (!n.dropping) {
				n.simulated = isDirectoryNode(n, epoch);
				if (this.attachToParent(n)) unsorted = true;
				if (n.simulated) {
					if (lastSim !== undefined && bySlotOrder(lastSim, n) > 0) {
						unsorted = true;
					}
					sims.push(n);
					lastSim = n;
				}
			}
			this.collectRootOrDragger(n);
		}
		if (unsorted) this.sortChildLists();
	}

	private releaseChildLists(): void {
		const active = this.activeLists;
		for (let i = 0; i < active.length; i++) {
			const list = active[i];
			if (list === undefined) continue;
			list.length = 0;
			this.listPool.push(list);
		}
		active.length = 0;
	}

	private collectRootOrDragger(n: TreeState): void {
		if (isRootKind(n.kind, n.tree)) this.roots.push(n);
		else if (n.simulated && n.groupKey !== undefined) this.draggers.push(n);
	}

	private resolveLiveParents(index: EdgeIndex, epoch: number): void {
		for (const n of this.tree.values()) {
			n.leafList = undefined;
			n.kidList = undefined;
			if (n.dropping) continue;
			const parentId = n.modelParentId ?? index.containsParentOf.get(n.id);
			const raw = this.resolveParentRecord(n, parentId);
			const liveParent = raw && !raw.dropping ? raw : undefined;
			n.parentId = liveParent ? parentId : undefined;
			n.parentState = liveParent;
			if (liveParent) liveParent.childEpoch = epoch;
		}
	}

	private resolveParentRecord(
		n: TreeState,
		parentId: string | undefined,
	): TreeState | undefined {
		if (!parentId) {
			n.parentRaw = undefined;
			return undefined;
		}
		let raw = n.parentRaw;
		if (raw === undefined || raw.id !== parentId || raw.gone) {
			raw = this.tree.get(parentId);
			n.parentRaw = raw;
		}
		return raw;
	}

	private attachToParent(n: TreeState): boolean {
		const parent = n.parentState;
		if (parent === undefined) return false;
		let list = n.simulated ? parent.kidList : parent.leafList;
		if (list === undefined) {
			list = this.listPool.pop() ?? [];
			this.activeLists.push(list);
			if (n.simulated) parent.kidList = list;
			else parent.leafList = list;
		}
		const last = list[list.length - 1];
		const outOfOrder = last !== undefined && bySlotOrder(last, n) > 0;
		if (!n.simulated) n.discIndex = list.length;
		list.push(n);
		return outOfOrder;
	}

	private sortChildLists(): void {
		const active = this.activeLists;
		for (let i = 0; i < active.length; i++) {
			const list = active[i];
			if (list === undefined) continue;
			list.sort(bySlotOrder);
			for (let k = 0; k < list.length; k++) {
				const leaf = list[k];
				if (leaf !== undefined && !leaf.simulated) leaf.discIndex = k;
			}
		}
		this.simulated.sort(bySlotOrder);
	}

	private measureClusters(full: boolean): void {
		if (!full) {
			this.refanSlots();
			return;
		}
		const discGap = clamp(DISC_GAP_BASE * this.scale, DISC_GAP_MIN, DISC_GAP_MAX);
		const satGap = clamp(
			SATELLITE_GAP_BASE * this.scale,
			SATELLITE_GAP_MIN,
			SATELLITE_GAP_MAX,
		);
		const labelPad = CLUSTER_LABEL_PAD_BASE * clamp(this.scale, 0.5, 2);

		const sims = this.simulated;
		this.resetLeafMetrics(sims);
		this.measureOwnDiscs(sims, discGap, labelPad);
		this.assignSatelliteSlots(sims, satGap);
		this.measureHostRing(satGap);
		this.measuredScale = this.scale;
		this.measuredGain = this.spreadGain;
	}

	private refanSlots(): void {
		const sims = this.simulated;
		for (let s = 0; s < sims.length; s++) {
			const n = sims[s] as TreeState;
			const kids = n.kidList;
			if (!kids || kids.length === 0) continue;
			let theta = this.fanStartAngle(n) - n.fanHalf;
			for (let i = 0; i < kids.length; i++) {
				const kid = kids[i];
				if (!kid) continue;
				kid.slotAngle = theta + kid.slotWidth / 2;
				theta += kid.slotWidth;
			}
		}
	}

	private resetLeafMetrics(sims: readonly TreeState[]): void {
		for (let s = 0; s < sims.length; s++) {
			const list = sims[s]?.leafList;
			if (list === undefined) continue;
			for (let i = 0; i < list.length; i++) {
				const leaf = list[i];
				if (leaf === undefined) continue;
				leaf.discR = 0;
				leaf.ringR = 0;
				leaf.clusterR = leaf.r;
			}
		}
	}

	private measureOwnDiscs(
		sims: readonly TreeState[],
		discGap: number,
		labelPad: number,
	): void {
		const geom = this.geomScratch;
		for (const n of sims) {
			const leaves = n.leafList;
			const leafCount = leaves?.length ?? 0;
			let maxLeafR = 0;
			if (leaves) {
				for (let i = 0; i < leaves.length; i++) {
					const l = leaves[i];
					if (l !== undefined) maxLeafR = Math.max(maxLeafR, l.r);
				}
			}
			fillDiscGeometry(geom, n.r, Math.max(1, maxLeafR), discGap);
			n.discR = discRadius(leafCount, geom);
			n.discInner = geom.inner;
			n.discStep = geom.step;
			n.ringR = 0;
			n.clusterR = Math.max(n.r, n.discR) + labelPad;
		}
	}

	private assignSatelliteSlots(sims: readonly TreeState[], satGap: number): void {
		const radii = this.radiiScratch;
		for (const n of sims) {
			const kids = n.kidList;
			if (!kids || kids.length === 0) continue;
			radii.length = kids.length;
			let maxKidR = 0;
			for (let i = 0; i < kids.length; i++) {
				const r = kids[i]?.clusterR ?? 0;
				radii[i] = r;
				maxKidR = Math.max(maxKidR, r);
			}
			const minRing = Math.max(n.r, n.discR) + satGap + maxKidR;
			n.ringR = satelliteRingRadius(radii, satGap, minRing);
			this.layoutFan(n, kids, radii, satGap);
		}
	}

	private layoutFan(
		n: TreeState,
		kids: readonly TreeState[],
		radii: readonly number[],
		satGap: number,
	): void {
		const total = Number.isNaN(lastRingSum)
			? satelliteAngularSum(radii, satGap, n.ringR)
			: lastRingSum;
		const slack = Math.max(0, TAU - total) / kids.length;
		n.fanHalf = Math.min(TAU, total + slack * kids.length) / 2;
		let theta = this.fanStartAngle(n) - n.fanHalf;
		for (let i = 0; i < kids.length; i++) {
			const kid = kids[i];
			if (!kid) continue;
			const own =
				2 *
				Math.asin(
					Math.min(0.999999, (kid.clusterR + satGap / 2) / Math.max(1e-6, n.ringR)),
				);
			const width = own + slack;
			kid.slotWidth = width;
			kid.slotAngle = theta + width / 2;
			theta += width;
		}
	}

	private measureHostRing(satGap: number): void {
		const hostRadii = this.hostRadiiScratch;
		hostRadii.length = 0;
		for (let i = 0; i < this.roots.length; i++) {
			const n = this.roots[i];
			if (n === undefined || n.dropping) continue;
			let maxKidR = 0;
			const kids = n.kidList;
			if (kids) {
				for (let k = 0; k < kids.length; k++) {
					maxKidR = Math.max(maxKidR, kids[k]?.clusterR ?? 0);
				}
			}
			hostRadii.push(Math.max(n.clusterR, n.ringR + maxKidR));
		}
		let widest = 0;
		for (const r of hostRadii) widest = Math.max(widest, r);
		this.hostExtent = widest;
		this.hostRingBase =
			hostRadii.length >= 2
				? satelliteRingRadius(hostRadii, satGap, 0) *
					clamp(this.spreadGain, PACK_GAIN_MIN, 1)
				: 0;
	}

	private fanStartAngle(n: TreeState): number {
		const parent = n.parentState;
		if (!parent) return hashUnit(n.id) * TAU;
		const dx = n.x - parent.x;
		const dy = n.y - parent.y;
		if (Math.abs(dx) < MIN_PAIR_DIST && Math.abs(dy) < MIN_PAIR_DIST) {
			return hashUnit(n.id) * TAU;
		}
		return Math.atan2(dy, dx);
	}

	private placeDiscLeaves(): void {
		const slot = this.slotScratch;
		const sims = this.simulated;
		for (let s = 0; s < sims.length; s++) {
			const parent = sims[s];
			const leaves = parent?.leafList;
			if (parent === undefined || leaves === undefined) continue;
			const inner = parent.discInner;
			const step = parent.discStep;
			for (let i = 0; i < leaves.length; i++) {
				const leaf = leaves[i];
				if (leaf === undefined) continue;
				if (leaf.offIndex !== leaf.discIndex) {
					discSlotInto(slot, leaf.discIndex);
					leaf.offIndex = leaf.discIndex;
					leaf.offCos = slot.cos;
					leaf.offSin = slot.sin;
					leaf.offRing = slot.ring;
				}
				const radius = inner + leaf.offRing * step;
				leaf.x = parent.x + leaf.offCos * radius;
				leaf.y = parent.y + leaf.offSin * radius;
				leaf.vx = 0;
				leaf.vy = 0;
			}
		}
	}

	private resetForces(): void {
		const sims = this.simulated;
		for (let i = 0; i < sims.length; i++) {
			const n = sims[i];
			if (n === undefined) continue;
			n.fx = 0;
			n.fy = 0;
		}
	}

	private applyAnchorForces(): void {
		for (const n of this.simulated) {
			if (isRootKind(n.kind, n.tree)) continue;
			const parent = n.parentState;
			if (!parent) continue;
			const tx = parent.x + Math.cos(n.slotAngle) * parent.ringR;
			const ty = parent.y + Math.sin(n.slotAngle) * parent.ringR;
			n.fx += (tx - n.x) * ANCHOR_K;
			n.fy += (ty - n.y) * ANCHOR_K;
		}
	}

	private applyClusterRepulsion(): void {
		const sims = this.simulated;
		const m = sims.length;
		if (m < 2) {
			this.sweepNodes.length = 0;
			return;
		}
		const gap = CLUSTER_REPEL_GAP_BASE * clamp(this.scale, 0.5, 2);
		this.ensureRepulsionCapacity(m);
		const sameSet = this.loadRepulsionInputs(sims, m);
		this.orderSweep(sims, m, sameSet);
		this.copyToSweepOrder(m);
		this.sweepPairs(sims, m, gap);

		const order = this.sweepOrder;
		const sf = this.sweepFx;
		const sg = this.sweepFy;
		const sRoot = this.sweepRoot;
		for (let p = 0; p < m; p++) {
			if (sRoot[p] === 1) continue;
			const n = sims[order[p] ?? 0];
			if (n === undefined) continue;
			n.fx += sf[p] ?? 0;
			n.fy += sg[p] ?? 0;
		}
	}

	private ensureRepulsionCapacity(m: number): void {
		if (this.repX.length >= m) return;
		const cap = Math.max(m, this.repX.length * 2);
		this.repX = new Float64Array(cap);
		this.repY = new Float64Array(cap);
		this.repR = new Float64Array(cap);
		this.repLeft = new Float64Array(cap);
		this.repRoot = new Uint8Array(cap);
		this.sweepOrder = new Int32Array(cap);
		this.sweepAux = new Int32Array(cap);
		this.sweepX = new Float64Array(cap);
		this.sweepY = new Float64Array(cap);
		this.sweepR = new Float64Array(cap);
		this.sweepLeft = new Float64Array(cap);
		this.sweepFx = new Float64Array(cap);
		this.sweepFy = new Float64Array(cap);
		this.sweepRoot = new Uint8Array(cap);
		this.sweepNodes.length = 0;
	}

	private loadRepulsionInputs(sims: readonly TreeState[], m: number): boolean {
		const xs = this.repX;
		const ys = this.repY;
		const rs = this.repR;
		const left = this.repLeft;
		const roots = this.repRoot;
		const sweepNodes = this.sweepNodes;
		let sameSet = sweepNodes.length === m;
		for (let i = 0; i < m; i++) {
			const n = sims[i];
			if (n === undefined) continue;
			const r = n.clusterR;
			xs[i] = n.x;
			ys[i] = n.y;
			rs[i] = r;
			left[i] = n.x - r;
			roots[i] = isRootKind(n.kind, n.tree) ? 1 : 0;
			if (sameSet && sweepNodes[i] !== n) sameSet = false;
		}
		return sameSet;
	}

	private orderSweep(sims: readonly TreeState[], m: number, sameSet: boolean): void {
		if (sameSet) {
			this.insertionSortSweep(m);
			return;
		}
		this.sortSweepOrder(m);
		const sweepNodes = this.sweepNodes;
		sweepNodes.length = m;
		for (let i = 0; i < m; i++) sweepNodes[i] = sims[i];
	}

	private insertionSortSweep(m: number): void {
		const left = this.repLeft;
		const order = this.sweepOrder;
		for (let p = 1; p < m; p++) {
			const v = at(order, p);
			const key = at(left, v);
			let q = p - 1;
			while (q >= 0 && at(left, at(order, q)) > key) {
				order[q + 1] = at(order, q);
				q--;
			}
			order[q + 1] = v;
		}
	}

	private copyToSweepOrder(m: number): void {
		const order = this.sweepOrder;
		const xs = this.repX;
		const ys = this.repY;
		const rs = this.repR;
		const left = this.repLeft;
		const roots = this.repRoot;
		const sx = this.sweepX;
		const sy = this.sweepY;
		const sr = this.sweepR;
		const sl = this.sweepLeft;
		const sf = this.sweepFx;
		const sg = this.sweepFy;
		const sRoot = this.sweepRoot;
		for (let p = 0; p < m; p++) {
			const i = order[p] ?? 0;
			sx[p] = xs[i] ?? 0;
			sy[p] = ys[i] ?? 0;
			sr[p] = rs[i] ?? 0;
			sl[p] = left[i] ?? 0;
			sRoot[p] = roots[i] ?? 0;
			sf[p] = 0;
			sg[p] = 0;
		}
	}

	private sweepPairs(sims: readonly TreeState[], m: number, gap: number): void {
		const sx = this.sweepX;
		const sy = this.sweepY;
		const sr = this.sweepR;
		const sf = this.sweepFx;
		const sg = this.sweepFy;
		const sRoot = this.sweepRoot;
		for (let p = 0; p < m - 1; p++) {
			const nx = at(sx, p);
			const ny = at(sy, p);
			const nr = at(sr, p);
			const iRoot = sRoot[p] === 1;
			REPEL_ACC.fx = 0;
			REPEL_ACC.fy = 0;
			this.sweepLater(sims, p, m, nx, ny, nr, iRoot, gap);
			if (!iRoot) {
				sf[p] = at(sf, p) + REPEL_ACC.fx;
				sg[p] = at(sg, p) + REPEL_ACC.fy;
			}
		}
	}

	private sweepLater(
		sims: readonly TreeState[],
		p: number,
		m: number,
		nx: number,
		ny: number,
		nr: number,
		iRoot: boolean,
		gap: number,
	): void {
		const sl = this.sweepLeft;
		const limit = nx + nr + gap;
		for (let q = p + 1; q < m; q++) {
			if (at(sl, q) > limit) break;
			this.repelPair(sims, p, q, nx, ny, nr, iRoot, gap);
		}
	}

	private repelPair(
		sims: readonly TreeState[],
		p: number,
		q: number,
		nx: number,
		ny: number,
		nr: number,
		iRoot: boolean,
		gap: number,
	): void {
		const reach = nr + at(this.sweepR, q) + gap;
		let dy = ny - at(this.sweepY, q);
		if (dy > reach || dy < -reach) return;
		let dx = nx - at(this.sweepX, q);
		const distSq = dx * dx + dy * dy;
		if (distSq > reach * reach) return;
		const jRoot = this.sweepRoot[q] === 1;
		if (iRoot && jRoot) return;
		if (distSq < MIN_PAIR_DIST * MIN_PAIR_DIST) {
			this.repelCoincident(sims, p, q, reach, iRoot, jRoot);
			return;
		}
		const dist = Math.sqrt(distSq);
		const overlap = reach - dist;
		if (overlap <= 0) return;
		const k = (CLUSTER_REPEL_K * overlap) / dist;
		dx *= k;
		dy *= k;
		REPEL_ACC.fx += dx;
		REPEL_ACC.fy += dy;
		if (!jRoot) {
			this.sweepFx[q] = at(this.sweepFx, q) - dx;
			this.sweepFy[q] = at(this.sweepFy, q) - dy;
		}
	}

	private repelCoincident(
		sims: readonly TreeState[],
		p: number,
		q: number,
		reach: number,
		iRoot: boolean,
		jRoot: boolean,
	): void {
		const overlapMin = reach - MIN_PAIR_DIST;
		if (overlapMin <= 0) return;
		const mag = CLUSTER_REPEL_K * overlapMin;
		const idP = sims[at(this.sweepOrder, p)]?.id ?? "";
		const idQ = sims[at(this.sweepOrder, q)]?.id ?? "";
		if (!iRoot) {
			const angle = hashUnit(idP + "|" + idQ + "|repel") * TAU;
			REPEL_ACC.fx += Math.cos(angle) * mag;
			REPEL_ACC.fy += Math.sin(angle) * mag;
		}
		if (!jRoot) {
			const angle = hashUnit(idQ + "|" + idP + "|repel") * TAU;
			this.sweepFx[q] = at(this.sweepFx, q) + Math.cos(angle) * mag;
			this.sweepFy[q] = at(this.sweepFy, q) + Math.sin(angle) * mag;
		}
	}

	private sortSweepOrder(m: number): void {
		const left = this.repLeft;
		let src = this.sweepOrder;
		let dst = this.sweepAux;
		for (let i = 0; i < m; i++) src[i] = i;
		for (let width = 1; width < m; width *= 2) {
			for (let lo = 0; lo < m; lo += 2 * width) {
				const mid = Math.min(lo + width, m);
				const hi = Math.min(lo + 2 * width, m);
				mergeRuns(src, dst, left, lo, mid, hi);
			}
			const swap = src;
			src = dst;
			dst = swap;
		}
		if (src !== this.sweepOrder) this.sweepOrder.set(src.subarray(0, m));
	}

	private applyBoundary(): void {
		const w = this.w;
		const h = this.h;
		const sims = this.simulated;
		for (let i = 0; i < sims.length; i++) {
			const n = sims[i];
			if (n === undefined || isRootKind(n.kind, n.tree)) continue;
			const pad = Math.max(0, n.clusterR - n.r);
			const minX = BOUNDARY_MARGIN + pad;
			const maxX = Math.max(minX, w - BOUNDARY_MARGIN - pad);
			const minY = BOUNDARY_MARGIN + pad;
			const maxY = Math.max(minY, h - BOUNDARY_MARGIN - pad);
			if (n.x < minX) n.fx += (minX - n.x) * BOUNDARY_K;
			else if (n.x > maxX) n.fx += (maxX - n.x) * BOUNDARY_K;
			if (n.y < minY) n.fy += (minY - n.y) * BOUNDARY_K;
			else if (n.y > maxY) n.fy += (maxY - n.y) * BOUNDARY_K;
		}
	}

	private measureActorRing(): void {
		const cx = this.w / 2;
		const cy = this.h / 2;
		let maxR = 0;
		for (const n of this.tree.values()) {
			if (n.dropping) continue;
			const dx = n.x - cx;
			const dy = n.y - cy;
			const need = maxR - n.r;
			if (need > 0 && dx * dx + dy * dy < need * need * PRUNE_SAFETY) continue;
			const d = Math.hypot(dx, dy) + n.r;
			if (d > maxR) maxR = d;
		}
		const gain = clamp(this.scale, 0.5, 2);
		this.actorRing = Math.max(
			ACTOR_RING_MIN_BASE * gain,
			maxR + ACTOR_RING_MARGIN_BASE * gain,
		);
	}

	private steerActors(index: EdgeIndex, dtMs: number): void {
		const dt = Math.max(0, dtMs) / 1000;
		const gain = clamp(this.scale, 0.5, 2);
		const clearance = ACTOR_STANDOFF_CLEARANCE_BASE * gain;
		const arriveTol = ACTOR_ARRIVE_TOL_BASE * gain;
		const maxSpeed = this.actorMaxSpeed();
		const damp = Math.pow(0.5, Math.max(0, dtMs) / ACTOR_DAMPING_HALF_LIFE_MS);

		const order = this.actorOrder;
		order.length = 0;
		for (const a of this.actors.values()) {
			if (!a.dropping) order.push(a);
		}
		order.sort(byActorFanOrder);

		this.groupActorsByTarget(order, index);

		const step: ActorStep = { dt, dtMs, damp, maxSpeed, clearance, gain, arriveTol };
		for (const a of order) this.steerOneActor(a, step);
	}

	private siteFor(
		a: ActorState,
		target: TreeState | undefined,
		step: ActorStep,
	): ReturnType<LivingPhysics["workSite"]> {
		if (!target) return this.restSite(a, step.dt, step.clearance, step.gain);
		return this.workSite(
			a,
			target,
			this.fanIndex.get(a.id) ?? 0,
			this.fanCount.get(target.id) ?? 1,
			step.clearance,
			step.gain,
		);
	}

	private steerOneActor(a: ActorState, step: ActorStep): void {
		const { dt, dtMs, damp, maxSpeed, arriveTol } = step;
		const target = this.liveTarget.get(a.id);
		const site = this.siteFor(a, target, step);
		a.anchorId = site.anchorId;
		a.standoffAngle = site.angle;
		a.standoffRadius = site.radius;
		if (target) {
			a.restAnchorId = site.anchorId;
			a.restAngle = site.angle;
		}
		this.setActorGoal(a, site.x, site.y);

		const arrived = Math.hypot(a.goalX - a.x, a.goalY - a.y) <= arriveTol;
		a.phase = actorPhaseOf(target, arrived);

		if (a.pendingKey !== undefined && target) {
			this.advancePendingShot(a, target, a.pendingKey, arrived, dtMs);
		}

		if (a.beam && this.clock > a.beam.expiresAtClock) a.beam = undefined;

		this.integrateActor(a, dt, damp, maxSpeed);
	}

	private groupActorsByTarget(order: readonly ActorState[], index: EdgeIndex): void {
		const liveTarget = this.liveTarget;
		const fanIndex = this.fanIndex;
		const fanCount = this.fanCount;
		liveTarget.clear();
		fanIndex.clear();
		fanCount.clear();
		for (const a of order) {
			const target = this.resolveActorTarget(a, index);
			if (target) this.queueShotForTarget(a, target);

			const idle = a.idleMs >= this.idleTimeoutMs;
			if (idle && a.pendingKey !== undefined) {
				a.lastFiredKey = a.pendingKey;
				a.pendingKey = undefined;
				a.pendingWaitMs = 0;
			}

			if (target && !idle) {
				liveTarget.set(a.id, target);
				const taken = fanCount.get(target.id) ?? 0;
				fanIndex.set(a.id, taken);
				fanCount.set(target.id, taken + 1);
			}
		}
	}

	private queueShotForTarget(a: ActorState, target: TreeState): void {
		if (target.fireKeyTouch !== target.lastTouchMsSeen) {
			target.fireKeyTouch = target.lastTouchMsSeen;
			target.fireKey = target.id + "@" + target.lastTouchMsSeen;
		}
		const fireKey = target.fireKey;
		if (fireKey !== a.lastFiredKey && fireKey !== a.pendingKey) {
			a.pendingKey = fireKey;
			a.pendingWaitMs = 0;
			a.idleMs = 0;
			a.phase = "seek";
		}
	}

	private advancePendingShot(
		a: ActorState,
		target: TreeState,
		pendingKey: string,
		arrived: boolean,
		dtMs: number,
	): void {
		a.pendingWaitMs += Math.max(0, dtMs);
		if (!(arrived || a.pendingWaitMs >= ACTOR_FIRE_MAX_WAIT_MS)) return;
		a.lastFiredKey = pendingKey;
		a.pendingKey = undefined;
		a.pendingWaitMs = 0;
		target.idleMs = 0;
		target.vitality = 1;
		if (target.dropping) {
			this.layoutDirty = true;
			this.structureDirty = true;
		}
		target.dropping = false;
		target.dropMs = 0;
		target.fade = 1;
		a.beam = {
			from: a.id,
			to: target.id,
			decision: target.lastDecision ?? "allow",
			startedAt: this.clock,
			expiresAtClock: this.clock + this.beamLifeMs,
		};
	}

	private resolveActorTarget(
		a: ActorState,
		index: EdgeIndex,
	): TreeState | undefined {
		const direct = index.latestTargetByTool.get(a.id);
		const toolId = index.latestCallByAgent.get(a.id);
		const targetId =
			direct ??
			(toolId ? (index.latestTargetByTool.get(toolId) ?? toolId) : undefined);
		a.targetId = targetId;
		return targetId !== undefined ? this.tree.get(targetId) : undefined;
	}

	private workSite(
		a: ActorState,
		target: TreeState,
		fanIndex: number,
		fanCount: number,
		clearance: number,
		gain: number,
	): ActorSite {
		const parentId = target.simulated ? undefined : target.parentId;
		const parent = parentId ? this.tree.get(parentId) : undefined;
		const anchor = parent ?? target;
		const jitter = (a.standoffUnit - 0.5) * ACTOR_RADIAL_JITTER_BASE * gain;
		const radius = Math.max(
			anchor.r + a.r,
			Math.max(anchor.r, anchor.discR) + a.r + clearance + jitter,
		);
		const base = parent
			? bearingTo(anchor, target, target.id)
			: this.pocketBearing(target);
		const fan =
			fanCount > 1
				? (fanIndex - (fanCount - 1) / 2) *
					((ACTOR_FAN_ARC_BASE * gain) / Math.max(1, radius))
				: 0;
		const angle = normalizeAngle(base + fan);

		const x = anchor.x + Math.cos(angle) * radius;
		const y = anchor.y + Math.sin(angle) * radius;
		if (this.insideCanvas(x, y, a.r)) {
			return { x, y, angle, radius, anchorId: anchor.id };
		}
		const back = normalizeAngle(angle + Math.PI);
		const bx = anchor.x + Math.cos(back) * radius;
		const by = anchor.y + Math.sin(back) * radius;
		if (this.insideCanvas(bx, by, a.r)) {
			return { x: bx, y: by, angle: back, radius, anchorId: anchor.id };
		}
		return { x, y, angle, radius, anchorId: anchor.id };
	}

	private restSite(
		a: ActorState,
		dt: number,
		clearance: number,
		gain: number,
	): ActorSite {
		a.restAngle = normalizeAngle(a.restAngle + ACTOR_IDLE_ANGULAR_SPEED * dt);
		const anchor = a.restAnchorId ? this.tree.get(a.restAnchorId) : undefined;
		if (!anchor || anchor.dropping) {
			const minDim = Math.min(this.w, this.h);
			const sx = clamp(this.w / minDim, 1, ACTOR_RING_ASPECT_MAX);
			const sy = clamp(this.h / minDim, 1, ACTOR_RING_ASPECT_MAX);
			const ring = Math.max(this.actorRing, ACTOR_RING_MIN_BASE * gain);
			return {
				x: this.w / 2 + Math.cos(a.restAngle) * ring * sx,
				y: this.h / 2 + Math.sin(a.restAngle) * ring * sy,
				angle: a.restAngle,
				radius: ring,
				anchorId: undefined,
			};
		}
		const radius =
			Math.max(anchor.r, anchor.discR) +
			a.r +
			clearance +
			ACTOR_REST_EXTRA_BASE * gain;
		return {
			x: anchor.x + Math.cos(a.restAngle) * radius,
			y: anchor.y + Math.sin(a.restAngle) * radius,
			angle: a.restAngle,
			radius,
			anchorId: anchor.id,
		};
	}

	private pocketBearing(target: TreeState): number {
		const parentId = target.parentId;
		const parent = parentId ? this.tree.get(parentId) : undefined;
		if (!parent) return hashUnit(target.id + "|site") * TAU;
		return bearingTo(target, parent, target.id + "|site");
	}

	private insideCanvas(x: number, y: number, r: number): boolean {
		const pad = BOUNDARY_MARGIN + Math.max(0, r);
		return (
			x >= pad && y >= pad && x <= this.w - pad && y <= this.h - pad
		);
	}

	private setActorGoal(a: ActorState, x: number, y: number): void {
		const pad = BOUNDARY_MARGIN + a.r;
		a.goalX = clamp(
			finiteOr(x, this.w / 2),
			Math.min(pad, this.w / 2),
			Math.max(pad, this.w - pad),
		);
		a.goalY = clamp(
			finiteOr(y, this.h / 2),
			Math.min(pad, this.h / 2),
			Math.max(pad, this.h - pad),
		);
	}

	private integrateActor(
		a: ActorState,
		dt: number,
		damp: number,
		maxSpeed: number,
	): void {
		a.vx = (a.vx + (a.goalX - a.x) * ACTOR_SEEK_K * dt) * damp;
		a.vy = (a.vy + (a.goalY - a.y) * ACTOR_SEEK_K * dt) * damp;
		const speed = Math.hypot(a.vx, a.vy);
		if (speed > maxSpeed && speed > 1e-9) {
			const s = maxSpeed / speed;
			a.vx *= s;
			a.vy *= s;
		}
		a.x += a.vx * dt;
		a.y += a.vy * dt;
		const dx = a.x - this.w / 2;
		const dy = a.y - this.h / 2;
		a.ringRadius = Math.hypot(dx, dy);
		a.orbitAngle = normalizeAngle(Math.atan2(dy, dx));
	}

	private integrate(dt: number): void {
		const damp = Math.pow(0.5, (dt * 1000) / DAMPING_HALF_LIFE_MS);
		const sims = this.simulated;
		let fastest = this.frameMaxSpeed;
		for (let i = 0; i < sims.length; i++) {
			const n = sims[i];
			if (n === undefined) continue;
			n.vx = (n.vx + n.fx * dt) * damp;
			n.vy = (n.vy + n.fy * dt) * damp;
			const slow = Math.min(fastest, MAX_SPEED_TREE);
			if (n.vx * n.vx + n.vy * n.vy >= slow * slow * PRUNE_SAFETY) {
				const speed = Math.hypot(n.vx, n.vy);
				if (speed > fastest) fastest = speed;
				if (speed > MAX_SPEED_TREE && speed > 1e-9) {
					const scale = MAX_SPEED_TREE / speed;
					n.vx *= scale;
					n.vy *= scale;
				}
			}
			n.x += n.vx * dt;
			n.y += n.vy * dt;
		}
		this.frameMaxSpeed = fastest;
	}

	private sanitize(includeTree: boolean): void {
		const cx = this.w / 2;
		const cy = this.h / 2;
		if (includeTree) {
			for (const n of this.tree.values()) {
				fixBaseState(n, cx, cy);
				if (!Number.isFinite(n.clusterR) || n.clusterR < n.r) n.clusterR = n.r;
			}
		}
		for (const a of this.actors.values()) {
			fixBaseState(a, cx, cy);
			fixActorSteering(a);
		}
	}
}

function bySlotOrder(a: TreeState, b: TreeState): number {
	if (a.spawnSeq !== b.spawnSeq) return a.spawnSeq - b.spawnSeq;
	return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
}

function byActorFanOrder(a: ActorState, b: ActorState): number {
	const ha = a.fanHash;
	const hb = b.fanHash;
	if (ha !== hb) return ha - hb;
	return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
}

function bearingTo(
	from: { x: number; y: number },
	to: { x: number; y: number },
	seed: string,
): number {
	const dx = to.x - from.x;
	const dy = to.y - from.y;
	if (Math.abs(dx) < MIN_PAIR_DIST && Math.abs(dy) < MIN_PAIR_DIST) {
		return hashUnit(seed) * TAU;
	}
	return Math.atan2(dy, dx);
}

function vitalityFromIdle(
	idleMs: number,
	idleStartMs: number,
	fadeMs: number,
	floor: number,
): number {
	if (idleMs <= idleStartMs) return 1;
	if (fadeMs <= 0) return floor;
	const t = (idleMs - idleStartMs) / fadeMs;
	if (t >= 1) return floor;
	return 1 - (1 - floor) * t;
}

function toBeam(b: MutableBeam, lifeMs: number): ActorBeam {
	return {
		from: b.from,
		to: b.to,
		decision: b.decision,
		startedAt: b.startedAt,
		chargeMs: Math.min(BEAM_CHARGE_MS, lifeMs),
		lifeMs,
	};
}

function normalizeAngle(a: number): number {
	const v = a % TAU;
	return v < 0 ? v + TAU : v;
}
