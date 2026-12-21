import { type ActionCaption, formatActionCaption } from "./living-fx";
import { type ActorSnapshot, LivingPhysics } from "./living-physics";
import {
	type AgentExpression,
	LivingGraphModel,
	type LivingNode,
	type LivingNodeKind,
	type LivingStats,
} from "./living-graph-model";
import {
	BATCH_ALPHA_BUCKETS,
	batchBucketAlpha,
	type BatchPlan,
	BRANCH_BLOOM_PX,
	BRANCH_CORE_PX,
	BRANCH_TRUNK_BLOOM_PX,
	BRANCH_TRUNK_CORE_PX,
	bubbleTargetLabel,
	type LivingGraphMode,
	sortBatchPlan,
	type TrailDirty,
} from "./living-render";
import { monoFont, refreshCodeFamily } from "../../../lib/canvas-font";
import { DECISION_COLORS } from "../types";
import { type Decision } from "../../../core/types";
import { type EvalBurst } from "../../../core/eval-burst";
import {
	buildPaletteLayer,
	buildVerdictColors,
	GLOBE_HUE_SLOTS,
	type PaletteSpec,
	parseSurfaces,
	type Rgb,
} from "./living-palette";
import { type LivingIconKind, type LivingOsGlyph } from "./icons";
import { type ViewportTransform } from "./living-viewport";
import { resolveCssColor } from "../../bits";
import { toolGlyph } from "../effects";

export interface LivingTreeSpec {
	projectId: string;
	label: string;
	root?: string;
	files: readonly string[];
}

export const CAPTION_MIN_GAP_MS = 1_000;

export interface LivingGraphCanvasProps {
	bursts: readonly EvalBurst[];
	nowMs?: number;
	selectedNodeId?: string | null;
	onSelect(
		node: LivingNode | null,
		latestBurst: EvalBurst | null,
		anchor?: { x: number; y: number },
	): void;
	className?: string;
	reducedMotion?: boolean;
	defaultMode?: LivingGraphMode;
	paused?: boolean;
	feedSettled?: boolean;
	replaying?: boolean;
	trees?: readonly LivingTreeSpec[];
	onStats?(stats: LivingStats): void;
	minHeightPx?: number;
	hideHud?: boolean;
	hudSlot?: React.ReactNode;
	frameAll?: boolean;
	defaultAttract?: boolean;
	runPanel?: boolean;
}

export const MAX_DT_MS = 100;
export const ENGINE_MAX_DT_MS = 50;
export const PHYSICS_STEP_BUDGET_MS = 10;
export const MOTION_PROBE_MS = 100;
export const MOTION_SPEED_EPS_PX_S = 2;
export const MOTION_HOLD_MS = 300;
export const BLOOM_HOLD_MS = 500;
export const ATTRACT_FRAME_MS = 30;
export const REDUCED_IDLE_FRAME_MS = 600;
export const TRAIL_LIVE_ORGANIC_MS = 2000;
export const TRAIL_LIVE_LAYERED_MS = 4000;
export const GLOW_HOT_HEAT = 0.15;
export const GLOW_HOT_VITALITY = 0.5;
export const REDUCED_MOTION_FRAME_MS = 100;
export const TRAIL_FADE_ALPHA = 0.1;
export const TRAIL_FADE_MIN_ALPHA = 0.1;
export const TRAIL_RESIDUE_GAP_PX = 2;
export const EDGE_BOW = 0.06;
export const HIT_PAD_PX = 7;
export const LABEL_MAX_CHARS = 18;
export let LABEL_FONT = monoFont(11);
export const LABEL_PILL_H = 16;
export const LABEL_PILL_PAD_X = 5;
export const FS_MORE_MARK = "::fs-more::";

export const BEAM_DRAW_LIFE_MS = 900;
export const BEAM_STATIC_PROGRESS = 0.35;
export const ORGANIC_EDGE_BOW = 0.09;
export const REDUCED_SETTLE_FRAMES = 90;
export const REDUCED_SETTLE_DT_MS = 16;
export const REDUCED_SETTLE_MIN_GAP_MS = 1000;
export const CULL_PAD_PX = 48;
export const CULL_NODE_EXTRA_PX = 12;
export const GLOW_MIN_SCREEN_PX = 1.5;
export const OS_GLYPHS: readonly LivingOsGlyph[] = Object.freeze([
	"linux",
	"darwin",
	"windows",
	"unknown",
] as const);
export const OS_MIN_PX = 7;
export const OS_SIZE_SLOTS = 8;

export const BUBBLE_H = 18;
export const BUBBLE_PAD_X = 6;
export const BUBBLE_TAIL_H = 6;
export const BUBBLE_TAIL_W = 7;
export const BUBBLE_GAP_PX = 6;
export const BUBBLE_RADIUS_PX = 5;
export const BUBBLE_TEXT_CACHE_MAX = 192;
export let FLOAT_FONT = LABEL_FONT;
export let FLOAT_CRIT_FONT = monoFont(15, "bold");

export function refreshCanvasFonts(): void {
	refreshCodeFamily();
	const label = monoFont(11);
	if (label === LABEL_FONT) return;
	LABEL_FONT = label;
	FLOAT_FONT = label;
	FLOAT_CRIT_FONT = monoFont(15, "bold");
}
export const FLOAT_PAIR_GAP_PX = 7;

export const MODE_TOGGLES: ReadonlyArray<{
	mode: LivingGraphMode;
	label: string;
	aria: string;
}> = Object.freeze([
	{
		mode: "organic",
		label: "Organic",
		aria: "Layout: Organic — live physics view with actors and call beams",
	},
	{
		mode: "layered",
		label: "Layered",
		aria: "Layout: Layered — deterministic layered graph view",
	},
]);
export const SUMMARY_INTERVAL_MS = 1000;
export const LAYOUT_REFRESH_FRAMES = 30;
export const LIVING_IDLE_MS = 2000;
export const LABEL_WIDTH_CACHE_MAX = 4096;

export const ROOT_CLASS =
	"relative w-full h-full min-h-0 overflow-hidden rounded-sm border border-[var(--color-line-1)]";
export const ROOT_BG_ORGANIC = "var(--color-surface-0)";
export const ROOT_BG_LAYERED = "var(--color-surface-0)";
export const TOOLTIP_STYLE = Object.freeze({
	opacity: 0,
	transform: "translate3d(-9999px, -9999px, 0)",
});

export const WHEEL_ZOOM_SENSITIVITY = 0.0016;
export const DRAG_CLICK_THRESHOLD_PX = 4;
export const VIEWPORT_EASE_HALF_LIFE_MS = 180;
export const VIEWPORT_SNAP_SCALE_EPS = 0.002;
export const VIEWPORT_SNAP_PX_EPS = 0.15;
export const SEARCH_FIT_PADDING_PX = 56;
export const DIM_ALPHA_FACTOR = 0.16;

export const FOLLOW_STORAGE_KEY = "ssg:ui:living-follow:v1";
export const FOLLOW_RESUME_MS = 5000;

export const EMBED_FOLLOW_HUD_PAD_PX = 12;
export const EMBED_FOLLOW_MIN_SPAN = 160;

export const EMBED_TIGHT_MIN_SPAN = 48;
export const EMBED_TIGHT_HUD_PAD_PX = 8;

export interface EmbedBeamCandidate {
	readonly id: string;
	readonly beamStartedAt: number;
}

export function collectEmbedBeamCandidates(
	nodes: readonly LivingNode[],
	physics: LivingPhysics,
): EmbedBeamCandidate[] {
	const candidates: EmbedBeamCandidate[] = [];
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n || n.kind !== "agent") continue;
		const a = physics.actor(n.id);
		if (!a || !a.beam) continue;
		candidates.push({ id: n.id, beamStartedAt: a.beam.startedAt });
	}
	return candidates;
}

export function pickEmbedFollowAgent(candidates: readonly EmbedBeamCandidate[]): string | null {
	let best: EmbedBeamCandidate | null = null;
	for (const c of candidates) {
		if (!best || c.beamStartedAt > best.beamStartedAt) best = c;
	}
	return best?.id ?? null;
}

export function readStoredFollowEnabled(): boolean {
	if (typeof localStorage === "undefined") return true;
	try {
		return localStorage.getItem(FOLLOW_STORAGE_KEY) !== "0";
	} catch {
		return true;
	}
}

export function writeStoredFollowEnabled(enabled: boolean): void {
	if (typeof localStorage === "undefined") return;
	try {
		localStorage.setItem(FOLLOW_STORAGE_KEY, enabled ? "1" : "0");
	} catch {
	}
}

export function isFollowSuspended(lastUserInputAtMs: number, nowMs: number): boolean {
	return nowMs - lastUserInputAtMs < FOLLOW_RESUME_MS;
}

export function collectFollowPoints(
	nodes: readonly LivingNode[],
	physics: LivingPhysics,
): { x: number; y: number }[] {
	const points: { x: number; y: number }[] = [];
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n || n.kind !== "agent") continue;
		const a = physics.actor(n.id);
		if (!a) continue;
		points.push({ x: a.x, y: a.y });
		if (a.beam) {
			const target = physics.get(a.beam.to);
			if (target) points.push({ x: target.x, y: target.y });
		}
	}
	return points;
}

export function collectAllNodePoints(
	nodes: readonly LivingNode[],
	physics: LivingPhysics,
): { x: number; y: number }[] {
	const points: { x: number; y: number }[] = [];
	for (let i = 0; i < nodes.length; i++) {
		const n = nodes[i];
		if (!n) continue;
		const p = physics.get(n.id);
		if (p) points.push({ x: p.x, y: p.y });
	}
	return points;
}

export function collectAgentFollowPoints(
	actor: ActorSnapshot,
	physics: LivingPhysics,
): { x: number; y: number }[] {
	const points: { x: number; y: number }[] = [{ x: actor.x, y: actor.y }];
	if (actor.beam) {
		const target = physics.get(actor.beam.to);
		if (target) points.push({ x: target.x, y: target.y });
	}
	return points;
}

export type FollowAgentId = string | null;

export function nextFollowAgentOnClick(
	prev: FollowAgentId,
	hit: Pick<LivingNode, "id" | "kind"> | null,
): FollowAgentId {
	if (!hit) return null;
	if (hit.kind === "agent") return hit.id;
	return prev;
}

export function nextFollowAgentOnDespawn(
	current: FollowAgentId,
	actorExists: boolean,
): FollowAgentId {
	return actorExists ? current : null;
}

export function shouldRunFollowCamera(
	organic: boolean,
	followEnabled: boolean,
	lastUserInputAtMs: number,
	nowMs: number,
): boolean {
	return organic && followEnabled && !isFollowSuspended(lastUserInputAtMs, nowMs);
}

export const KIND_TOGGLES: ReadonlyArray<{
	kind: LivingNodeKind;
	label: string;
}> = Object.freeze([
	{ kind: "agent", label: "agents" },
	{ kind: "host", label: "machines" },
	{ kind: "tool", label: "tools" },
	{ kind: "fs", label: "files" },
	{ kind: "net", label: "hosts" },
	{ kind: "rule", label: "rules" },
]);

export const ORGANIC_KIND_TOGGLES: ReadonlyArray<{
	kind: LivingNodeKind;
	label: string;
}> = Object.freeze([
	{ kind: "agent", label: "agents" },
	{ kind: "fs", label: "files" },
]);

export const LOD_TAILS_MAX_ORGANISMS = 140;
export const LOD_LABELS_MAX_NODES = 120;
export const LOD_HALO_MAX_NODES = 180;

export const ICON_KINDS: readonly LivingIconKind[] = Object.freeze([
	"agent",
	"tool",
	"dir",
	"file",
	"net",
	"rule",
	"host",
] as const);
export const HOST_CLASS_IDX = 6;
export const TOOL_CLASS_IDX = 1;
export const ICON_MIN_PX = 11;
export const ICON_SIZE_SLOTS = 22;
export const GLOBE_SLOT_CACHE_MAX = 512;
export const GLOBE_COLOR_BASE = 4;
export const ICON_COLOR_SLOTS = GLOBE_COLOR_BASE + GLOBE_HUE_SLOTS;

export const GLOW_HUE_SLOTS = 24;
export const GLOW_RADIUS_SLOTS = 34;
export const TAIL_BATCH_HUES: readonly number[] = Object.freeze([142, 4, 38, 217, 271, 220, 190]);
export const AMBIENT_BATCH = 6;

export interface BubbleSlot {
	agentId: string;
	text: string;
	w: number;
	tipX: number;
	tipY: number;
	alpha: number;
	scale: number;
	color: string;
	blocked: boolean;
}

export interface BubbleTextEntry {
	sinceMs: number;
	text: string;
	textW: number;
}

export interface Palette {
	fg: string;
	dim: string;
	line: string;
	accent: string;
	deny: string;
	ask: string;
	ok: string;
	disc: string;
	pill: string;
	classColors: [string, string, string, string, string, string, string];
	tailColors: string[];
	verdict: Readonly<Record<Decision, string>>;
	allowText: string;
	globeColors: string[];
	glowSat: number;
	spec: PaletteSpec;
}

export function isLightScheme(): boolean {
	if (typeof document === "undefined" || typeof getComputedStyle !== "function") {
		return false;
	}
	try {
		const scheme = getComputedStyle(document.documentElement)
			.getPropertyValue("color-scheme")
			.trim();
		if (scheme === "light") return true;
		if (scheme === "dark") return false;
		return typeof matchMedia === "function" && !matchMedia("(prefers-color-scheme: dark)").matches;
	} catch {
		return false;
	}
}

function readCanvasSurfaces(): readonly Rgb[] | undefined {
	return parseSurfaces(
		resolveCssColor("var(--color-surface-0)", ""),
		resolveCssColor("var(--color-surface-1)", ""),
	);
}

export function readPalette(baseSpec: PaletteSpec): Palette {
	refreshCanvasFonts();
	const spec: PaletteSpec = {
		...baseSpec,
		light: isLightScheme(),
		surfaces: readCanvasSurfaces(),
	};
	const fg = resolveCssColor("var(--color-fg-1)", "#e5e7eb");
	const dim = resolveCssColor("var(--color-fg-3)", "#9ca3af");
	const line = resolveCssColor("var(--color-line-1)", "#334155");
	const accent = resolveCssColor("var(--color-brand)", "#FF0000");
	const deny = resolveCssColor("var(--color-hig-red)", "#ef4444");
	const ask = resolveCssColor("var(--color-hig-orange)", "#ff9f0a");
	const ok = resolveCssColor("var(--color-hig-green)", "#34c759");
	const baseClassColors: [string, string, string, string, string, string, string] = [
		accent,
		resolveCssColor("var(--color-hig-cyan)", "#32ade6"),
		resolveCssColor("var(--color-hig-blue)", "#3f74c9"),
		dim,
		resolveCssColor("var(--color-hig-mint)", "#00c7be"),
		resolveCssColor("var(--color-hig-purple)", "#af52de"),
		resolveCssColor("var(--color-hig-teal)", "#5ac8fa"),
	];
	const layer = buildPaletteLayer(
		spec,
		{ accent, line, ok, classColors: baseClassColors, fg },
		TAIL_BATCH_HUES,
	);
	const classColors: [string, string, string, string, string, string, string] = [
		layer.classColors[0] ?? accent,
		layer.classColors[1] ?? baseClassColors[1],
		layer.classColors[2] ?? baseClassColors[2],
		layer.classColors[3] ?? dim,
		layer.classColors[4] ?? baseClassColors[4],
		layer.classColors[5] ?? baseClassColors[5],
		layer.classColors[6] ?? baseClassColors[6],
	];
	return {
		fg,
		dim,
		line: layer.line,
		accent: layer.accent,
		deny,
		ask,
		ok,
		disc: resolveCssColor("var(--color-surface-1)", "#101722"),
		pill: resolveCssColor("var(--color-surface-0)", "#0a0f16"),
		classColors,
		tailColors: layer.tailColors,
		verdict: buildVerdictColors(spec, layer, {
			allow: resolveCssColor("var(--color-decision-allow)", DECISION_COLORS.allow),
			block: resolveCssColor("var(--color-decision-block)", DECISION_COLORS.block),
			ask: resolveCssColor("var(--color-decision-ask)", DECISION_COLORS.ask),
			force: resolveCssColor("var(--color-decision-force)", DECISION_COLORS.force),
			log: resolveCssColor("var(--color-decision-log)", DECISION_COLORS.log),
			shadow: resolveCssColor("var(--color-decision-shadow)", DECISION_COLORS.shadow),
		}),
		allowText: layer.accentText,
		globeColors: layer.globeColors,
		glowSat: layer.glowSat,
		spec,
	};
}

export function captionForSpawn(
	model: LivingGraphModel,
	ev: { path: readonly string[]; decision: Decision; atMs: number },
): ActionCaption | null {
	const agentId = ev.path[0];
	if (!agentId) return null;
	const second = nodeAtPath(model, ev.path[1]);
	if (second && second.kind === "tool") {
		const third = nodeAtPath(model, ev.path[2]);
		return formatActionCaption(second.label, third?.label, ev.decision);
	}
	return organicCaption(model, ev, agentId, second);
}

export function nodeAtPath(
	model: LivingGraphModel,
	id: string | undefined,
): LivingNode | undefined {
	return id !== undefined ? model.nodeById(id) : undefined;
}

export function organicCaption(
	model: LivingGraphModel,
	ev: { decision: Decision; atMs: number },
	agentId: string,
	second: LivingNode | undefined,
): ActionCaption | null {
	const expression = model.agentExpressions(ev.atMs).find((e) => e.agentId === agentId);
	if (!expression) return null;
	const target =
		second ?? (expression.targetId !== undefined ? model.nodeById(expression.targetId) : undefined);
	return formatActionCaption(expression.toolLabel, target?.label, ev.decision);
}

export function captionDotColor(decision: Decision): string {
	if (decision === "block" || decision === "force") return "var(--ds-decision-block)";
	if (decision === "ask") return "var(--ds-decision-ask)";
	if (decision === "allow") return "var(--color-decision-allow)";
	return "var(--color-fg-3)";
}

export function keepsDecisionHue(decision: Decision | undefined): boolean {
	return decision === "block" || decision === "ask";
}

export function decisionColorSlot(node: LivingNode): number {
	if (node.lastDecision === "block" || node.lastDecision === "force") return 1;
	if (node.lastDecision === "ask") return 2;
	return 0;
}

export function leafDotColor(palette: Palette, slot: number, classIdx: number): string {
	if (slot === 1) return palette.deny;
	if (slot === 2) return palette.ask;
	if (slot === 3) return palette.accent;
	return palette.classColors[classIdx] ?? palette.fg;
}

export function newBubbleSlot(): BubbleSlot {
	return {
		agentId: "",
		text: "",
		w: 0,
		tipX: 0,
		tipY: 0,
		alpha: 0,
		scale: 1,
		color: "",
		blocked: false,
	};
}

export function bubbleTextFor(e: AgentExpression, targetPath: string | undefined): string {
	const head = `${toolGlyph(e.tool)} ${e.toolLabel}`;
	const target = bubbleTargetLabel(targetPath);
	return target.length > 0 ? `${head} › ${target}` : head;
}

export function bubbleColorFor(palette: Palette, decision: Decision): string {
	if (decision === "block" || decision === "force") return palette.deny;
	if (decision === "ask") return palette.ask;
	return palette.allowText;
}

export function tailBatchOf(kind: string, decision: string): number {
	if (kind === "ambient") return AMBIENT_BATCH;
	switch (decision) {
		case "allow":
			return 0;
		case "block":
			return 1;
		case "ask":
			return 2;
		case "log":
			return 3;
		case "force":
			return 4;
		default:
			return 5;
	}
}

export function truncateLabel(label: string): string {
	if (label.length <= LABEL_MAX_CHARS) return label;
	return `${label.slice(0, LABEL_MAX_CHARS - 1)}…`;
}

export function prefersReducedMotion(): boolean {
	if (typeof window === "undefined" || !window.matchMedia) return false;
	return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

export function applyWorldTransform(
	ctx: CanvasRenderingContext2D,
	dpr: number,
	vp: ViewportTransform,
): void {
	ctx.setTransform(dpr * vp.scale, 0, 0, dpr * vp.scale, dpr * vp.tx, dpr * vp.ty);
}

export function applyTrailWorldTransform(
	tctx: CanvasRenderingContext2D,
	trail: HTMLCanvasElement,
	w: number,
	h: number,
	vp: ViewportTransform,
): void {
	const kx = trail.width / w;
	const ky = trail.height / h;
	tctx.setTransform(kx * vp.scale, 0, 0, ky * vp.scale, kx * vp.tx, ky * vp.ty);
}

export const TRAIL_PIXELS = new Int32Array(4);

export function trailPixelBox(
	box: Float64Array,
	trail: HTMLCanvasElement,
	w: number,
	h: number,
): boolean {
	const kx = trail.width / w;
	const ky = trail.height / h;
	const x0 = Math.max(0, Math.floor((box[0] as number) * kx) - 1);
	const y0 = Math.max(0, Math.floor((box[1] as number) * ky) - 1);
	const x1 = Math.min(trail.width, Math.ceil((box[2] as number) * kx) + 1);
	const y1 = Math.min(trail.height, Math.ceil((box[3] as number) * ky) + 1);
	if (!(x1 > x0) || !(y1 > y0)) return false;
	TRAIL_PIXELS[0] = x0;
	TRAIL_PIXELS[1] = y0;
	TRAIL_PIXELS[2] = x1;
	TRAIL_PIXELS[3] = y1;
	return true;
}

export function trailBoxesNear(a: Float64Array, b: Float64Array, gap: number): boolean {
	return (
		(a[0] as number) < (b[2] as number) + gap &&
		(b[0] as number) < (a[2] as number) + gap &&
		(a[1] as number) < (b[3] as number) + gap &&
		(b[1] as number) < (a[3] as number) + gap
	);
}

export function clearTrailResidue(
	tctx: CanvasRenderingContext2D,
	trail: HTMLCanvasElement,
	dirty: TrailDirty,
	live: Float64Array | null,
	w: number,
	h: number,
): void {
	const p = dirty.pending;
	if (!((p[2] as number) > (p[0] as number))) return;
	if (live && trailBoxesNear(p, live, TRAIL_RESIDUE_GAP_PX)) return;
	if (trailPixelBox(p, trail, w, h)) {
		tctx.setTransform(1, 0, 0, 1, 0, 0);
		tctx.clearRect(
			TRAIL_PIXELS[0] as number,
			TRAIL_PIXELS[1] as number,
			(TRAIL_PIXELS[2] as number) - (TRAIL_PIXELS[0] as number),
			(TRAIL_PIXELS[3] as number) - (TRAIL_PIXELS[1] as number),
		);
	}
	p.fill(0);
}

export function fadeTrailBox(
	tctx: CanvasRenderingContext2D,
	trail: HTMLCanvasElement,
	box: Float64Array,
	w: number,
	h: number,
	alpha: number,
): void {
	if (!trailPixelBox(box, trail, w, h)) return;
	tctx.setTransform(1, 0, 0, 1, 0, 0);
	tctx.globalCompositeOperation = "destination-out";
	tctx.globalAlpha = alpha;
	tctx.fillStyle = "#000";
	tctx.fillRect(
		TRAIL_PIXELS[0] as number,
		TRAIL_PIXELS[1] as number,
		(TRAIL_PIXELS[2] as number) - (TRAIL_PIXELS[0] as number),
		(TRAIL_PIXELS[3] as number) - (TRAIL_PIXELS[1] as number),
	);
}

export function blitTrailBox(
	ctx: CanvasRenderingContext2D,
	trail: HTMLCanvasElement,
	box: Float64Array,
	w: number,
	h: number,
): void {
	if (!trailPixelBox(box, trail, w, h)) return;
	const kx = trail.width / w;
	const ky = trail.height / h;
	const sx = TRAIL_PIXELS[0] as number;
	const sy = TRAIL_PIXELS[1] as number;
	const sw = (TRAIL_PIXELS[2] as number) - sx;
	const sh = (TRAIL_PIXELS[3] as number) - sy;
	ctx.globalCompositeOperation = "lighter";
	ctx.drawImage(trail, sx, sy, sw, sh, sx / kx, sy / ky, sw / kx, sh / ky);
	ctx.globalCompositeOperation = "source-over";
}

export const BRANCH_ALPHA_MAX = 0.5;
export const BATCH_MIN_ALPHA = 0.004;

export function flushBranchBatch(
	ctx: CanvasRenderingContext2D,
	plan: BatchPlan,
	palette: Palette,
	bloom: boolean,
): void {
	if (plan.n === 0) return;
	sortBatchPlan(plan);
	const { start } = plan;
	const keys = 2 * BATCH_ALPHA_BUCKETS;
	for (let key = 0; key < keys; key++) {
		const from = start[key] as number;
		const to = start[key + 1] as number;
		if (to <= from) continue;
		const trunk = key >= BATCH_ALPHA_BUCKETS;
		const alpha = batchBucketAlpha(key % BATCH_ALPHA_BUCKETS, BRANCH_ALPHA_MAX);
		if (alpha <= BATCH_MIN_ALPHA) continue;
		traceBranchGroup(ctx, plan, from, to);
		strokeBranchGroup(ctx, palette, trunk, alpha, bloom);
	}
}

export function strokeBranchGroup(
	ctx: CanvasRenderingContext2D,
	palette: Palette,
	trunk: boolean,
	alpha: number,
	bloom: boolean,
): void {
	ctx.strokeStyle = palette.classColors[trunk ? HOST_CLASS_IDX : TOOL_CLASS_IDX] ?? palette.line;
	if (bloom || trunk) {
		ctx.globalAlpha = alpha * 0.4;
		ctx.lineWidth = trunk ? BRANCH_TRUNK_BLOOM_PX : BRANCH_BLOOM_PX;
		ctx.stroke();
	}
	ctx.globalAlpha = alpha;
	ctx.lineWidth = trunk ? BRANCH_TRUNK_CORE_PX : BRANCH_CORE_PX;
	ctx.stroke();
}

export function traceBranchGroup(
	ctx: CanvasRenderingContext2D,
	plan: BatchPlan,
	from: number,
	to: number,
): void {
	const { order, vals } = plan;
	ctx.beginPath();
	for (let j = from; j < to; j++) {
		const o = (order[j] as number) * 4;
		const ax = vals[o] as number;
		const ay = vals[o + 1] as number;
		const bx = vals[o + 2] as number;
		const by = vals[o + 3] as number;
		ctx.moveTo(ax, ay);
		ctx.quadraticCurveTo(
			(ax + bx) / 2 - (by - ay) * ORGANIC_EDGE_BOW,
			(ay + by) / 2 + (bx - ax) * ORGANIC_EDGE_BOW,
			bx,
			by,
		);
	}
}

export function flushDotBatch(ctx: CanvasRenderingContext2D, plan: BatchPlan): void {
	if (plan.n === 0) return;
	sortBatchPlan(plan);
	const { start, order, vals, colors } = plan;
	const keys = colors.length * BATCH_ALPHA_BUCKETS;
	for (let key = 0; key < keys; key++) {
		const from = start[key] as number;
		const to = start[key + 1] as number;
		if (to <= from) continue;
		const alpha = batchBucketAlpha(key % BATCH_ALPHA_BUCKETS, 1);
		if (alpha <= BATCH_MIN_ALPHA) continue;
		ctx.beginPath();
		for (let j = from; j < to; j++) {
			const o = (order[j] as number) * 4;
			const x = vals[o] as number;
			const y = vals[o + 1] as number;
			const r = vals[o + 2] as number;
			ctx.moveTo(x + r, y);
			ctx.arc(x, y, r, 0, Math.PI * 2);
		}
		ctx.fillStyle = colors[(key / BATCH_ALPHA_BUCKETS) | 0] as string;
		ctx.globalAlpha = alpha;
		ctx.fill();
	}
}

export interface LivingCanvasResolvedProps
	extends Omit<
		LivingGraphCanvasProps,
		"feedSettled" | "defaultAttract" | "minHeightPx" | "hideHud" | "frameAll"
	> {
	feedSettled: boolean;
	defaultAttract: boolean;
	minHeightPx: number;
	hideHud: boolean;
	frameAll: boolean;
}

export function resolveCanvasProps(props: LivingGraphCanvasProps): LivingCanvasResolvedProps {
	return {
		...props,
		feedSettled: props.feedSettled === undefined ? true : props.feedSettled,
		defaultAttract: props.defaultAttract === undefined ? false : props.defaultAttract,
		minHeightPx: props.minHeightPx === undefined ? 320 : props.minHeightPx,
		hideHud: props.hideHud === undefined ? false : props.hideHud,
		frameAll: props.frameAll === undefined ? false : props.frameAll,
	};
}
