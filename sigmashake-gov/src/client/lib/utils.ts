import { type ClassValue, cx } from "./cx";

const EXACT_GROUP: Record<string, string> = {
	block: "display", "inline-block": "display", inline: "display",
	flex: "display", "inline-flex": "display", table: "display",
	"inline-table": "display", grid: "display", "inline-grid": "display",
	contents: "display", hidden: "display", "flow-root": "display",
	"list-item": "display", "sr-only": "display", "not-sr-only": "display",
	static: "position", fixed: "position", absolute: "position",
	relative: "position", sticky: "position",
	"flex-row": "flex-direction", "flex-row-reverse": "flex-direction",
	"flex-col": "flex-direction", "flex-col-reverse": "flex-direction",
	"flex-wrap": "flex-wrap", "flex-wrap-reverse": "flex-wrap",
	"flex-nowrap": "flex-wrap",
	"flex-1": "flex", "flex-auto": "flex", "flex-initial": "flex",
	"flex-none": "flex",
	grow: "flex-grow", "grow-0": "flex-grow",
	shrink: "flex-shrink", "shrink-0": "flex-shrink",
	"box-border": "box-sizing", "box-content": "box-sizing",
	visible: "visibility", invisible: "visibility", collapse: "visibility",
	isolate: "isolation", "isolation-auto": "isolation",
	"text-left": "text-align", "text-center": "text-align",
	"text-right": "text-align", "text-justify": "text-align",
	"text-start": "text-align", "text-end": "text-align",
	uppercase: "text-transform", lowercase: "text-transform",
	capitalize: "text-transform", "normal-case": "text-transform",
	italic: "font-style", "not-italic": "font-style",
	underline: "text-decoration", overline: "text-decoration",
	"line-through": "text-decoration", "no-underline": "text-decoration",
	truncate: "text-overflow", "text-ellipsis": "text-overflow",
	"text-clip": "text-overflow",
	antialiased: "font-smoothing", "subpixel-antialiased": "font-smoothing",
	"font-sans": "font-family", "font-serif": "font-family",
	"font-mono": "font-family",
	"whitespace-normal": "whitespace", "whitespace-nowrap": "whitespace",
	"whitespace-pre": "whitespace", "whitespace-pre-line": "whitespace",
	"whitespace-pre-wrap": "whitespace", "whitespace-break-spaces": "whitespace",
	"pointer-events-none": "pointer-events",
	"pointer-events-auto": "pointer-events",
	border: "border-w",
	"border-solid": "border-style", "border-dashed": "border-style",
	"border-dotted": "border-style", "border-double": "border-style",
	"border-hidden": "border-style", "border-none": "border-style",
	"border-collapse": "border-collapse", "border-separate": "border-collapse",
	"object-contain": "object-fit", "object-cover": "object-fit",
	"object-fill": "object-fit", "object-none": "object-fit",
	"object-scale-down": "object-fit",
	rounded: "rounded", shadow: "shadow", transition: "transition",
};

const FONT_SIZE_TOKENS = new Set([
	"xs", "sm", "base", "lg", "xl",
	"2xl", "3xl", "4xl", "5xl", "6xl", "7xl", "8xl", "9xl",
]);

const ROUNDED_CORNERS = new Set([
	"t", "r", "b", "l", "tl", "tr", "br", "bl", "s", "e", "ss", "se", "ee", "es",
]);

const BORDER_SIDES = new Set(["x", "y", "t", "r", "b", "l", "s", "e"]);

const FIXED_HEAD_GROUPS: ReadonlyMap<string, string> = new Map([
	["w", "width"],
	["h", "height"],
	["size", "size"],
	["z", "z-index"],
	["opacity", "opacity"],
	["order", "order"],
	["basis", "flex-basis"],
	["aspect", "aspect"],
	["cursor", "cursor"],
	["leading", "line-height"],
	["tracking", "letter-spacing"],
	["shadow", "shadow"],
	["items", "align-items"],
	["self", "align-self"],
	["content", "align-content"],
	["transition", "transition"],
	["duration", "duration"],
	["delay", "delay"],
	["ease", "ease"],
	["top", "top"],
	["right", "right"],
	["bottom", "bottom"],
	["left", "left"],
	["font", "font-weight"],
	["bg", "bg-color"],
]);

const PADDING_HEADS = new Set([
	"p", "px", "py", "pt", "pr", "pb", "pl", "ps", "pe",
]);

const MARGIN_HEADS = new Set([
	"m", "mx", "my", "mt", "mr", "mb", "ml", "ms", "me",
]);

function bySegment(
	seg: string,
	a: readonly [string, string],
	b: readonly [string, string],
	fallback: string | null,
): string | null {
	if (seg === a[0]) return a[1];
	if (seg === b[0]) return b[1];
	return fallback;
}

type SegmentGroup = (seg: string, tail: string) => string | null;

const SEGMENT_HEAD_GROUPS: ReadonlyMap<string, SegmentGroup> = new Map<
	string,
	SegmentGroup
>([
	["min", (seg) => bySegment(seg, ["w", "min-width"], ["h", "min-height"], null)],
	["max", (seg) => bySegment(seg, ["w", "max-width"], ["h", "max-height"], null)],
	["gap", (seg) => bySegment(seg, ["x", "gap-x"], ["y", "gap-y"], "gap")],
	["rounded", (seg) => (ROUNDED_CORNERS.has(seg) ? `rounded-${seg}` : "rounded")],
	[
		"justify",
		(seg) =>
			bySegment(
				seg,
				["items", "justify-items"],
				["self", "justify-self"],
				"justify-content",
			),
	],
	["inset", (seg) => bySegment(seg, ["x", "inset-x"], ["y", "inset-y"], "inset")],
	[
		"overflow",
		(seg) => bySegment(seg, ["x", "overflow-x"], ["y", "overflow-y"], "overflow"),
	],
	["text", (_seg, tail) => textGroup(tail)],
	["border", (_seg, tail) => borderGroup(tail)],
	["col", (seg) => (seg === "span" ? "col-span" : "col-start-end")],
	["row", (seg) => (seg === "span" ? "row-span" : "row-start-end")],
	["grid", (seg) => `grid-${seg}`],
]);

function stripUtilityMarks(raw: string): string {
	let b = raw;
	if (b.startsWith("!")) b = b.slice(1);
	if (b.endsWith("!")) b = b.slice(0, -1);
	if (b.startsWith("-")) b = b.slice(1);
	return b;
}

function headGroup(head: string, tail: string): string | null {
	const fixed = FIXED_HEAD_GROUPS.get(head);
	if (fixed !== undefined) return fixed;
	if (PADDING_HEADS.has(head)) return `pad-${head}`;
	if (MARGIN_HEADS.has(head)) return `mar-${head}`;
	const bySeg = SEGMENT_HEAD_GROUPS.get(head);
	return bySeg ? bySeg(tail.split("-")[0] ?? "", tail) : null;
}

function tailwindGroup(raw: string): string | null {
	const b = stripUtilityMarks(raw);
	if (b === "") return null;

	const exact = EXACT_GROUP[b];
	if (exact) return exact;

	const dash = b.indexOf("-");
	if (dash === -1) return null;
	return headGroup(b.slice(0, dash), b.slice(dash + 1));
}

function textGroup(tail: string): string {
	if (FONT_SIZE_TOKENS.has(tail)) return "font-size";
	if (tail.startsWith("[")) {
		return /^\[(length:|[\d.]+(px|rem|em|vh|vw|ch|ex|%))/.test(tail)
			? "font-size"
			: "text-color";
	}
	return "text-color";
}

function borderGroup(tail: string): string {
	const seg = tail.split("-")[0] ?? "";
	if (BORDER_SIDES.has(seg)) return `border-w-${seg}`;
	if (/^\d+$/.test(seg)) return "border-w";
	if (seg === "spacing") return "border-spacing";
	return "border-color";
}

function splitVariants(cls: string): { variants: string; base: string } {
	let depth = 0;
	let lastColon = -1;
	for (let i = 0; i < cls.length; i++) {
		const c = cls[i];
		if (c === "[" || c === "(") depth++;
		else if (c === "]" || c === ")") depth--;
		else if (c === ":" && depth === 0) lastColon = i;
	}
	return lastColon === -1
		? { variants: "", base: cls }
		: { variants: cls.slice(0, lastColon), base: cls.slice(lastColon + 1) };
}

function mergeTailwind(joined: string): string {
	const classes = joined.split(/\s+/).filter(Boolean);
	const seen = new Set<string>();
	const kept: string[] = [];
	for (let i = classes.length - 1; i >= 0; i--) {
		const cls = classes[i]!;
		const { variants, base } = splitVariants(cls);
		const group = tailwindGroup(base);
		const key = group === null ? `raw:${cls}` : `${variants}|${group}`;
		if (seen.has(key)) continue;
		seen.add(key);
		kept.push(cls);
	}
	kept.reverse();
	return kept.join(" ");
}

const MERGE_CACHE_MAX = 512;
const MERGE_KEY_MAX = 2048;
const mergeCache = new Map<string, string>();
let mergeHits = 0;
let mergeMisses = 0;

export function cnCacheStats(): { size: number; hits: number; misses: number } {
	return { size: mergeCache.size, hits: mergeHits, misses: mergeMisses };
}

export function mergeTailwindCacheSize(): number {
	return mergeCache.size;
}

export function cn(...inputs: ClassValue[]): string {
	const joined = cx(inputs);
	if (joined.length > MERGE_KEY_MAX) return mergeTailwind(joined);
	const hit = mergeCache.get(joined);
	if (hit !== undefined) {
		mergeHits++;
		return hit;
	}
	mergeMisses++;
	const merged = mergeTailwind(joined);
	if (mergeCache.size >= MERGE_CACHE_MAX) {
		const oldest = mergeCache.keys().next();
		if (!oldest.done) mergeCache.delete(oldest.value);
	}
	mergeCache.set(joined, merged);
	return merged;
}

export function relativeTime(epochSec: number): string {
	const diffSec = Math.max(
		0,
		Math.floor((Date.now() - epochSec * 1000) / 1000),
	);
	if (diffSec < 60) return `${diffSec}s ago`;
	const diffMin = Math.floor(diffSec / 60);
	if (diffMin < 60) return `${diffMin}m ago`;
	const diffHr = Math.floor(diffMin / 60);
	if (diffHr < 24) return `${diffHr}h ago`;
	const diffDay = Math.floor(diffHr / 24);
	if (diffDay < 30) return `${diffDay}d ago`;
	return `${Math.floor(diffDay / 30)}mo ago`;
}

export function formatFullTimestamp(epochSec: number): string {
	return new Date(epochSec * 1000).toLocaleString(undefined, {
		year: "numeric",
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		second: "2-digit",
	});
}

function firstStringField(
	parsed: Record<string, unknown>,
	fields: readonly string[],
): string | null {
	for (const f of fields) {
		const v = parsed[f];
		if (typeof v === "string" && v.length > 0) return v;
	}
	return null;
}

const COMMAND_FIELDS = [
	"command",
	"CommandLine",
	"Input",
	"query",
	"Task",
	"Prompt",
] as const;

const PATH_FIELDS = [
	"file_path",
	"path",
	"TargetFile",
	"AbsolutePath",
	"SearchPath",
	"DirectoryPath",
	"Url",
	"ImageName",
] as const;

export function extractCommand(_tool: string, inputJson: string): string {
	try {
		const parsed = JSON.parse(inputJson) as Record<string, unknown>;
		if (!parsed || typeof parsed !== "object") return inputJson;

		const found =
			firstStringField(parsed, COMMAND_FIELDS) ??
			firstStringField(parsed, PATH_FIELDS);
		if (found !== null) return found;

		for (const val of Object.values(parsed)) {
			if (typeof val === "string" && val.length > 0) return val;
		}

		return "";
	} catch {
		return inputJson;
	}
}

export class HttpError extends Error {
	readonly status: number;
	constructor(status: number, detail = "") {
		super(detail ? `HTTP ${status}: ${detail}` : `HTTP ${status}`);
		this.name = "HttpError";
		this.status = status;
	}
}

export async function readJsonBody<T>(res: Pick<Response, "json">): Promise<T | null> {
	try {
		return (await res.json()) as T;
	} catch {
		return null;
	}
}

export async function readJson<T>(res: Response): Promise<T> {
	if (!res.ok) {
		const body = await readJsonBody<{ error?: unknown }>(res);
		const detail = typeof body?.error === "string" ? body.error : "";
		throw new HttpError(res.status, detail);
	}
	return readJsonAny<T>(res);
}

export async function readJsonAny<T>(res: Response): Promise<T> {
	try {
		return (await res.json()) as T;
	} catch {
		throw new HttpError(res.status, res.ok ? "response is not JSON" : "");
	}
}
