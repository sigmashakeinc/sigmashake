import { sanitize } from "./untrusted-text";

export type ThreadRole = "agent" | "ssg";

export interface ThreadLast {
	author: string;
	role: ThreadRole;
	ts: string;
	text: string;
}

export interface ThreadSummary {
	count: number;
	last: ThreadLast | null;
}

export interface ThreadMessage {
	id: string;
	author: string;
	role: ThreadRole;
	run: string;
	ts: string;
	text: string;
	evidence: string[];
	sha: string;
	stale: boolean;
}

export interface ThreadReply {
	messages: ThreadMessage[];
	merged: number;
}

export const THREAD_MAX_MESSAGES = 200;
const TEXT_MAX = 4_000;
const NAME_MAX = 80;
const EVIDENCE_MAX = 20;
export const EVIDENCE_ITEM_MAX = TEXT_MAX;

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function safeText(value: unknown, max: number): string {
	if (typeof value !== "string") return "";
	const cut = value.length > max ? `${value.slice(0, max)}…` : value;
	return sanitize(cut.replace(/\r\n/g, "\n"));
}

function roleOf(value: unknown): ThreadRole {
	return value === "ssg" ? "ssg" : "agent";
}

function tsOf(value: unknown): string {
	if (typeof value === "string") return value.slice(0, 64);
	if (typeof value === "number" && Number.isFinite(value)) return String(value);
	return "";
}

export function parseThreadSummary(value: unknown): ThreadSummary | null {
	if (!isRecord(value)) return null;
	const count = value["count"];
	if (typeof count !== "number" || !Number.isSafeInteger(count) || count < 0) return null;
	return { count, last: parseLast(value["last"]) };
}

function parseLast(value: unknown): ThreadLast | null {
	if (!isRecord(value)) return null;
	return {
		author: safeText(value["author"], NAME_MAX),
		role: roleOf(value["role"]),
		ts: tsOf(value["ts"]),
		text: safeText(value["text"], TEXT_MAX),
	};
}

function parseEvidence(value: unknown): string[] {
	if (!Array.isArray(value)) return [];
	return value
		.filter((item): item is string => typeof item === "string")
		.slice(0, EVIDENCE_MAX)
		.map((item) => safeText(item, EVIDENCE_ITEM_MAX))
		.filter((item) => item.trim() !== "");
}

function parseMessage(value: unknown, index: number): ThreadMessage | null {
	if (!isRecord(value)) return null;
	const text = safeText(value["text"], TEXT_MAX);
	if (text === "") return null;
	const rawId = value["id"];
	const id = typeof rawId === "string" || typeof rawId === "number" ? String(rawId) : `m${index}`;
	return {
		id: safeText(id, NAME_MAX),
		author: safeText(value["author"], NAME_MAX),
		role: roleOf(value["role"]),
		run: safeText(value["run"], NAME_MAX),
		ts: tsOf(value["ts"]),
		text,
		evidence: parseEvidence(value["evidence"]),
		sha: safeText(value["sha"], NAME_MAX),
		stale: value["stale"] === true,
	};
}

export function parseThread(value: unknown): ThreadReply | null {
	if (!isRecord(value) || !Array.isArray(value["messages"])) return null;
	const messages = value["messages"]
		.slice(-THREAD_MAX_MESSAGES)
		.map(parseMessage)
		.filter((m): m is ThreadMessage => m !== null);
	const merged = value["merged"];
	return {
		messages,
		merged: typeof merged === "number" && Number.isSafeInteger(merged) && merged > 0 ? merged : 0,
	};
}

export function mergedNote(merged: number): string {
	if (merged <= 0) return "";
	return `${merged} duplicate ${merged === 1 ? "proposal" : "proposals"} merged`;
}

export interface ThreadGroup {
	author: string;
	role: ThreadRole;
	messages: ThreadMessage[];
}

export function groupMessages(messages: readonly ThreadMessage[]): ThreadGroup[] {
	const groups: ThreadGroup[] = [];
	for (const message of messages) {
		const last = groups[groups.length - 1];
		if (last !== undefined && last.author === message.author && last.role === message.role) {
			last.messages.push(message);
		} else {
			groups.push({ author: message.author, role: message.role, messages: [message] });
		}
	}
	return groups;
}

export function initialsOf(author: string): string {
	const words = author.split(/[^\p{L}\p{N}]+/u).filter((w) => w !== "");
	const letters = words.slice(0, 2).map((w) => Array.from(w)[0] ?? "");
	const out = letters.join("").toUpperCase();
	return out === "" ? "?" : out;
}

export function timeMsOf(ts: string): number | null {
	if (ts === "") return null;
	const numeric = /^\d+(?:\.\d+)?$/.test(ts) ? Number(ts) : Number.NaN;
	const ms = Number.isNaN(numeric) ? Date.parse(ts) : numeric < 1e12 ? numeric * 1000 : numeric;
	return Number.isFinite(ms) && ms > 0 ? ms : null;
}

export function absoluteTime(ts: string): string {
	const ms = timeMsOf(ts);
	if (ms === null) return "";
	const date = new Date(ms);
	if (Number.isNaN(date.getTime())) return "";
	return `${date.toISOString().slice(0, 19).replace("T", " ")} UTC`;
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

export function relativeTime(ts: string, nowMs: number): string {
	const ms = timeMsOf(ts);
	if (ms === null) return "";
	const diff = nowMs - ms;
	if (diff < MINUTE) return "just now";
	if (diff < HOUR) return `${Math.floor(diff / MINUTE)} min ago`;
	if (diff < DAY) return `${Math.floor(diff / HOUR)} h ago`;
	if (diff < 30 * DAY) return `${Math.floor(diff / DAY)} d ago`;
	return absoluteTime(ts).slice(0, 10);
}
