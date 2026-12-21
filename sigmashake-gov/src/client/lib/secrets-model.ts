export type SentLabel = "yes" | "model-authored" | "unknown";

export interface SecretFinding {
	key: string;
	agent: string;
	session: string;
	time: string;
	location: string;
	sent: SentLabel;
	type: string;
	masked: string;
	count: number;
	fix: string;
}

export interface SecretsSummary {
	findings: number;
	sessions: number;
	sentToProvider: number;
}

export interface SkipReasonCount {
	reason: string;
	count: number;
}

export interface RedactCounts {
	files: number;
	filesChanged: number;
	redacted: number;
	unlocated: number;
	skippedCount: number;
	skippedReasons: SkipReasonCount[];
}

export interface LastRedact {
	at: string;
	redacted: number;
	filesChanged: number;
	unlocated: number;
	skippedCount: number;
}

export interface SecretsReport {
	scannedAt: string;
	source: string;
	summary: SecretsSummary;
	findings: SecretFinding[];
	lastRedact: LastRedact | null;
}

export interface AutoScan {
	enabled: boolean;
	intervalHours: number;
	nextAt: string | null;
}

export interface SecretsSnapshot {
	running: boolean;
	report: SecretsReport | null;
	autoScan: AutoScan | null;
}

export interface RedactOutcome {
	dryRun: boolean;
	counts: RedactCounts;
	remaining: SecretsSummary;
}

type Json = Record<string, unknown>;

function isRecord(v: unknown): v is Json {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}

function str(v: unknown): string {
	return typeof v === "string" ? v : "";
}

function num(v: unknown): number {
	return typeof v === "number" && Number.isFinite(v) && v >= 0
		? Math.floor(v)
		: 0;
}

function pick(o: Json, ...keys: string[]): unknown {
	for (const key of keys) if (o[key] !== undefined) return o[key];
	return undefined;
}

export function sortFindings(rows: readonly SecretFinding[]): SecretFinding[] {
	const rank = (f: SecretFinding): number => (f.sent === "yes" ? 0 : 1);
	return rows
		.map((row, index) => ({ row, index }))
		.sort((a, b) => rank(a.row) - rank(b.row) || a.index - b.index)
		.map((x) => x.row);
}

function sentLabel(sent: unknown, location: string): SentLabel {
	if (sent === true) return "yes";
	return location === "other" ? "unknown" : "model-authored";
}

function readFinding(raw: unknown, index: number): SecretFinding | null {
	if (!isRecord(raw)) return null;
	const location = str(raw["location"]);
	const tool = str(raw["tool"]);
	const withTool =
		tool !== "" && (location === "tool input" || location === "tool result");
	return {
		key: String(index),
		agent: str(raw["agent"]),
		session: str(raw["session"]).slice(0, 8),
		time: str(raw["time"]),
		location: withTool ? `${location} ${tool}` : location,
		sent: sentLabel(raw["sent_to_provider"], location),
		type: str(raw["type"]),
		masked: str(raw["masked"]),
		count: Math.max(1, num(raw["count"])),
		fix: str(raw["fix"]),
	};
}

export function readSummary(
	raw: unknown,
	fallbackFindings = 0,
): SecretsSummary {
	const o = isRecord(raw) ? raw : {};
	return {
		findings:
			pick(o, "findings") === undefined ? fallbackFindings : num(o["findings"]),
		sessions: num(o["sessions"]),
		sentToProvider: num(pick(o, "sent_to_provider", "sentToProvider")),
	};
}

function readLastRedact(raw: unknown): LastRedact | null {
	if (!isRecord(raw)) return null;
	return {
		at: str(raw["at"]),
		redacted: num(raw["redacted"]),
		filesChanged: num(pick(raw, "filesChanged", "files_changed")),
		unlocated: num(raw["unlocated"]),
		skippedCount: skippedOf(raw["skipped"]).count,
	};
}

function skippedOf(raw: unknown): {
	count: number;
	reasons: SkipReasonCount[];
} {
	if (typeof raw === "number") return { count: num(raw), reasons: [] };
	if (!Array.isArray(raw)) return { count: 0, reasons: [] };
	const byReason = new Map<string, number>();
	for (const item of raw) {
		const reason = isRecord(item) ? str(item["reason"]) : "";
		const key = reason === "" ? "skipped" : reason;
		byReason.set(key, (byReason.get(key) ?? 0) + 1);
	}
	return {
		count: raw.length,
		reasons: [...byReason].map(([reason, count]) => ({ reason, count })),
	};
}

export function readRedactCounts(raw: unknown): RedactCounts {
	const o = isRecord(raw) ? raw : {};
	const skipped = skippedOf(pick(o, "skipped", "Skipped"));
	return {
		files: num(pick(o, "files", "Files")),
		filesChanged: num(pick(o, "filesChanged", "files_changed", "FilesChanged")),
		redacted: num(pick(o, "redacted", "Redacted")),
		unlocated: num(pick(o, "unlocated", "Unlocated")),
		skippedCount: skipped.count,
		skippedReasons: skipped.reasons,
	};
}

function readReport(raw: unknown): SecretsReport | null {
	if (!isRecord(raw)) return null;
	const result = isRecord(raw["result"]) ? raw["result"] : {};
	const rows = Array.isArray(result["findings"]) ? result["findings"] : [];
	const findings = sortFindings(
		rows.flatMap((r, i) => {
			const f = readFinding(r, i);
			return f === null ? [] : [f];
		}),
	);
	return {
		scannedAt: str(raw["scannedAt"]),
		source: str(raw["source"]),
		summary: readSummary(result["summary"], findings.length),
		findings,
		lastRedact: readLastRedact(raw["lastRedact"]),
	};
}

function readAutoScan(raw: unknown): AutoScan | null {
	if (!isRecord(raw)) return null;
	const next = raw["nextAt"];
	return {
		enabled: raw["enabled"] === true,
		intervalHours: num(raw["intervalHours"]),
		nextAt: typeof next === "string" && next !== "" ? next : null,
	};
}

export function readSnapshot(body: unknown): SecretsSnapshot | null {
	if (!isRecord(body)) return null;
	return {
		running: body["running"] === true,
		report: readReport(body["report"]),
		autoScan: readAutoScan(body["autoScan"]),
	};
}

export function readRedactOutcome(body: unknown): RedactOutcome | null {
	if (!isRecord(body)) return null;
	return {
		dryRun: body["dryRun"] === true,
		counts: readRedactCounts(body["redact"]),
		remaining: readSummary(body["remaining"]),
	};
}

export function badgeCount(snapshot: SecretsSnapshot | null): number {
	const n = snapshot?.report?.summary.findings ?? 0;
	return n > 0 ? n : 0;
}

export function badgeLabel(count: number): string {
	return `${count} likely ${count === 1 ? "secret" : "secrets"}`;
}

export function whenText(iso: string): string {
	if (iso === "") return "—";
	const t = Date.parse(iso);
	return Number.isNaN(t) ? iso : new Date(t).toLocaleString();
}

const SOURCE_TEXT: Readonly<Record<string, string>> = {
	cli: "ssg scan",
	serve: "Scan now",
	auto: "automatic scan",
};

export function sourceText(source: string): string {
	return SOURCE_TEXT[source] ?? source;
}
