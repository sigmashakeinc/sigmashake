import type { Decision } from "../../core/types";
import type { EvalBurst } from "../../core/eval-burst";

export function sessionKeyOf(burst: EvalBurst): string {
	return `${burst.client}:${burst.agent_id ?? "solo"}`;
}

const CLIENT_DISPLAY_NAMES: Readonly<Record<string, string>> = Object.freeze({
	"claude-code": "Claude Code",
	cursor: "Cursor",
	windsurf: "Windsurf",
	aider: "Aider",
	antigravity: "Antigravity",
	copilot: "GitHub Copilot",
	nemoclaw: "NemoClaw",
	replit: "Replit",
	STRIKE: "STRIKE",
});

export function agentDisplayLabel(sessionKey: string): string {
	const idx = sessionKey.indexOf(":");
	if (idx < 0) return sessionKey;
	const client = sessionKey.slice(0, idx);
	const agentId = sessionKey.slice(idx + 1);
	const display = CLIENT_DISPLAY_NAMES[client];
	if (!display) return sessionKey;
	return agentId === "solo" ? display : `${display} · ${agentId}`;
}

export interface GraphNode {
	id: string;
	burst: EvalBurst;
	ts_ms: number;
	session: string;

	x: number;
	y: number;
	vx: number;
	vy: number;
	age: number;
	exitingAt?: number;
	slotR?: number;
	slotPhi?: number;
	tx?: number;
	ty?: number;
	displayedRadius?: number;
}

export interface GraphEdge {
	source: string;
	target: string;
	kind: "session" | "causal";
}

export type PlayMode = "live" | "paused" | "scrubbing";

export interface PlaybackState {
	mode: PlayMode;
	playhead_ms: number;
	window_ms: number;
}

export interface GraphStreamSnapshot {
	bursts: readonly EvalBurst[];
	playback: PlaybackState;
	oldest_known_ms: number;
	newest_known_ms: number;
	loading_backfill: boolean;
}

export const DECISION_COLORS: Readonly<Record<Decision, string>> =
	Object.freeze({
		allow: "#22c55e",
		block: "#ef4444",
		ask: "#ff9f0a",
		log: "#a855f7",
		force: "#60a5fa",
		shadow: "#6b7280",
	});

export const DEFAULT_WINDOW_MS = 120_000;

export const BACKFILL_LOOKBACK_MS = 5 * 60_000;

export const EXIT_FADE_MS = 1200;

export const MAX_NODES_PER_SESSION = 200;

export const PANEL_SPIRAL_CAP = 24;

export const MAX_SLOT_HOP_PX = 40;

export const STALE_SESSION_MS = 30 * 60_000;

export const MAX_VISIBLE_SESSIONS = 12;

export const NODE_RADIUS_BASE = 6;

export const NODE_RADIUS_MIN = 4;

export const NODE_RADIUS_MAX = 16;

export const NODE_RADIUS_TOKEN_FLOOR = 50;

export const NODE_RADIUS_LOG_SCALE = 1.4;

export function nodeRadiusForBurst(burst: EvalBurst): number {
	const inTok = burst.input_tokens ?? 0;
	const outTok = burst.output_tokens ?? 0;
	const total = inTok + outTok;
	if (total <= 0) return NODE_RADIUS_BASE;
	const bonus =
		Math.log2(1 + total / NODE_RADIUS_TOKEN_FLOOR) * NODE_RADIUS_LOG_SCALE;
	const r = NODE_RADIUS_BASE + bonus;
	if (r < NODE_RADIUS_MIN) return NODE_RADIUS_MIN;
	if (r > NODE_RADIUS_MAX) return NODE_RADIUS_MAX;
	return r;
}

export function nodeHeatForBurst(burst: EvalBurst): number {
	const inTok = burst.input_tokens ?? 0;
	const outTok = burst.output_tokens ?? 0;
	const total = inTok + outTok;
	if (total <= 0) return 0;
	const bonus =
		Math.log2(1 + total / NODE_RADIUS_TOKEN_FLOOR) * NODE_RADIUS_LOG_SCALE;
	const range = NODE_RADIUS_MAX - NODE_RADIUS_BASE;
	if (range <= 0) return 0;
	const h = bonus / range;
	if (h <= 0) return 0;
	if (h >= 1) return 1;
	return h;
}

export const TOKEN_INPUT_COLOR = "#38bdf8";

export const TOKEN_OUTPUT_COLOR = "#ff9f0a";

export const BLEND_TOKEN_TINT = 0.45;

function radiusForTokens(tokens: number): number {
	if (tokens <= 0) return NODE_RADIUS_MIN;
	const bonus =
		Math.log2(1 + tokens / NODE_RADIUS_TOKEN_FLOOR) * NODE_RADIUS_LOG_SCALE;
	const r = NODE_RADIUS_BASE + bonus;
	if (r < NODE_RADIUS_MIN) return NODE_RADIUS_MIN;
	if (r > NODE_RADIUS_MAX) return NODE_RADIUS_MAX;
	return r;
}

export function nodeRadiusForInputTokens(burst: EvalBurst): number {
	return radiusForTokens(burst.input_tokens ?? 0);
}

export function nodeRadiusForOutputTokens(burst: EvalBurst): number {
	return radiusForTokens(burst.output_tokens ?? 0);
}

export function nodeHasTokenSplit(burst: EvalBurst): boolean {
	return (burst.input_tokens ?? 0) > 0 || (burst.output_tokens ?? 0) > 0;
}

export function blendColor(a: string, b: string, t: number): string {
	if (t <= 0) return a;
	if (t >= 1) return b;
	const ca = parseHex6(a);
	const cb = parseHex6(b);
	if (ca === null || cb === null) return a;
	const [ar, ag, ab] = ca;
	const [br, bg, bb] = cb;
	const r = Math.round(ar + (br - ar) * t);
	const g = Math.round(ag + (bg - ag) * t);
	const bch = Math.round(ab + (bb - ab) * t);
	return `#${hexByte(r)}${hexByte(g)}${hexByte(bch)}`;
}

function hexByte(n: number): string {
	return (n < 0 ? 0 : n > 255 ? 255 : n).toString(16).padStart(2, "0");
}

function parseHex6(color: string): [number, number, number] | null {
	const strip = color.startsWith("#") ? color.slice(1) : color;
	if (strip.length !== 6) return null;
	const r = parseInt(strip.slice(0, 2), 16);
	const g = parseInt(strip.slice(2, 4), 16);
	const b = parseInt(strip.slice(4, 6), 16);
	if (Number.isNaN(r) || Number.isNaN(g) || Number.isNaN(b)) return null;
	return [r, g, b];
}

export function tokenSplitColors(decisionColor: string): {
	input: string;
	output: string;
} {
	return {
		input: blendColor(decisionColor, TOKEN_INPUT_COLOR, BLEND_TOKEN_TINT),
		output: blendColor(decisionColor, TOKEN_OUTPUT_COLOR, BLEND_TOKEN_TINT),
	};
}

export function formatTokenCount(n: number): string {
	if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
	if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
	return String(Math.round(n));
}

export function nodeColorForHeat(hex: string, heat: number): string {
	if (heat <= 0) return hex;
	const stripped = hex.startsWith("#") ? hex.slice(1) : hex;
	if (stripped.length !== 6) return hex;
	const r = parseInt(stripped.slice(0, 2), 16);
	const g = parseInt(stripped.slice(2, 4), 16);
	const b = parseInt(stripped.slice(4, 6), 16);
	if (Number.isNaN(r) || Number.isNaN(g) || Number.isNaN(b)) return hex;
	const max = Math.max(r, g, b);
	if (max === 0) return hex;
	const t = heat > 1 ? 1 : heat;
	const headroom = (255 - max) * t;
	const r2 = Math.round(r + headroom * (r / max));
	const g2 = Math.round(g + headroom * (g / max));
	const b2 = Math.round(b + headroom * (b / max));
	const pad = (n: number): string =>
		(n < 0 ? 0 : n > 255 ? 255 : n).toString(16).padStart(2, "0");
	return `#${pad(r2)}${pad(g2)}${pad(b2)}`;
}
