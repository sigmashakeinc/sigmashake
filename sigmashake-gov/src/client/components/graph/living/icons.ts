import type { LivingNode, LivingNodeKind } from "./living-graph-model";

export type LivingIconKind =
	| "agent"
	| "tool"
	| "dir"
	| "file"
	| "net"
	| "rule"
	| "host";

export type LivingOsGlyph = "linux" | "darwin" | "windows" | "unknown";

export const LIVING_ICON_PATHS: Readonly<
	Record<LivingIconKind, readonly string[]>
> = Object.freeze({
	agent: Object.freeze([
		"M12 8V5.5",
		"M10.6 3.6a1.4 1.4 0 1 0 2.8 0 1.4 1.4 0 1 0-2.8 0",
		"M6 8h12a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2z",
		"M9 12.5v2",
		"M15 12.5v2",
		"M2 13.5h2",
		"M20 13.5h2",
	]),
	tool: Object.freeze([
		"M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z",
	]),
	dir: Object.freeze([
		"M4 20a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2z",
	]),
	file: Object.freeze([
		"M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7z",
		"M14 2v5h5",
	]),
	net: Object.freeze([
		"M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20z",
		"M2.5 12h19",
		"M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z",
	]),
	rule: Object.freeze([
		"M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z",
	]),
	host: Object.freeze([
		"M4 4h16a1 1 0 0 1 1 1v4a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1z",
		"M4 14h16a1 1 0 0 1 1 1v4a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-4a1 1 0 0 1 1-1z",
		"M6.75 7h.01",
		"M6.75 17h.01",
	]),
});

export const LIVING_OS_PATHS: Readonly<
	Record<LivingOsGlyph, readonly string[]>
> = Object.freeze({
	linux: Object.freeze(["M12 3.5 21 20H3z"]),
	darwin: Object.freeze(["M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z"]),
	windows: Object.freeze([
		"M4 4h7v7H4z",
		"M13 4h7v7h-7z",
		"M4 13h7v7H4z",
		"M13 13h7v7h-7z",
	]),
	unknown: Object.freeze(["M12 3 21 12l-9 9-9-9z"]),
});

export function osGlyphFor(os: string | undefined): LivingOsGlyph {
	if (!os) return "unknown";
	const v = os.trim().toLowerCase();
	if (v.length === 0) return "unknown";
	if (includesAny(v, DARWIN_HINTS)) return "darwin";
	if (v.includes("win")) return "windows";
	if (includesAny(v, LINUX_HINTS)) return "linux";
	return "unknown";
}

const DARWIN_HINTS: readonly string[] = ["darwin", "mac", "osx"];
const LINUX_HINTS: readonly string[] = [
	"linux",
	"ubuntu",
	"debian",
	"fedora",
	"arch",
	"pop",
];

function includesAny(text: string, hints: readonly string[]): boolean {
	return hints.some((h) => text.includes(h));
}

export const LIVING_ICON_LABELS: Readonly<Record<LivingIconKind, string>> =
	Object.freeze({
		agent: "agent",
		tool: "tool",
		dir: "directory",
		file: "file",
		net: "host",
		rule: "rule",
		host: "host machine",
	});

export function iconKindFor(
	node: Pick<LivingNode, "kind" | "meta">,
	hasChildren: boolean,
): LivingIconKind {
	switch (node.kind) {
		case "agent":
			return "agent";
		case "tool":
			return "tool";
		case "net":
			return "net";
		case "rule":
			return "rule";
		case "host":
			return "host";
		case "fs":
			if (hasChildren) return "dir";
			return node.meta?.["kind"] === "overflow" ? "dir" : "file";
	}
}

export const LIVING_NODE_KINDS: readonly LivingNodeKind[] = Object.freeze([
	"agent",
	"tool",
	"fs",
	"net",
	"rule",
	"host",
] as const);

const ICON_CACHE_MAX = 96;
const GLOW_CACHE_MAX = 64;
const ICON_GRID = 24;
const ICON_STROKE_GRID_PX = 1.9;
export const GLOW_DEFAULT_SAT = 95;
export const GLOW_HUE_BUCKETS = 24;

const _iconCache = new Map<string, HTMLCanvasElement>();
const _glowCache = new Map<string, HTMLCanvasElement>();
const _path2dCache = new Map<string, Path2D>();

function putBounded(
	cache: Map<string, HTMLCanvasElement>,
	key: string,
	value: HTMLCanvasElement,
	max: number,
): void {
	if (cache.size >= max) {
		const oldest = cache.keys().next().value;
		if (oldest !== undefined) cache.delete(oldest);
	}
	cache.set(key, value);
}

function makeCanvas(w: number, h: number): HTMLCanvasElement | null {
	if (typeof document === "undefined") return null;
	const c = document.createElement("canvas");
	c.width = Math.max(1, Math.ceil(w));
	c.height = Math.max(1, Math.ceil(h));
	return c;
}

function pathFor(d: string): Path2D | null {
	if (typeof Path2D === "undefined") return null;
	const hit = _path2dCache.get(d);
	if (hit) return hit;
	const p = new Path2D(d);
	_path2dCache.set(d, p);
	return p;
}

export function getIconSprite(
	kind: LivingIconKind,
	sizePx: number,
	color: string,
	dpr: number,
): HTMLCanvasElement | null {
	const size = Math.max(6, Math.round(sizePx));
	const scale = Math.max(1, Math.min(3, dpr));
	const key = `${kind}|${size}|${color}|${scale}`;
	const hit = _iconCache.get(key);
	if (hit) return hit;

	const canvas = makeCanvas(size * scale, size * scale);
	if (!canvas) return null;
	const ctx = canvas.getContext("2d");
	if (!ctx) return null;

	const k = (size * scale) / ICON_GRID;
	ctx.scale(k, k);
	ctx.strokeStyle = color;
	ctx.lineWidth = ICON_STROKE_GRID_PX;
	ctx.lineCap = "round";
	ctx.lineJoin = "round";
	for (const d of LIVING_ICON_PATHS[kind]) {
		const p = pathFor(d);
		if (p) ctx.stroke(p);
	}
	putBounded(_iconCache, key, canvas, ICON_CACHE_MAX);
	return canvas;
}

export function bucketHue(hueDeg: number): number {
	const step = 360 / GLOW_HUE_BUCKETS;
	const norm = ((hueDeg % 360) + 360) % 360;
	return Math.round(Math.floor(norm / step) * step);
}

export function getGlowSprite(
	hueDeg: number,
	radiusPx: number,
	satPct: number = GLOW_DEFAULT_SAT,
): HTMLCanvasElement | null {
	const r = Math.max(2, Math.round(radiusPx));
	const hue = bucketHue(hueDeg);
	const sat = Math.max(0, Math.min(100, Math.round(satPct)));
	const key = sat === GLOW_DEFAULT_SAT ? `${hue}|${r}` : `${hue}|${r}|${sat}`;
	const hit = _glowCache.get(key);
	if (hit) return hit;

	const d = r * 2;
	const canvas = makeCanvas(d, d);
	if (!canvas) return null;
	const ctx = canvas.getContext("2d");
	if (!ctx) return null;

	const grad = ctx.createRadialGradient(r, r, 0, r, r, r);
	grad.addColorStop(0, `hsla(${hue}, ${sat}%, 72%, 0.95)`);
	grad.addColorStop(0.35, `hsla(${hue}, ${sat}%, 62%, 0.45)`);
	grad.addColorStop(1, `hsla(${hue}, ${sat}%, 55%, 0)`);
	ctx.fillStyle = grad;
	ctx.fillRect(0, 0, d, d);
	putBounded(_glowCache, key, canvas, GLOW_CACHE_MAX);
	return canvas;
}

export function getBadgeSprite(
	kind: LivingIconKind,
	sizePx: number,
	ringColor: string,
	iconColor: string,
	discFill: string,
	dpr: number,
): HTMLCanvasElement | null {
	const size = Math.max(10, Math.round(sizePx));
	const scale = Math.max(1, Math.min(3, dpr));
	const key = `b|${kind}|${size}|${ringColor}|${iconColor}|${discFill}|${scale}`;
	const hit = _iconCache.get(key);
	if (hit) return hit;

	const d = size * scale;
	const canvas = makeCanvas(d, d);
	if (!canvas) return null;
	const ctx = canvas.getContext("2d");
	if (!ctx) return null;

	const c = d / 2;
	const ringW = Math.max(1, scale);
	const radius = c - ringW;
	ctx.beginPath();
	ctx.arc(c, c, radius, 0, Math.PI * 2);
	ctx.fillStyle = discFill;
	ctx.fill();
	ctx.lineWidth = ringW;
	ctx.strokeStyle = ringColor;
	ctx.stroke();

	const iconPx = size * 0.54;
	const k = (iconPx * scale) / ICON_GRID;
	ctx.translate(c - (iconPx * scale) / 2, c - (iconPx * scale) / 2);
	ctx.scale(k, k);
	ctx.strokeStyle = iconColor;
	ctx.lineWidth = ICON_STROKE_GRID_PX;
	ctx.lineCap = "round";
	ctx.lineJoin = "round";
	for (const p of LIVING_ICON_PATHS[kind]) {
		const path = pathFor(p);
		if (path) ctx.stroke(path);
	}
	ctx.setTransform(1, 0, 0, 1, 0, 0);
	putBounded(_iconCache, key, canvas, ICON_CACHE_MAX);
	return canvas;
}

export function getOsBadgeSprite(
	glyph: LivingOsGlyph,
	sizePx: number,
	color: string,
	dpr: number,
): HTMLCanvasElement | null {
	const size = Math.max(6, Math.round(sizePx));
	const scale = Math.max(1, Math.min(3, dpr));
	const key = `o|${glyph}|${size}|${color}|${scale}`;
	const hit = _iconCache.get(key);
	if (hit) return hit;

	const canvas = makeCanvas(size * scale, size * scale);
	if (!canvas) return null;
	const ctx = canvas.getContext("2d");
	if (!ctx) return null;

	const k = (size * scale) / ICON_GRID;
	ctx.scale(k, k);
	ctx.strokeStyle = color;
	ctx.lineWidth = ICON_STROKE_GRID_PX * 1.5;
	ctx.lineCap = "round";
	ctx.lineJoin = "round";
	for (const d of LIVING_OS_PATHS[glyph]) {
		const path = pathFor(d);
		if (path) ctx.stroke(path);
	}
	putBounded(_iconCache, key, canvas, ICON_CACHE_MAX);
	return canvas;
}

export function clearLivingSpriteCaches(): void {
	_iconCache.clear();
	_glowCache.clear();
}

export function livingSpriteCacheSizes(): { icons: number; glows: number } {
	return { icons: _iconCache.size, glows: _glowCache.size };
}
