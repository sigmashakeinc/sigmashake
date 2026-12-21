export interface ViewportTransform {
	scale: number;
	tx: number;
	ty: number;
}

export const MIN_ZOOM = 0.25;
export const MAX_ZOOM = 4;

export function identityViewport(): ViewportTransform {
	return { scale: 1, tx: 0, ty: 0 };
}

export function resetViewport(): ViewportTransform {
	return identityViewport();
}

export function clampZoom(scale: number, min = MIN_ZOOM, max = MAX_ZOOM): number {
	if (Number.isNaN(scale)) return 1;
	return Math.min(max, Math.max(min, scale));
}

export function screenToWorld(
	vp: ViewportTransform,
	sx: number,
	sy: number,
): { x: number; y: number } {
	return { x: (sx - vp.tx) / vp.scale, y: (sy - vp.ty) / vp.scale };
}

export function worldToScreen(
	vp: ViewportTransform,
	wx: number,
	wy: number,
): { x: number; y: number } {
	return { x: wx * vp.scale + vp.tx, y: wy * vp.scale + vp.ty };
}

export function zoomAt(
	vp: ViewportTransform,
	sx: number,
	sy: number,
	factor: number,
	minZoom = MIN_ZOOM,
): ViewportTransform {
	const nextScale = clampZoom(vp.scale * factor, minZoom);
	if (nextScale === vp.scale) return vp;
	const worldX = (sx - vp.tx) / vp.scale;
	const worldY = (sy - vp.ty) / vp.scale;
	return {
		scale: nextScale,
		tx: sx - worldX * nextScale,
		ty: sy - worldY * nextScale,
	};
}

export function panBy(
	vp: ViewportTransform,
	dxScreen: number,
	dyScreen: number,
): ViewportTransform {
	return { scale: vp.scale, tx: vp.tx + dxScreen, ty: vp.ty + dyScreen };
}

export function fitToPoints(
	points: ReadonlyArray<{ x: number; y: number; r?: number }>,
	w: number,
	h: number,
	paddingPx = 48,
): ViewportTransform | null {
	if (points.length === 0 || w <= 0 || h <= 0) return null;
	let minX = Number.POSITIVE_INFINITY;
	let minY = Number.POSITIVE_INFINITY;
	let maxX = Number.NEGATIVE_INFINITY;
	let maxY = Number.NEGATIVE_INFINITY;
	for (const p of points) {
		const r = p.r ?? 0;
		minX = Math.min(minX, p.x - r);
		minY = Math.min(minY, p.y - r);
		maxX = Math.max(maxX, p.x + r);
		maxY = Math.max(maxY, p.y + r);
	}
	const spanX = Math.max(1e-6, maxX - minX);
	const spanY = Math.max(1e-6, maxY - minY);
	const availW = Math.max(1, w - paddingPx * 2);
	const availH = Math.max(1, h - paddingPx * 2);
	const scale = clampZoom(Math.min(availW / spanX, availH / spanY));
	const cx = (minX + maxX) / 2;
	const cy = (minY + maxY) / 2;
	return {
		scale,
		tx: w / 2 - cx * scale,
		ty: h / 2 - cy * scale,
	};
}

export function easeViewport(
	current: ViewportTransform,
	target: ViewportTransform,
	dtMs: number,
	halfLifeMs: number,
): ViewportTransform {
	const decay = Math.pow(0.5, Math.max(0, dtMs) / Math.max(1e-6, halfLifeMs));
	const alpha = 1 - decay;
	return {
		scale: current.scale + (target.scale - current.scale) * alpha,
		tx: current.tx + (target.tx - current.tx) * alpha,
		ty: current.ty + (target.ty - current.ty) * alpha,
	};
}

export function viewportNearTarget(
	current: ViewportTransform,
	target: ViewportTransform,
	scaleEps: number,
	pxEps: number,
): boolean {
	return (
		Math.abs(current.scale - target.scale) < scaleEps &&
		Math.abs(current.tx - target.tx) < pxEps &&
		Math.abs(current.ty - target.ty) < pxEps
	);
}

export const FOLLOW_PAD_FRAC = 0.18;

export const FOLLOW_HUD_PAD_PX = 56;

export const FOLLOW_MIN_SPAN = 480;

export const FOLLOW_TIGHT_MIN_SPAN = 120;

export const FOLLOW_CENTER_DEADZONE_FRAC = 0.08;

export const FOLLOW_SCALE_DEADZONE_MIN = 0.92;
export const FOLLOW_SCALE_DEADZONE_MAX = 1.08;

export interface FollowViewportOptions {
	hudPaddingPx?: number;
	neverCrop?: boolean;
	minSpan?: number;
}

type Bounds = { minX: number; minY: number; maxX: number; maxY: number };

function finiteBounds(
	points: readonly { x: number; y: number }[],
): Bounds | null {
	const b: Bounds = {
		minX: Number.POSITIVE_INFINITY,
		minY: Number.POSITIVE_INFINITY,
		maxX: Number.NEGATIVE_INFINITY,
		maxY: Number.NEGATIVE_INFINITY,
	};
	for (const p of points) extendBounds(b, p);
	return boundsAreFinite(b) ? b : null;
}

function extendBounds(b: Bounds, p: { x: number; y: number }): void {
	if (!Number.isFinite(p.x) || !Number.isFinite(p.y)) return;
	if (p.x < b.minX) b.minX = p.x;
	if (p.y < b.minY) b.minY = p.y;
	if (p.x > b.maxX) b.maxX = p.x;
	if (p.y > b.maxY) b.maxY = p.y;
}

function boundsAreFinite(b: Bounds): boolean {
	return (
		Number.isFinite(b.minX) &&
		Number.isFinite(b.minY) &&
		Number.isFinite(b.maxX) &&
		Number.isFinite(b.maxY)
	);
}

function isUsableViewport(v: ViewportTransform): boolean {
	return (
		Number.isFinite(v.scale) &&
		v.scale > 0 &&
		Number.isFinite(v.tx) &&
		Number.isFinite(v.ty)
	);
}

export function minZoomForExtent(
	points: readonly { x: number; y: number }[],
	viewW: number,
	viewH: number,
	paddingPx = FOLLOW_HUD_PAD_PX,
): number {
	if (points.length === 0 || !(viewW > 0) || !(viewH > 0)) return MIN_ZOOM;
	const bounds = finiteBounds(points);
	if (!bounds) return MIN_ZOOM;
	const spanX = Math.max(FOLLOW_MIN_SPAN, bounds.maxX - bounds.minX);
	const spanY = Math.max(FOLLOW_MIN_SPAN, bounds.maxY - bounds.minY);
	const paddedSpanX = spanX * (1 + FOLLOW_PAD_FRAC * 2);
	const paddedSpanY = spanY * (1 + FOLLOW_PAD_FRAC * 2);
	const availW = Math.max(1, viewW - paddingPx * 2);
	const availH = Math.max(1, viewH - paddingPx * 2);
	const fit = Math.min(availW / paddedSpanX, availH / paddedSpanY);
	if (!Number.isFinite(fit) || fit <= 0) return MIN_ZOOM;
	return Math.min(MIN_ZOOM, fit);
}

export function followViewport(
	points: readonly { x: number; y: number }[],
	viewW: number,
	viewH: number,
	current: ViewportTransform,
	opts?: FollowViewportOptions,
): ViewportTransform | null {
	if (points.length === 0 || !(viewW > 0) || !(viewH > 0)) return null;

	const bounds = finiteBounds(points);
	if (!bounds) return null;
	const { minX, minY, maxX, maxY } = bounds;

	const cx = (minX + maxX) / 2;
	const cy = (minY + maxY) / 2;
	const scale = followScale(points, viewW, viewH, bounds, opts);
	const target: ViewportTransform = {
		scale,
		tx: viewW / 2 - cx * scale,
		ty: viewH / 2 - cy * scale,
	};

	if (!isUsableViewport(current)) return target;

	return withinFollowDeadzone(current, target, cx, cy, viewW, viewH)
		? null
		: target;
}

function followScale(
	points: readonly { x: number; y: number }[],
	viewW: number,
	viewH: number,
	bounds: Bounds,
	opts: FollowViewportOptions | undefined,
): number {
	const { minX, minY, maxX, maxY } = bounds;
	const minSpan = opts?.minSpan ?? FOLLOW_MIN_SPAN;
	const spanX = Math.max(minSpan, maxX - minX);
	const spanY = Math.max(minSpan, maxY - minY);
	const paddedSpanX = spanX * (1 + FOLLOW_PAD_FRAC * 2);
	const paddedSpanY = spanY * (1 + FOLLOW_PAD_FRAC * 2);

	const hudPaddingPx = opts?.hudPaddingPx ?? FOLLOW_HUD_PAD_PX;
	const availW = Math.max(1, viewW - hudPaddingPx * 2);
	const availH = Math.max(1, viewH - hudPaddingPx * 2);

	const rawScale = Math.min(availW / paddedSpanX, availH / paddedSpanY);
	const minZoom = opts?.neverCrop
		? minZoomForExtent(points, viewW, viewH, hudPaddingPx)
		: MIN_ZOOM;
	return clampZoom(rawScale, minZoom);
}

function withinFollowDeadzone(
	current: ViewportTransform,
	target: ViewportTransform,
	cx: number,
	cy: number,
	viewW: number,
	viewH: number,
): boolean {
	const currentCenterScreen = worldToScreen(current, cx, cy);
	const centerDeltaPx = Math.hypot(
		currentCenterScreen.x - viewW / 2,
		currentCenterScreen.y - viewH / 2,
	);
	const viewSpan = Math.hypot(viewW, viewH);
	const withinCenterDeadzone = centerDeltaPx <= FOLLOW_CENTER_DEADZONE_FRAC * viewSpan;

	const scaleRatio = target.scale / current.scale;
	const withinScaleDeadzone =
		scaleRatio >= FOLLOW_SCALE_DEADZONE_MIN && scaleRatio <= FOLLOW_SCALE_DEADZONE_MAX;

	return withinCenterDeadzone && withinScaleDeadzone;
}

export const INERTIA_HALF_LIFE_MS = 240;
export const INERTIA_MIN_SPEED = 0.02;
export const INERTIA_MAX_SPEED = 3;
export const INERTIA_REST_MS = 90;

export interface PanInertia {
	vx: number;
	vy: number;
	active: boolean;
	lastMoveMs: number;
	dx: number;
	dy: number;
}

export function createPanInertia(): PanInertia {
	return { vx: 0, vy: 0, active: false, lastMoveMs: 0, dx: 0, dy: 0 };
}

export function cancelPanInertia(inertia: PanInertia, nowMs: number): void {
	inertia.vx = 0;
	inertia.vy = 0;
	inertia.active = false;
	inertia.lastMoveMs = nowMs;
}

export function sampleDragVelocity(
	inertia: PanInertia,
	moveXpx: number,
	moveYpx: number,
	nowMs: number,
): void {
	const dt = Math.min(64, Math.max(1, nowMs - inertia.lastMoveMs));
	const ix = (Number.isFinite(moveXpx) ? moveXpx : 0) / dt;
	const iy = (Number.isFinite(moveYpx) ? moveYpx : 0) / dt;
	inertia.vx = inertia.vx * 0.5 + ix * 0.5;
	inertia.vy = inertia.vy * 0.5 + iy * 0.5;
	inertia.lastMoveMs = nowMs;
}

export function releasePanInertia(inertia: PanInertia, nowMs: number): boolean {
	const speed = Math.hypot(inertia.vx, inertia.vy);
	if (nowMs - inertia.lastMoveMs > INERTIA_REST_MS || speed < INERTIA_MIN_SPEED * 4) {
		inertia.vx = 0;
		inertia.vy = 0;
		inertia.active = false;
		return false;
	}
	if (speed > INERTIA_MAX_SPEED) {
		const k = INERTIA_MAX_SPEED / speed;
		inertia.vx *= k;
		inertia.vy *= k;
	}
	inertia.active = true;
	return true;
}

export function stepPanInertia(inertia: PanInertia, dtMs: number): boolean {
	if (!inertia.active) {
		inertia.dx = 0;
		inertia.dy = 0;
		return false;
	}
	const dt = Number.isFinite(dtMs) ? Math.max(0, dtMs) : 0;
	inertia.dx = inertia.vx * dt;
	inertia.dy = inertia.vy * dt;
	const decay = Math.pow(0.5, dt / INERTIA_HALF_LIFE_MS);
	inertia.vx *= decay;
	inertia.vy *= decay;
	if (Math.hypot(inertia.vx, inertia.vy) < INERTIA_MIN_SPEED) {
		inertia.vx = 0;
		inertia.vy = 0;
		inertia.active = false;
	}
	return inertia.active;
}

export const ZOOM_EASE_HALF_LIFE_MS = 85;

export interface ZoomGoal {
	active: boolean;
	scale: number;
	sx: number;
	sy: number;
	minZoom: number;
}

export function createZoomGoal(): ZoomGoal {
	return { active: false, scale: 1, sx: 0, sy: 0, minZoom: MIN_ZOOM };
}

export function pushZoomGoal(
	goal: ZoomGoal,
	currentScale: number,
	sx: number,
	sy: number,
	factor: number,
	minZoom: number,
): void {
	const base = goal.active ? goal.scale : currentScale;
	goal.scale = clampZoom(base * factor, minZoom);
	goal.sx = sx;
	goal.sy = sy;
	goal.minZoom = minZoom;
	goal.active = true;
}

export function stepZoomGoal(
	goal: ZoomGoal,
	vp: ViewportTransform,
	dtMs: number,
	halfLifeMs: number = ZOOM_EASE_HALF_LIFE_MS,
): ViewportTransform {
	if (!goal.active) return vp;
	const dt = Number.isFinite(dtMs) ? Math.max(0, dtMs) : 0;
	const alpha = 1 - Math.pow(0.5, dt / Math.max(1e-6, halfLifeMs));
	let next = vp.scale + (goal.scale - vp.scale) * alpha;
	if (Math.abs(next - goal.scale) < 0.002) {
		next = goal.scale;
		goal.active = false;
	}
	const worldX = (goal.sx - vp.tx) / vp.scale;
	const worldY = (goal.sy - vp.ty) / vp.scale;
	return {
		scale: next,
		tx: goal.sx - worldX * next,
		ty: goal.sy - worldY * next,
	};
}

export const FOCUS_MIN_SCALE = 1.6;

export function centerOnPoint(
	x: number,
	y: number,
	w: number,
	h: number,
	scale: number,
): ViewportTransform {
	const s = clampZoom(scale);
	return { scale: s, tx: w / 2 - x * s, ty: h / 2 - y * s };
}

export const ATTRACT_IDLE_MS = 10_000;
export const ATTRACT_RETARGET_MS = 12_000;
export const ATTRACT_POLL_MS = 1_500;
export const ATTRACT_EASE_HALF_LIFE_MS = 600;
export const ATTRACT_DRIFT_PX = 26;
export const ATTRACT_MIN_SCALE = 1;
export const ATTRACT_MAX_SCALE = 1.7;

export interface AttractGate {
	enabled: boolean;
	reducedMotion: boolean;
	idleMs: number;
	dragging: boolean;
	hasSelection: boolean;
}

export function attractShouldRun(g: AttractGate): boolean {
	return (
		g.enabled &&
		!g.reducedMotion &&
		!g.dragging &&
		!g.hasSelection &&
		g.idleMs >= ATTRACT_IDLE_MS
	);
}

export interface AttractCandidate {
	readonly id: string;
	readonly count: number;
	readonly lastSeenMs: number;
}

export function pickAttractFocus(
	nodes: readonly AttractCandidate[],
): string | null {
	let bestId: string | null = null;
	let bestMs = Number.NEGATIVE_INFINITY;
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n || n.count <= 0) continue;
		if (n.lastSeenMs > bestMs) {
			bestMs = n.lastSeenMs;
			bestId = n.id;
		}
	}
	return bestId;
}

const GOLDEN_ANGLE_RAD = 2.399963;

export function attractTarget(
	current: ViewportTransform,
	x: number,
	y: number,
	w: number,
	h: number,
	retargetIndex: number,
): ViewportTransform {
	const scale = clampZoom(
		Math.min(ATTRACT_MAX_SCALE, Math.max(ATTRACT_MIN_SCALE, current.scale)),
	);
	const a = retargetIndex * GOLDEN_ANGLE_RAD;
	return {
		scale,
		tx: w / 2 + Math.cos(a) * ATTRACT_DRIFT_PX - x * scale,
		ty: h / 2 + Math.sin(a) * ATTRACT_DRIFT_PX - y * scale,
	};
}
