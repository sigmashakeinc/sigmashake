import { type Band, type ScoredPoint, Z_BANDS, maxBand } from "../../lib/anomaly";

export type WindowKey = "24h" | "7d";
export const WINDOWS: readonly WindowKey[] = ["24h", "7d"];

export type LaneSource = "strike" | "ssg" | "network-domain" | "egress";

export type LaneStatus = "ok" | "unreachable" | "no-data";

export interface RawSeries {
	key: string;
	label: string;
	points: Array<[number, number | null]>;
}

export interface FeedNote {
	down: boolean;
	gapRows: number;
}

export interface Lane {
	source: LaneSource;
	status: LaneStatus;
	historySince: number | null;
	series: RawSeries[];
	feed?: FeedNote;
}

export interface AnomalyReport {
	generatedAt: number;
	windowS: number;
	bucketS: number;
	lanes: Lane[];
}

export const LANE_ORDER: readonly LaneSource[] = [
	"strike",
	"ssg",
	"network-domain",
	"egress",
];

export const LANE_TITLE: Record<LaneSource, string> = {
	strike: "STRIKE verdict score",
	ssg: "Governance log",
	"network-domain": "Network domains",
	egress: "Egress",
};

export const BAND_NAME: Record<Band, string> = {
	0: "Normal",
	1: "Elevated",
	2: "High",
	3: "Severe",
};

function isRecord(v: unknown): v is Record<string, unknown> {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}

function isNum(v: unknown): v is number {
	return typeof v === "number" && Number.isFinite(v);
}

function parsePoints(raw: unknown): Array<[number, number | null]> {
	const out: Array<[number, number | null]> = [];
	if (!Array.isArray(raw)) return out;
	for (const p of raw) {
		if (!Array.isArray(p) || p.length < 2) continue;
		const t: unknown = p[0];
		const v: unknown = p[1];
		if (!isNum(t)) continue;
		out.push([t, isNum(v) ? v : null]);
	}
	out.sort((a, b) => a[0] - b[0]);
	return out;
}

function parseSeries(raw: unknown): RawSeries[] {
	const out: RawSeries[] = [];
	if (!Array.isArray(raw)) return out;
	for (const s of raw) {
		if (!isRecord(s) || typeof s["key"] !== "string") continue;
		const label = typeof s["label"] === "string" && s["label"] !== "" ? s["label"] : s["key"];
		out.push({ key: s["key"], label, points: parsePoints(s["points"]) });
	}
	return out;
}

function laneSourceOf(v: unknown): LaneSource | null {
	return v === "ssg" || v === "network-domain" || v === "egress" ? v : null;
}

function laneStatusOf(v: unknown): LaneStatus {
	return v === "ok" || v === "no-data" ? v : "unreachable";
}

export function hasSamples(series: ReadonlyArray<RawSeries>): boolean {
	return series.some((s) => s.points.some((p) => p[1] !== null));
}

const GOV_LANES: readonly LaneSource[] = LANE_ORDER.filter((s) => s !== "strike");

function laneStatusFor(raw: unknown, series: ReadonlyArray<RawSeries>): LaneStatus {
	const status = laneStatusOf(raw);
	return status === "ok" && !hasSamples(series) ? "no-data" : status;
}

function parseLane(raw: unknown): Lane | null {
	if (!isRecord(raw)) return null;
	const source = laneSourceOf(raw["source"]);
	if (source === null) return null;
	const series = parseSeries(raw["series"]);
	const since = raw["history_since"];
	return {
		source,
		status: laneStatusFor(raw["status"], series),
		historySince: isNum(since) ? since : null,
		series,
	};
}

function missingLane(source: LaneSource): Lane {
	return { source, status: "unreachable", historySince: null, series: [] };
}

function parseHeader(
	body: Record<string, unknown>,
): { generatedAt: number; windowS: number; bucketS: number } | null {
	const generatedAt = body["generated_at"];
	const windowS = body["window_s"];
	const bucketS = body["bucket_s"];
	if (!isNum(generatedAt) || !isNum(windowS) || !isNum(bucketS)) return null;
	return { generatedAt, windowS, bucketS };
}

export function parseAnomalies(body: unknown): AnomalyReport | null {
	if (!isRecord(body) || !Array.isArray(body["lanes"])) return null;
	const head = parseHeader(body);
	if (head === null) return null;
	const seen = new Map<LaneSource, Lane>();
	for (const raw of body["lanes"]) {
		const lane = parseLane(raw);
		if (lane !== null) seen.set(lane.source, lane);
	}
	return { ...head, lanes: GOV_LANES.map((s) => seen.get(s) ?? missingLane(s)) };
}

export function parseStrikeHistory(body: unknown): RawSeries | null {
	if (!isRecord(body) || !Array.isArray(body["history"])) return null;
	const points: Array<[number, number | null]> = [];
	for (const row of body["history"]) {
		if (!isRecord(row)) continue;
		const at = row["at"];
		const score = row["score"];
		if (isNum(at) && isNum(score)) points.push([at, score]);
	}
	points.sort((a, b) => a[0] - b[0]);
	return { key: "verdict-score", label: "Verdict score", points };
}

export function parseStrikeTap(body: unknown): FeedNote | null {
	if (!isRecord(body)) return null;
	const tap = body["tap"];
	if (!isRecord(tap)) return null;
	const gap = tap["gap_rows_total"];
	return {
		down: tap["up"] === false,
		gapRows: isNum(gap) && gap > 0 ? Math.floor(gap) : 0,
	};
}

export const CHART_W = 640;
export const CHART_H = 120;
const PAD_X = 6;
const PAD_TOP = 12;
const PAD_BOTTOM = 10;

export type MarkerShape = "circle" | "diamond" | "triangle";

export const BAND_SHAPE: Record<1 | 2 | 3, MarkerShape> = {
	1: "circle",
	2: "diamond",
	3: "triangle",
};

export interface Marker {
	x: number;
	y: number;
	band: 1 | 2 | 3;
	shape: MarkerShape;
	t: number;
	value: number;
	z: number;
}

export interface ChartModel {
	path: string;
	markers: Marker[];
	warm: { x1: number; x2: number } | null;
	usable: number;
	outliers: number;
	top: Band;
	learningOnly: boolean;
	peak: number;
}

function fix(n: number): string {
	return n.toFixed(1);
}

interface Plotted {
	x: number;
	y: number;
	p: ScoredPoint;
	value: number;
}

function peakOf(scored: ReadonlyArray<ScoredPoint>): number {
	let peak = 1;
	for (const p of scored) if (p.value !== null && p.value > peak) peak = p.value;
	return peak;
}

function makeScale(scored: ReadonlyArray<ScoredPoint>, peak: number) {
	const tMin = scored[0]?.t ?? 0;
	const span = (scored[scored.length - 1]?.t ?? 0) - tMin;
	return {
		xOf: (t: number): number =>
			span === 0 ? CHART_W / 2 : PAD_X + ((t - tMin) / span) * (CHART_W - 2 * PAD_X),
		yOf: (v: number): number =>
			CHART_H - PAD_BOTTOM - (v / peak) * (CHART_H - PAD_TOP - PAD_BOTTOM),
	};
}

function splitSegments(
	scored: ReadonlyArray<ScoredPoint>,
	xOf: (t: number) => number,
	yOf: (v: number) => number,
): Plotted[][] {
	const segments: Plotted[][] = [];
	let current: Plotted[] | null = null;
	for (const p of scored) {
		if (p.value === null) {
			current = null;
			continue;
		}
		if (current === null) {
			current = [];
			segments.push(current);
		}
		current.push({ x: xOf(p.t), y: yOf(p.value), p, value: p.value });
	}
	return segments;
}

function segmentPath(seg: ReadonlyArray<Plotted>): string {
	const [head, ...rest] = seg;
	if (head === undefined) return "";
	const start = `M${fix(head.x)} ${fix(head.y)}`;
	if (rest.length === 0) return `${start}h0.01`;
	return start + rest.map((pt) => `L${fix(pt.x)} ${fix(pt.y)}`).join("");
}

function markersOf(all: ReadonlyArray<Plotted>): Marker[] {
	const out: Marker[] = [];
	for (const { x, y, p, value } of all) {
		if (p.z === null || p.band === 0) continue;
		const band = p.band as 1 | 2 | 3;
		out.push({ x, y, band, shape: BAND_SHAPE[band], t: p.t, value, z: p.z });
	}
	return out;
}

function warmRegion(all: ReadonlyArray<Plotted>): ChartModel["warm"] {
	const warm = all.filter((pt) => pt.p.z === null);
	const first = warm[0];
	const last = warm[warm.length - 1];
	if (first === undefined || last === undefined) return null;
	return { x1: Math.max(0, first.x - 3), x2: Math.min(CHART_W, last.x + 3) };
}

export function buildChart(scored: ReadonlyArray<ScoredPoint>): ChartModel {
	const peak = peakOf(scored);
	const { xOf, yOf } = makeScale(scored, peak);
	const segments = splitSegments(scored, xOf, yOf);
	const all = segments.flat();
	const markers = markersOf(all);
	return {
		path: segments.map(segmentPath).join(""),
		markers,
		warm: warmRegion(all),
		usable: all.length,
		outliers: markers.length,
		top: maxBand(scored),
		learningOnly: all.length > 0 && markers.length === 0 && all.every((pt) => pt.p.z === null),
		peak,
	};
}

export function markerPath(shape: Exclude<MarkerShape, "circle">, x: number, y: number): string {
	if (shape === "diamond") {
		return `M${fix(x)} ${fix(y - 5)}L${fix(x + 5)} ${fix(y)}L${fix(x)} ${fix(y + 5)}L${fix(x - 5)} ${fix(y)}Z`;
	}
	return `M${fix(x)} ${fix(y - 5)}L${fix(x + 5)} ${fix(y + 4)}L${fix(x - 5)} ${fix(y + 4)}Z`;
}

function zonedParts(ms: number, timeZone?: string): Record<string, string> {
	const fmt = new Intl.DateTimeFormat("en-US", {
		timeZone,
		year: "numeric",
		month: "2-digit",
		day: "2-digit",
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: "h23",
	});
	const out: Record<string, string> = {};
	for (const p of fmt.formatToParts(new Date(ms))) out[p.type] = p.value;
	return out;
}

export function fmtLocalTime(ms: number, timeZone?: string): string {
	if (Number.isNaN(new Date(ms).getTime())) return "unknown time";
	const p = zonedParts(ms, timeZone);
	return `${p["year"]}-${p["month"]}-${p["day"]} ${p["hour"]}:${p["minute"]}`;
}

export function fmtTime(ms: number): string {
	return fmtLocalTime(ms);
}

export function zoneName(ms: number, timeZone?: string): string {
	if (Number.isNaN(new Date(ms).getTime())) return "";
	const fmt = new Intl.DateTimeFormat("en-US", { timeZone, timeZoneName: "short" });
	const part = fmt.formatToParts(new Date(ms)).find((p) => p.type === "timeZoneName");
	return part?.value ?? "";
}

export function localTimeNote(ms: number, timeZone?: string): string {
	const name = zoneName(ms, timeZone);
	return name === "" ? "Times are in your local time." : `Times are in your local time (${name}).`;
}

export function fmtValue(v: number): string {
	return Number.isInteger(v) ? String(v) : v.toFixed(2);
}

export function fmtZ(z: number): string {
	return z.toFixed(1);
}

export function fmtBucket(bucketS: number): string {
	if (bucketS % 3600 === 0) return `${bucketS / 3600}-hour`;
	if (bucketS % 60 === 0) return `${bucketS / 60}-minute`;
	return `${bucketS}-second`;
}

export function chartSummary(label: string, m: ChartModel): string {
	const n = m.outliers;
	const base = `${label}. Highest band: ${BAND_NAME[m.top]}. ${n} outlier${n === 1 ? "" : "s"} in ${m.usable} sample${m.usable === 1 ? "" : "s"}.`;
	return m.learningOnly ? `${base} Still learning the baseline.` : base;
}

export function bandThreshold(band: 1 | 2 | 3): number {
	return Z_BANDS[band - 1] as number;
}
