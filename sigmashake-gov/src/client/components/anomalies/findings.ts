import type { ScoredPoint } from "../../lib/anomaly";
import { type FindingExplanation, explainFinding } from "../../lib/anomalyExplain";
import type { LaneSource } from "./anomalyModel";

export interface FindingSeries {
	key: string;
	label: string;
	points: ReadonlyArray<ScoredPoint>;
}

export interface RelatedPoint {
	key: string;
	label: string;
	point: ScoredPoint;
}

export interface FindingItem {
	id: string;
	source: LaneSource;
	seriesKey: string;
	seriesLabel: string;
	point: ScoredPoint;
	bucketS: number;
	related: RelatedPoint[];
}

export function collectFindings(
	source: LaneSource,
	bucketS: number,
	series: ReadonlyArray<FindingSeries>,
): FindingItem[] {
	const byTime = series.map((s) => new Map(s.points.map((p) => [p.t, p] as const)));
	const items: FindingItem[] = [];
	series.forEach((s, si) => {
		for (const point of s.points) {
			if (point.band < 1) continue;
			const related: RelatedPoint[] = [];
			series.forEach((other, oi) => {
				if (oi === si) return;
				const match = byTime[oi]?.get(point.t);
				if (match !== undefined) related.push({ key: other.key, label: other.label, point: match });
			});
			items.push({
				id: `${source}/${s.key}/${point.t}`,
				source,
				seriesKey: s.key,
				seriesLabel: s.label,
				point,
				bucketS,
				related,
			});
		}
	});
	return items.sort((a, b) => b.point.band - a.point.band || b.point.t - a.point.t);
}

export function explainItem(item: FindingItem): FindingExplanation {
	return explainFinding({
		source: item.source,
		seriesKey: item.seriesKey,
		seriesLabel: item.seriesLabel,
		point: item.point,
		bucketS: item.bucketS,
		related: item.related,
	});
}

export const EVENTS_LIMIT = 5;

export function auditHref(params: Record<string, string>): string {
	return `/audit?${new URLSearchParams(params).toString()}`;
}

export function eventsUrl(params: Record<string, string>): string {
	const q = new URLSearchParams(params);
	q.set("limit", String(EVENTS_LIMIT));
	q.set("envelope", "1");
	return `/api/state/activity?${q.toString()}`;
}

export interface EventRow {
	id: string;
	timestamp: number;
	tool: string;
	decision: string;
	ruleId: string | null;
	client: string | null;
	input: string;
}

export type EventsState =
	| { kind: "idle" }
	| { kind: "loading" }
	| { kind: "ok"; rows: EventRow[]; total: number }
	| { kind: "error"; message: string };

function isRecord(v: unknown): v is Record<string, unknown> {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}

function textOrNull(v: unknown): string | null {
	return typeof v === "string" && v !== "" ? v : null;
}

function parseEventRow(raw: unknown): EventRow | null {
	if (!isRecord(raw)) return null;
	const { id, timestamp, tool, decision, input } = raw;
	if (typeof tool !== "string" || typeof decision !== "string") return null;
	return {
		id: typeof id === "string" ? id : `${String(timestamp)}/${tool}`,
		timestamp: typeof timestamp === "number" && Number.isFinite(timestamp) ? timestamp : 0,
		tool,
		decision,
		ruleId: textOrNull(raw["rule_id"]),
		client: textOrNull(raw["client"]),
		input: typeof input === "string" ? input : "",
	};
}

export function parseEvents(body: unknown): { rows: EventRow[]; total: number } | null {
	if (!isRecord(body) || !Array.isArray(body["rows"])) return null;
	const rows: EventRow[] = [];
	for (const raw of body["rows"]) {
		const row = parseEventRow(raw);
		if (row !== null) rows.push(row);
	}
	const total = body["total"];
	return { rows, total: typeof total === "number" && Number.isFinite(total) ? total : rows.length };
}

export async function loadEvents(url: string): Promise<EventsState> {
	let res: Response;
	try {
		res = await globalThis.fetch(url);
	} catch {
		return { kind: "error", message: "The dashboard daemon is unreachable." };
	}
	if (!res.ok) return { kind: "error", message: `The audit log answered HTTP ${res.status}.` };
	let parsed: ReturnType<typeof parseEvents>;
	try {
		parsed = parseEvents(await res.json());
	} catch {
		parsed = null;
	}
	if (parsed === null) return { kind: "error", message: "The audit log sent an unexpected answer." };
	return { kind: "ok", rows: parsed.rows, total: parsed.total };
}
