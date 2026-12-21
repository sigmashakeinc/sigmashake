export type QualityTier = 0 | 1 | 2 | 3 | 4;

export const QUALITY_TIER_MAX: QualityTier = 4;

export const QUALITY_WINDOW_MS = 2000;
export const QUALITY_DOWN_INTERVAL_MS = 20;
export const QUALITY_UP_INTERVAL_MS = 17.5;
export const QUALITY_UP_COST_MS = 8;
export const QUALITY_UP_HOLD_MS = 6000;
export const QUALITY_FAIL_HOLD_MS = 60_000;
export const QUALITY_UP_HOLD_MAX_MS = 120_000;
export const QUALITY_REGRESS_MS = 30_000;
export const QUALITY_LOAD_DROP_RATIO = 0.6;
export const QUALITY_LOAD_DROP_HOLD_MS = 2000;
export const QUALITY_RECOVER_HOLD_MS = 2000;
export const QUALITY_EARLY_MIN_MS = 600;
export const QUALITY_EARLY_MIN_SAMPLES = 20;
export const QUALITY_EARLY_LAST_TIER: QualityTier = 3;
export const QUALITY_MAX_VALID_INTERVAL_MS = 250;
export const QUALITY_FRAME_MS = 1000 / 60;

export const QUALITY_DPR_T3 = 1.5;
export const QUALITY_DPR_T4 = 1;

const SAMPLE_CAP = 512;

export interface QualityFlags {
	readonly trails: boolean;
	readonly particleStride: 0 | 1 | 2;
	readonly glowAll: boolean;
	readonly glowNone: boolean;
	readonly dormantDots: boolean;
	readonly branchBloom: boolean;
}

const FLAGS: readonly QualityFlags[] = Object.freeze([
	Object.freeze({
		trails: true,
		particleStride: 1,
		glowAll: true,
		glowNone: false,
		dormantDots: false,
		branchBloom: true,
	}),
	Object.freeze({
		trails: false,
		particleStride: 2,
		glowAll: true,
		glowNone: false,
		dormantDots: false,
		branchBloom: true,
	}),
	Object.freeze({
		trails: false,
		particleStride: 0,
		glowAll: false,
		glowNone: false,
		dormantDots: false,
		branchBloom: true,
	}),
	Object.freeze({
		trails: false,
		particleStride: 0,
		glowAll: false,
		glowNone: true,
		dormantDots: true,
		branchBloom: false,
	}),
	Object.freeze({
		trails: false,
		particleStride: 0,
		glowAll: false,
		glowNone: true,
		dormantDots: true,
		branchBloom: false,
	}),
] as const);

export function qualityFlags(tier: number): QualityFlags {
	const i = Number.isFinite(tier) ? Math.trunc(tier) : 0;
	return FLAGS[Math.max(0, Math.min(QUALITY_TIER_MAX, i))] as QualityFlags;
}

export function nodeGlowAllowed(
	flags: QualityFlags,
	active: boolean,
	hot: boolean,
): boolean {
	return active || (!flags.glowNone && hot);
}

export function dormantDrawsAsDot(
	flags: QualityFlags,
	dormant: boolean,
	active: boolean,
	isActor: boolean,
	isRoot: boolean,
): boolean {
	return flags.dormantDots && dormant && !active && !isActor && !isRoot;
}

export const DORMANT_DOT_SCALE = 0.3;

export const DORMANT_DOT_MIN_PX = 1.5;

export function qualityDpr(
	baseDpr: number,
	tier: number,
	background: boolean,
): number {
	const base = Number.isFinite(baseDpr) && baseDpr > 0 ? baseDpr : 1;
	if (background) return 1;
	if (tier >= 4) return Math.min(base, QUALITY_DPR_T4);
	if (tier >= 3) return Math.min(base, QUALITY_DPR_T3);
	return base;
}

export function isBackgroundSurface(el: Element | null | undefined): boolean {
	if (!el) return false;
	try {
		if (typeof el.closest === "function" && el.closest("[inert]")) return true;
		if (typeof getComputedStyle !== "function") return false;
		let opacity = 1;
		let node: Element | null = el;
		for (let depth = 0; node && depth < 8; depth++) {
			const raw = Number.parseFloat(getComputedStyle(node).opacity);
			if (Number.isFinite(raw)) opacity *= raw;
			node = node.parentElement;
		}
		return opacity <= 0.5;
	} catch {
		return false;
	}
}

export interface QualityGovernorOpts {
	windowMs?: number;
	upHoldMs?: number;
}

export interface QualityGovernor {
	readonly tier: QualityTier;
	sample(
		nowMs: number,
		intervalMs: number,
		costMs: number,
		moving: boolean,
		cadenceMs?: number,
	): boolean;
	resetWindow(): void;
}

function p90(buf: Float64Array, n: number): number {
	if (n <= 0) return 0;
	const view = buf.subarray(0, n);
	view.sort();
	return view[Math.min(n - 1, Math.floor(n * 0.9))] as number;
}

interface GovState {
	windowMs: number;
	baseHoldMs: number;
	intervals: Float64Array;
	costs: Float64Array;
	count: number;
	accMs: number;
	tier: QualityTier;
	goodMs: number;
	lastUpAt: number;
	holdAt: Float64Array;
	failN: Uint8Array;
	anyFail: boolean;
	recovering: boolean;
	lowMs: number;
	tierCost: Float64Array;
	failCost: Float64Array;
	snapTier: number;
	slowN: number;
	minRawMs: number;
	settled: boolean;
	probing: boolean;
	chain: boolean;
	skipMs: number;
}

function newGovState(opts: QualityGovernorOpts): GovState {
	const baseHoldMs = opts.upHoldMs ?? QUALITY_UP_HOLD_MS;
	return {
		windowMs: opts.windowMs ?? QUALITY_WINDOW_MS,
		baseHoldMs,
		intervals: new Float64Array(SAMPLE_CAP),
		costs: new Float64Array(SAMPLE_CAP),
		count: 0,
		accMs: 0,
		tier: 0,
		goodMs: 0,
		lastUpAt: Number.NEGATIVE_INFINITY,
		holdAt: new Float64Array(QUALITY_TIER_MAX + 1).fill(baseHoldMs),
		failN: new Uint8Array(QUALITY_TIER_MAX + 1),
		anyFail: false,
		recovering: false,
		lowMs: 0,
		tierCost: new Float64Array(QUALITY_TIER_MAX + 1),
		failCost: new Float64Array(QUALITY_TIER_MAX + 1),
		snapTier: -1,
		slowN: 0,
		minRawMs: Number.POSITIVE_INFINITY,
		settled: false,
		probing: false,
		chain: false,
		skipMs: 0,
	};
}

function clearGovWindow(g: GovState): void {
	g.count = 0;
	g.accMs = 0;
	g.skipMs = 0;
	g.slowN = 0;
	g.minRawMs = Number.POSITIVE_INFINITY;
}

function govMissIsSure(g: GovState): boolean {
	if (g.accMs < QUALITY_EARLY_MIN_MS || g.count < QUALITY_EARLY_MIN_SAMPLES) {
		return false;
	}
	const rest = Math.ceil((g.windowMs - g.accMs) / Math.max(g.minRawMs, 1));
	const nMax = Math.min(SAMPLE_CAP, g.count + rest);
	return g.slowN >= nMax - Math.floor(nMax * 0.9);
}

function isValidInterval(intervalMs: number): boolean {
	return (
		Number.isFinite(intervalMs) &&
		intervalMs > 0 &&
		intervalMs <= QUALITY_MAX_VALID_INTERVAL_MS
	);
}

function cadenceFrames(cadenceMs: number | undefined): number {
	return typeof cadenceMs === "number" && Number.isFinite(cadenceMs)
		? Math.max(1, Math.round(cadenceMs / QUALITY_FRAME_MS))
		: 1;
}

function recordGovSample(
	g: GovState,
	intervalMs: number,
	costMs: number,
	frames: number,
): void {
	if (g.count < SAMPLE_CAP) {
		const scaled = intervalMs / frames;
		g.intervals[g.count] = scaled;
		g.costs[g.count] = Number.isFinite(costMs) && costMs > 0 ? costMs : 0;
		g.count++;
		if (scaled > QUALITY_DOWN_INTERVAL_MS) g.slowN++;
		if (intervalMs < g.minRawMs) g.minRawMs = intervalMs;
	}
	g.accMs += intervalMs;
}

function govWindowIsDone(g: GovState): boolean {
	if (g.accMs >= g.windowMs) return true;
	return (
		(g.probing || g.settled || g.chain) &&
		g.tier < QUALITY_EARLY_LAST_TIER &&
		govMissIsSure(g)
	);
}

function recordFailedStepUp(g: GovState): void {
	const back = g.tier + 1;
	g.failN[back] = Math.min(255, (g.failN[back] as number) + 1);
	g.holdAt[back] = Math.min(
		QUALITY_FAIL_HOLD_MS * 2 ** ((g.failN[back] as number) - 1),
		QUALITY_UP_HOLD_MAX_MS,
	);
	g.failCost[back] = g.tierCost[back] as number;
	g.anyFail = true;
	g.lastUpAt = Number.NEGATIVE_INFINITY;
}

function govStepDown(
	g: GovState,
	nowMs: number,
	early: boolean,
	spanMs: number,
): boolean {
	g.goodMs = 0;
	g.lowMs = 0;
	g.recovering = false;
	if (g.tier >= QUALITY_TIER_MAX) return false;
	if (nowMs - g.lastUpAt < QUALITY_REGRESS_MS) recordFailedStepUp(g);
	g.tier = (g.tier + 1) as QualityTier;
	g.snapTier = g.tier;
	if (early && g.probing && !g.settled && !g.chain) {
		g.skipMs = g.windowMs - spanMs;
	}
	g.chain = g.probing || g.settled || g.chain;
	g.settled = false;
	g.probing = false;
	return true;
}

function govHold(g: GovState): number {
	return g.recovering && g.failN[g.tier] === 0
		? Math.min(g.holdAt[g.tier] as number, QUALITY_RECOVER_HOLD_MS)
		: (g.holdAt[g.tier] as number);
}

function govStepUp(g: GovState, nowMs: number, byDrop: boolean): void {
	if (byDrop) g.recovering = true;
	g.tier = (g.tier - 1) as QualityTier;
	g.goodMs = 0;
	g.lowMs = 0;
	g.failCost[g.tier + 1] = 0;
	g.snapTier = -1;
	g.lastUpAt = nowMs;
	g.settled = false;
	g.probing = true;
	g.chain = false;
}

function govGoodWindow(
	g: GovState,
	nowMs: number,
	costP90: number,
	spanMs: number,
): boolean {
	g.goodMs += spanMs;
	const base = g.failCost[g.tier] as number;
	if (base > 0 && costP90 <= base * QUALITY_LOAD_DROP_RATIO) {
		g.lowMs += spanMs;
	} else {
		g.lowMs = 0;
	}
	const hold = govHold(g);
	const byDrop = base > 0 && g.lowMs >= QUALITY_LOAD_DROP_HOLD_MS;
	if (g.tier > 0 && (g.goodMs >= hold || byDrop)) {
		govStepUp(g, nowMs, byDrop);
		return true;
	}
	if (g.tier === 0 && g.anyFail && nowMs - g.lastUpAt >= QUALITY_REGRESS_MS) {
		g.holdAt.fill(g.baseHoldMs);
		g.recovering = false;
		g.failN.fill(0);
		g.failCost.fill(0);
		g.anyFail = false;
	}
	return false;
}

function judgeGovWindow(g: GovState, nowMs: number): boolean {
	const frameP90 = p90(g.intervals, g.count);
	const costP90 = p90(g.costs, g.count);
	const spanMs = g.accMs;
	const early = g.accMs < g.windowMs;
	clearGovWindow(g);
	const prevCost = g.tierCost[g.tier] as number;
	g.tierCost[g.tier] = prevCost > 0 ? (prevCost + costP90) / 2 : costP90;
	if (g.snapTier === g.tier) {
		if (g.failCost[g.tier] === 0) g.failCost[g.tier] = costP90;
		g.snapTier = -1;
	}

	if (frameP90 <= QUALITY_DOWN_INTERVAL_MS) {
		g.settled = true;
		g.probing = false;
		g.chain = false;
	}
	if (frameP90 > QUALITY_DOWN_INTERVAL_MS) {
		return govStepDown(g, nowMs, early, spanMs);
	}
	if (frameP90 < QUALITY_UP_INTERVAL_MS && costP90 < QUALITY_UP_COST_MS) {
		return govGoodWindow(g, nowMs, costP90, spanMs);
	}
	g.goodMs = 0;
	g.lowMs = 0;
	return false;
}

function sampleGovernor(
	g: GovState,
	nowMs: number,
	intervalMs: number,
	costMs: number,
	moving: boolean,
	cadenceMs: number | undefined,
): boolean {
	if (!moving) return false;
	if (!isValidInterval(intervalMs)) {
		clearGovWindow(g);
		return false;
	}
	const frames = cadenceFrames(cadenceMs);
	if (g.skipMs > 0) {
		g.skipMs -= intervalMs;
		return false;
	}
	recordGovSample(g, intervalMs, costMs, frames);
	if (!govWindowIsDone(g)) return false;
	return judgeGovWindow(g, nowMs);
}

export function createQualityGovernor(
	opts: QualityGovernorOpts = {},
): QualityGovernor {
	const g = newGovState(opts);
	return {
		get tier(): QualityTier {
			return g.tier;
		},
		resetWindow(): void {
			clearGovWindow(g);
			g.goodMs = 0;
			g.lowMs = 0;
			g.settled = false;
			g.probing = false;
			g.chain = false;
		},
		sample(nowMs, intervalMs, costMs, moving, cadenceMs): boolean {
			return sampleGovernor(g, nowMs, intervalMs, costMs, moving, cadenceMs);
		},
	};
}

export const HEADROOM_COST_BUDGET_MS = 6;
export const HEADROOM_WINDOW_MS = 2000;
export const HEADROOM_DOWN_HOLD_MS = 2000;
export const HEADROOM_UP_HOLD_MS = 5000;
export const HEADROOM_UP_HOLD_MAX_MS = 20_000;
export const HEADROOM_REGRESS_MS = 30_000;
const HEADROOM_EVAL_MS = 250;
const HEADROOM_MAX_GAP_MS = 1000;
const HEADROOM_MIN_SAMPLES = 12;
const HEADROOM_CAP = 256;

export interface HeadroomGate {
	readonly full: boolean;
	sample(nowMs: number, costMs: number): boolean;
	reset(): void;
}

interface HeadroomState {
	downHoldMs: number;
	baseUpHoldMs: number;
	times: Float64Array;
	costs: Float64Array;
	scratch: Float64Array;
	head: number;
	count: number;
	full: boolean;
	upHoldMs: number;
	lastEvalAt: number;
	lastSampleAt: number;
	overSince: number;
	okSince: number;
	lastUpAt: number;
}

function clearHeadroom(h: HeadroomState): void {
	h.head = 0;
	h.count = 0;
	h.overSince = Number.NaN;
	h.okSince = Number.NaN;
	h.lastEvalAt = Number.NEGATIVE_INFINITY;
}

function pushHeadroomSample(h: HeadroomState, nowMs: number, c: number): void {
	const slot = (h.head + h.count) % HEADROOM_CAP;
	if (h.count < HEADROOM_CAP) {
		h.count++;
	} else {
		h.head = (h.head + 1) % HEADROOM_CAP;
	}
	h.times[slot] = nowMs;
	h.costs[slot] = c;
	while (
		h.count > 0 &&
		nowMs - (h.times[h.head] as number) > HEADROOM_WINDOW_MS
	) {
		h.head = (h.head + 1) % HEADROOM_CAP;
		h.count--;
	}
}

function headroomWindowReady(h: HeadroomState, nowMs: number): boolean {
	if (nowMs - h.lastEvalAt < HEADROOM_EVAL_MS) return false;
	return !(
		h.count < HEADROOM_MIN_SAMPLES ||
		nowMs - (h.times[h.head] as number) < HEADROOM_WINDOW_MS * 0.75
	);
}

function headroomCostP90(h: HeadroomState): number {
	for (let i = 0; i < h.count; i++) {
		h.scratch[i] = h.costs[(h.head + i) % HEADROOM_CAP] as number;
	}
	return p90(h.scratch, h.count);
}

function headroomOverBudget(h: HeadroomState, nowMs: number): boolean {
	h.okSince = Number.NaN;
	if (Number.isNaN(h.overSince)) h.overSince = nowMs;
	if (h.full && nowMs - h.overSince >= h.downHoldMs) {
		h.full = false;
		h.upHoldMs =
			nowMs - h.lastUpAt < HEADROOM_REGRESS_MS
				? Math.min(h.upHoldMs * 2, HEADROOM_UP_HOLD_MAX_MS)
				: h.baseUpHoldMs;
		return true;
	}
	return false;
}

function headroomWithinBudget(h: HeadroomState, nowMs: number): boolean {
	h.overSince = Number.NaN;
	if (Number.isNaN(h.okSince)) h.okSince = nowMs;
	if (!h.full && nowMs - h.okSince >= h.upHoldMs) {
		h.full = true;
		h.lastUpAt = nowMs;
		return true;
	}
	return false;
}

function sampleHeadroom(h: HeadroomState, nowMs: number, costMs: number): boolean {
	if (!Number.isFinite(nowMs)) return false;
	if (nowMs - h.lastSampleAt > HEADROOM_MAX_GAP_MS) clearHeadroom(h);
	h.lastSampleAt = nowMs;
	const c = Number.isFinite(costMs) && costMs > 0 ? costMs : 0;
	pushHeadroomSample(h, nowMs, c);
	if (!headroomWindowReady(h, nowMs)) return false;
	h.lastEvalAt = nowMs;
	const p = headroomCostP90(h);
	return p > HEADROOM_COST_BUDGET_MS
		? headroomOverBudget(h, nowMs)
		: headroomWithinBudget(h, nowMs);
}

export function createHeadroomGate(
	opts: { upHoldMs?: number; downHoldMs?: number } = {},
): HeadroomGate {
	const baseUpHoldMs = opts.upHoldMs ?? HEADROOM_UP_HOLD_MS;
	const h: HeadroomState = {
		downHoldMs: opts.downHoldMs ?? HEADROOM_DOWN_HOLD_MS,
		baseUpHoldMs,
		times: new Float64Array(HEADROOM_CAP),
		costs: new Float64Array(HEADROOM_CAP),
		scratch: new Float64Array(HEADROOM_CAP),
		head: 0,
		count: 0,
		full: true,
		upHoldMs: baseUpHoldMs,
		lastEvalAt: Number.NEGATIVE_INFINITY,
		lastSampleAt: Number.NEGATIVE_INFINITY,
		overSince: Number.NaN,
		okSince: Number.NaN,
		lastUpAt: Number.NEGATIVE_INFINITY,
	};
	return {
		get full(): boolean {
			return h.full;
		},
		reset: () => clearHeadroom(h),
		sample(nowMs, costMs): boolean {
			return sampleHeadroom(h, nowMs, costMs);
		},
	};
}

export const GENTLE_ENTER_PX_S = 50;
export const GENTLE_LEAVE_PX_S = 70;

export function nextDriftFast(wasFast: boolean, speedPxS: number): boolean {
	if (!Number.isFinite(speedPxS)) return wasFast;
	return wasFast ? speedPxS >= GENTLE_ENTER_PX_S : speedPxS > GENTLE_LEAVE_PX_S;
}

export function slowDriftAt30(tier: number, headroomFull: boolean): boolean {
	return !(tier === 0 && headroomFull);
}
