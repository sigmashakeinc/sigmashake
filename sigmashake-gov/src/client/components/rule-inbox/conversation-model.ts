import { baseName, labelOf } from "./card-view";
import type { CardState, InboxProposal, Row } from "./inbox-types";
import { initialsOf, timeMsOf } from "./thread-model";
import type { InboxBucket, InboxKind } from "./triage-model";
import { sanitize } from "./untrusted-text";

export type InboxTab = "ready" | "older" | "cannot" | "all";

export interface TabSpec {
	id: InboxTab;
	label: string;
	short: string;
	buckets: readonly InboxBucket[];
}

export const INBOX_TABS: readonly TabSpec[] = [
	{ id: "ready", label: "Ready to install", short: "To install", buckets: ["install"] },
	{ id: "older", label: "Older", short: "Older", buckets: ["older"] },
	{ id: "cannot", label: "Can't install", short: "Can't install", buckets: ["cannot"] },
	{ id: "all", label: "All", short: "All", buckets: ["install", "older", "cannot"] },
];

export function tabSpec(tab: InboxTab): TabSpec {
	return INBOX_TABS.find((t) => t.id === tab) ?? (INBOX_TABS[0] as TabSpec);
}

export function tabScrollTarget(scrollLeft: number, viewWidth: number, tabLeft: number, tabWidth: number): number | null {
	if (![scrollLeft, viewWidth, tabLeft, tabWidth].every(Number.isFinite)) return null;
	if (tabLeft < scrollLeft) return Math.max(0, tabLeft);
	const tabRight = tabLeft + tabWidth;
	if (tabRight > scrollLeft + viewWidth) return Math.max(0, tabRight - viewWidth);
	return null;
}

export type AvatarTone = "info" | "done" | "success" | "attention" | "neutral";

export const AVATAR_TONES: readonly AvatarTone[] = ["info", "done", "success", "attention", "neutral"];

export interface Avatar {
	initial: string;
	tone: AvatarTone;
}

export function avatarInitials(sender: string): string {
	return sender.trim().toLowerCase() === "ssg" ? "SSG" : initialsOf(sender);
}

export const UNKNOWN_SENDER = "Agent";

export function senderOf(proposal: InboxProposal | null): string {
	if (proposal === null) return "SSG";
	if (proposal.author !== "") return proposal.author;
	const last = proposal.thread?.last ?? null;
	if (last !== null && last.role === "agent" && last.author !== "") return last.author;
	return UNKNOWN_SENDER;
}

function hashOf(text: string): number {
	let hash = 5381;
	for (const char of text) hash = ((hash * 33) ^ (char.codePointAt(0) ?? 0)) >>> 0;
	return hash;
}

export function avatarOf(sender: string): Avatar {
	return { initial: avatarInitials(sender), tone: AVATAR_TONES[hashOf(sender.toLowerCase()) % AVATAR_TONES.length] ?? "neutral" };
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"] as const;

function dayStart(ms: number): number {
	const d = new Date(ms);
	return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

function dateWord(ms: number, nowMs: number): string {
	const d = new Date(ms);
	const month = MONTHS[d.getMonth()] ?? "";
	const sameYear = d.getFullYear() === new Date(nowMs).getFullYear();
	return sameYear ? `${month} ${d.getDate()}` : `${month} ${d.getDate()}, ${d.getFullYear()}`;
}

export function listTime(stamp: string, nowMs: number): string {
	const ms = timeMsOf(stamp);
	if (ms === null) return "";
	const diff = nowMs - ms;
	if (diff < MINUTE) return "now";
	if (diff < HOUR) return `${Math.floor(diff / MINUTE)}m`;
	const days = Math.round((dayStart(nowMs) - dayStart(ms)) / (24 * HOUR));
	if (days <= 0) return `${Math.floor(diff / HOUR)}h`;
	return days === 1 ? "Yesterday" : dateWord(ms, nowMs);
}

export function subjectOf(proposal: InboxProposal | null, ruleIds: readonly string[]): string {
	const summary = proposal === null ? "" : sanitize(proposal.summary).trim();
	return summary !== "" ? summary : labelOf(proposal, ruleIds);
}

function changeWordOf(kind: InboxKind | null): string {
	if (kind === null) return "";
	return kind === "add" ? "new" : "replaces";
}

function previewLineOf(proposal: InboxProposal): string {
	const p = proposal.preview;
	if (p === null) return "";
	const parts = [p.decisions.map((d) => sanitize(d)).join("/"), changeWordOf(proposal.kind), sanitize(p.label)];
	return parts.filter((part) => part !== "").join(" · ");
}

function firstLineOf(text: string): string {
	return sanitize(text).split("\n").map((line) => line.trim()).find((line) => line !== "") ?? "";
}

export function snippetOf(proposal: InboxProposal | null): string {
	if (proposal === null) return "";
	const last = proposal.thread?.last ?? null;
	const reason = last !== null && last.role === "agent" ? firstLineOf(last.text) : "";
	if (reason !== "") return reason;
	const preview = previewLineOf(proposal);
	return preview !== "" ? preview : firstLineOf(proposal.targetRel === "" ? baseName(proposal.source) : proposal.targetRel);
}

export type PillTone = "neutral" | "info" | "success" | "warning" | "danger";

export interface StatusPill {
	label: string;
	tone: PillTone;
}

export function statusPillOf(proposal: InboxProposal | null, state: CardState): StatusPill {
	if (state.kind === "installed" || proposal === null) return { label: "Installed", tone: "success" };
	if (proposal.olderKind === "installed" || proposal.status === "applied") return { label: "Installed", tone: "success" };
	if (proposal.olderKind === "superseded" || proposal.status === "superseded") return { label: "Replaced", tone: "neutral" };
	if (proposal.status === "needs-target") return { label: "Needs target", tone: "warning" };
	if (proposal.status === "invalid") return { label: "Invalid", tone: "danger" };
	return { label: "Ready to install", tone: "info" };
}

export function isUnread(proposal: InboxProposal | null): boolean {
	return proposal !== null && proposal.status === "pending" && !proposal.read;
}

export function matchesSearch(row: Row, query: string): boolean {
	const q = query.trim().toLowerCase();
	if (q === "") return true;
	const haystack = [subjectOf(row.proposal, row.ruleIds), ...row.ruleIds, senderOf(row.proposal)];
	return haystack.some((part) => part.toLowerCase().includes(q));
}

function stampOf(row: Row): number | null {
	return row.proposal === null ? null : timeMsOf(row.proposal.createdAt);
}

function newestFirst(rows: readonly Row[]): Row[] {
	const stamps = rows.map(stampOf);
	if (stamps.some((s) => s === null)) return [...rows];
	const order = new Map(rows.map((r, i) => [r.key, i] as const));
	return [...rows].sort((a, b) => (stampOf(b) ?? 0) - (stampOf(a) ?? 0) || (order.get(a.key) ?? 0) - (order.get(b.key) ?? 0));
}

export function orderedRows(rows: readonly Row[]): Row[] {
	return [...rows.filter((r) => r.proposal === null), ...newestFirst(rows.filter((r) => r.proposal !== null))];
}

export function conversationsOf(rows: readonly Row[], query: string): Row[] {
	return rows.filter((r) => matchesSearch(r, query));
}

export function unreadKeys(rows: readonly Row[]): string[] {
	return rows.flatMap((r) => (isUnread(r.proposal) && r.proposal !== null ? [r.proposal.id] : []));
}

export function readOverlay(proposal: InboxProposal, overlay: ReadonlyMap<string, boolean>): InboxProposal {
	const local = overlay.get(proposal.id);
	return local === undefined || local === proposal.read ? proposal : { ...proposal, read: local };
}
