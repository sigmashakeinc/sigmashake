import {
	type Dispatch,
	type KeyboardEvent as ReactKeyboardEvent,
	type ReactNode,
	type RefObject,
	type SetStateAction,
	useCallback,
	useEffect,
	useLayoutEffect,
	useMemo,
	useReducer,
	useRef,
	useState,
} from "react";
import { Button } from "./ui/button";
import { Toast } from "./ui/toast";
import { parseThreadSummary, type ThreadSummary } from "./rule-inbox/thread-model";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { callRefusal, roleLimit, useRoleDisabled } from "../lib/whoami";
import { BatchConfirm, type BatchConfirmProps } from "./rule-inbox/BatchConfirm";
import { BulkBar } from "./rule-inbox/BulkBar";
import { type BatchCall, callBatch } from "./rule-inbox/batch-client";
import {
	type AutoSettings,
	type InboxValue,
	type InstalledBy,
	fetchAutoSettings,
	fetchValue,
	parseAutoState,
	parseEvidence,
	saveAutoEnabled,
	setHold,
} from "./rule-inbox/auto-client";
import { type AutoRowUndo, heldCountOf, heldProposalCount } from "./rule-inbox/auto-reason";
import { AutoInstallToggle } from "./rule-inbox/AutoInstallToggle";
import { ValueStrip } from "./rule-inbox/ValueStrip";
import {
	BATCH_URL,
	BUCKETS,
	BUCKET_LABEL,
	DISMISS_CAP,
	EMPTY_SELECTION,
	RULE_INBOX_UNDO_MS,
	type BatchItemResult,
	type BatchReply,
	type BucketCounts,
	type InboxBucket,
	type InboxKeyAction,
	type InboxPreview,
	type InboxRisk,
	type InboxStats,
	type SelectionAction,
	type SelectionState,
	type Skipped,
	NO_SKIPPED,
	closedNote,
	skippedNote,
	batchIdBody,
	batchSummaryText,
	bucketListUrl,
	dismissBucketBody,
	dismissItemsBody,
	selectAllKeys,
	selectSummary,
	reasonLines,
	chunksByTarget,
	installItemsBody,
	keyActionOf,
	nextReviewId,
	olderListUrl,
	parseBucketCounts,
	parsePartialArchives,
	parseTriage,
	partialArchiveNote,
	type PartialArchive,
	selKey,
	selectionReducer,
	summarizeResults,
} from "./rule-inbox/triage-model";
import { sanitize } from "./rule-inbox/untrusted-text";
import { useClosedSettle } from "./rule-inbox/useClosedSettle";
import {
	type CardState,
	type InboxBlock,
	type InboxProposal,
	type InboxStatus,
	type InstallOpts,
	type OlderKind,
	type Row,
	cardKey,
} from "./rule-inbox/inbox-types";
import { type RefSetter } from "./rule-inbox/card-parts";
import { type PartialNote, type Showing, type TabControl } from "./rule-inbox/ConversationList";
import { CLEAR_LABEL } from "./rule-inbox/labels";
import { type InboxTab, conversationsOf, orderedRows, tabSpec } from "./rule-inbox/conversation-model";
import { InboxPanel, type InboxPanelProps } from "./rule-inbox/InboxPanel";
import { openRowOf, paneOf } from "./rule-inbox/panel-model";
import { closeInboxPanel, focusInboxButton, publishUnread, useInboxPanel } from "./rule-inbox/inbox-store";
import { type ReadState, useReadState } from "./rule-inbox/use-read-state";
import { parseReadFields, parseUnreadCount, readSignature } from "./rule-inbox/read-model";

export { sanitize, cardKey };
export type { CardState, InboxBlock, InboxChange, InboxProposal, InboxStatus, InstallOpts, OlderKind } from "./rule-inbox/inbox-types";

export const RULE_INBOX_POLL_MS = 5_000;

export const RULE_INBOX_RENDER_CAP = 50;

export const RULE_INBOX_INSTALLED_KEEP = 5;

export const RULE_INBOX_FETCH_TIMEOUT_MS = 15_000;

const INBOX_URL = "/api/rules/inbox";

export const RULE_INBOX_OPEN_KEY = "ssg.ruleInbox.open";

const STALE_MESSAGE = "The staged file or its target changed. Review it again.";
const GONE_MESSAGE = "That rule is no longer in the inbox.";
const UNDONE_MESSAGE = "That install was already undone.";
const UNREADABLE_BLOCK = "Unrecognized rule block from this ssg version. Not installable.";
const NO_PLAN = "The daemon sent no plan for this rule. Not installable.";
const CAP_MESSAGE = `Select at most ${DISMISS_CAP} rows.`;
const NEEDS_REVIEW = "This rule needs a review. Open it and install it from the open row.";

function perfMark(name: string): void {
	try {
		performance.mark(name);
	} catch {
	}
}

function perfMeasure(name: string, startMark: string): void {
	try {
		performance.measure(name, startMark);
	} catch {
	}
	perfClear(startMark, name);
}

function perfClear(mark: string, measure?: string): void {
	try {
		performance.clearMarks(mark);
		if (measure !== undefined) performance.clearMeasures(measure);
	} catch {
	}
}

async function timedFetch(seq: number, url: string, init: RequestInit): Promise<Response> {
	const start = `ssg:rule-inbox:fetch:start:${seq}`;
	perfMark(start);
	try {
		const res = await fetch(url, init);
		perfMeasure("ssg:rule-inbox:fetch", start);
		return res;
	} catch (err) {
		perfClear(start);
		throw err;
	}
}

async function timedRead(seq: number, res: Response): Promise<unknown> {
	const start = `ssg:rule-inbox:parse:start:${seq}`;
	perfMark(start);
	try {
		const body = await readJson(res);
		perfMeasure("ssg:rule-inbox:parse", start);
		return body;
	} catch (err) {
		perfClear(start);
		throw err;
	}
}

function keyOf(p: InboxProposal): string {
	return cardKey(p.id, `${p.sha}:${p.planSha}`);
}

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function parseBlock(value: unknown): InboxBlock | null {
	if (!isRecord(value)) return null;
	const { ruleId, change, oldText, newText } = value;
	if (typeof ruleId !== "string" || typeof newText !== "string") return null;
	if (change !== "add" && change !== "replace") return null;
	const block: InboxBlock = { ruleId, change, newText };
	if (typeof oldText === "string") block.oldText = oldText;
	return block;
}

function textOr(value: unknown): string {
	return typeof value === "string" ? value : "";
}

function parseProposalHead(
	value: Record<string, unknown>,
	older: boolean,
): { id: string; sha: string; status: InboxStatus } | null {
	const { id, sha, status } = value;
	if (typeof id !== "string" || typeof sha !== "string") return null;
	if (!isStatus(status)) return null;
	if (!older && (status === "applied" || status === "superseded")) return null;
	return { id, sha, status };
}

const STATUSES: ReadonlySet<unknown> = new Set(["pending", "invalid", "needs-target", "applied", "superseded"]);

function isStatus(value: unknown): value is InboxStatus {
	return STATUSES.has(value);
}

function stringsOf(value: unknown): string[] {
	return Array.isArray(value) ? value.filter((v): v is string => typeof v === "string" && v !== "") : [];
}

function olderKindOf(value: unknown): OlderKind | null {
	return value === "installed" || value === "superseded" ? value : null;
}

function installedByOf(value: unknown): InstalledBy | null {
	return value === "auto" || value === "human" ? value : null;
}

function failUnreadablePending(proposal: InboxProposal, parsedCount: number): void {
	if (proposal.status !== "pending") return;
	if (proposal.blocks.length === 0 || proposal.blocks.length !== parsedCount) {
		failClosed(proposal, UNREADABLE_BLOCK);
	} else if (proposal.planSha === "") {
		failClosed(proposal, NO_PLAN);
	}
}

function parseProposal(value: unknown, older: boolean): InboxProposal | null {
	if (!isRecord(value)) return null;
	const head = parseProposalHead(value, older);
	if (head === null) return null;
	const { blocks, error } = value;
	const parsedBlocks = Array.isArray(blocks) ? blocks.map(parseBlock) : [];
	const proposal: InboxProposal = {
		id: head.id,
		sha: head.sha,
		planSha: textOr(value["planSha"]),
		source: textOr(value["source"]),
		target: textOr(value["target"]),
		targetRel: textOr(value["targetRel"]),
		status: head.status,
		summary: textOr(value["summary"]),
		blocks: parsedBlocks.filter((b): b is InboxBlock => b !== null),
		...parseTriage(value, head.status),
		newTarget: value["newTarget"] === true,
		thread: parseThreadSummary(value["thread"]),
		olderKind: olderKindOf(value["olderKind"]),
		targetCandidates: stringsOf(value["targetCandidates"]),
		auto: parseAutoState(value["auto"]),
		evidence: parseEvidence(value["evidence"]),
		installedBy: installedByOf(value["installedBy"]),
		...parseReadFields(value),
	};
	if (typeof error === "string") proposal.error = error;
	failUnreadablePending(proposal, parsedBlocks.length);
	return proposal;
}

function failClosed(proposal: InboxProposal, message: string): void {
	proposal.status = "invalid";
	proposal.error = message;
	proposal.bulkSafe = false;
	proposal.reviewRequired = false;
	proposal.auto = null;
}

export function parseInbox(value: unknown): InboxProposal[] | null {
	if (!isRecord(value) || !Array.isArray(value["proposals"])) return null;
	return value["proposals"]
		.map((row) => parseProposal(row, false))
		.filter((p): p is InboxProposal => p !== null);
}

export function parseOlder(value: unknown): InboxProposal[] | null {
	if (!isRecord(value) || !Array.isArray(value["older"])) return null;
	return value["older"]
		.map((row) => parseProposal(row, true))
		.filter((p): p is InboxProposal => p !== null)
		.map((p): InboxProposal => ({ ...p, bucket: "older", olderKind: p.olderKind ?? (p.status === "superseded" ? "superseded" : "installed") }));
}

export function parseOlderMeta(value: unknown): InboxMeta {
	if (!isRecord(value) || !Array.isArray(value["older"])) return { unlisted: 0, truncated: false };
	const total = value["olderTotal"];
	const unlisted =
		typeof total === "number" && Number.isSafeInteger(total) && total > value["older"].length ? total - value["older"].length : 0;
	return { unlisted, truncated: value["olderTruncated"] === true };
}

export interface InboxMeta {
	unlisted: number;
	truncated: boolean;
}

export function parseInboxMeta(value: unknown): InboxMeta {
	if (!isRecord(value) || !Array.isArray(value["proposals"])) return { unlisted: 0, truncated: false };
	const total = value["total"];
	const unlisted =
		typeof total === "number" && Number.isSafeInteger(total) && total > value["proposals"].length
			? total - value["proposals"].length
			: 0;
	return { unlisted, truncated: value["truncated"] === true };
}

const NO_META: InboxMeta = { unlisted: 0, truncated: false };

interface ListExtras {
	counts: BucketCounts | null;
	digest: string | null;
	olderDigest: string | null;
	partial: PartialArchive[] | null;
	unread: number | null;
}

const NO_EXTRAS: ListExtras = { counts: null, digest: null, olderDigest: null, partial: null, unread: null };

function textOrNull(value: unknown): string | null {
	return typeof value === "string" && value !== "" ? value : null;
}

function parseListExtras(value: unknown): ListExtras {
	const body = isRecord(value) ? value : {};
	const counts = parseBucketCounts(value);
	const olderTotal = body["olderTotal"];
	const known = typeof olderTotal === "number" && Number.isSafeInteger(olderTotal) && olderTotal >= 0;
	return {
		counts: counts !== null && known ? { ...counts, older: olderTotal } : counts,
		digest: textOrNull(body["digest"]),
		olderDigest: textOrNull(body["olderDigest"]),
		partial: parsePartialArchives(body),
		unread: parseUnreadCount(value),
	};
}

interface InstallReply {
	installId: string;
	ruleIds: string[];
	target: string;
}

function parseInstallReply(value: unknown): InstallReply | null {
	if (!isRecord(value) || typeof value["installId"] !== "string") return null;
	const ruleIds = Array.isArray(value["ruleIds"])
		? value["ruleIds"].filter((r): r is string => typeof r === "string")
		: [];
	const target = typeof value["target"] === "string" ? value["target"] : "";
	return { installId: value["installId"], ruleIds, target };
}

const readJson = (res: Response): Promise<unknown> => res.json().catch(() => null);

function errorTextOf(value: unknown): string | null {
	if (!isRecord(value)) return null;
	for (const field of ["error", "message"]) {
		const text = value[field];
		if (typeof text === "string" && text.trim() !== "") return sanitize(text);
	}
	return null;
}

function codeOf(value: unknown): string | null {
	return isRecord(value) && typeof value["code"] === "string" ? value["code"] : null;
}

function staleKeyOf(p: InboxProposal): string {
	return p.source || p.targetRel || p.id;
}

function keepLive(prev: ReadonlySet<string>, live: ReadonlySet<string>): ReadonlySet<string> {
	return [...prev].every((k) => live.has(k)) ? prev : new Set([...prev].filter((k) => live.has(k)));
}

function signatureOf(list: readonly InboxProposal[], meta: InboxMeta, extras: ListExtras): string {
	const rows = list
		.map((p) => [keyOf(p), p.status, p.error ?? "", p.summary, p.targetRel, p.blocks.length, triageSig(p)].join("\u0000"))
		.join("\u0001");
	return `${rows}\u0002${meta.unlisted}\u0002${meta.truncated}\u0002${extrasSig(extras)}`;
}

function triageSig(p: InboxProposal): string {
	const flags = [p.bucket, p.kind ?? "", p.bulkSafe, p.reviewRequired, p.supersededBy ?? "", p.targetHint ?? "", p.newTarget];
	return [...flags, riskSig(p), threadSig(p), autoSig(p), readSignature(p)].join("\u0003");
}

function autoSig(p: InboxProposal): string {
	const a = p.auto === null ? "" : [p.auto.eligible, p.auto.reason, p.auto.installAt ?? "", p.auto.hold, p.auto.installId ?? ""].join(",");
	const e = p.evidence === null ? "" : [p.evidence.wouldFire ?? "none", p.evidence.windowDays, p.evidence.low].join(",");
	return [a, e, p.installedBy ?? ""].join("\u0003");
}

function riskSig(p: InboxProposal): string {
	const preview = p.preview === null ? "" : `${p.preview.label}|${p.preview.decisions.join(",")}`;
	const risk = `${p.risk.destructive}|${p.risk.why.join(",")}`;
	const stats = p.stats === null ? "" : Object.values(p.stats).join(",");
	return [preview, p.category, risk, stats, p.bulkWhy ?? ""].join("\u0003");
}

function threadSig(p: InboxProposal): string {
	const thread = p.thread === null ? "" : `${p.thread.count}|${p.thread.last?.ts ?? ""}`;
	const older = `${p.olderKind ?? ""}|${p.targetCandidates.join(",")}`;
	return [thread, older].join("\u0003");
}

function extrasSig(extras: ListExtras): string {
	const counts = extras.counts === null ? "" : Object.values(extras.counts).join(",");
	const partial = (extras.partial ?? []).map((p) => `${p.batchId}:${p.files}`).join(",");
	return `${counts}\u0004${extras.digest ?? ""}\u0004${extras.olderDigest ?? ""}\u0004${partial}\u0004${extras.unread ?? ""}`;
}

function postJson(body: unknown): RequestInit {
	return {
		method: "POST",
		headers: {
			Accept: "application/json",
			"Content-Type": "application/json",
			...csrfHeaders(),
		},
		body: JSON.stringify(body),
	};
}

function ruleIdsOf(proposal: InboxProposal): string[] {
	return [...new Set(proposal.blocks.map((b) => b.ruleId))];
}

function sameBlock(a: InboxBlock, b: InboxBlock): boolean {
	return a.ruleId === b.ruleId && a.change === b.change && a.oldText === b.oldText && a.newText === b.newText;
}

function sameReadFields(a: InboxProposal, b: InboxProposal): boolean {
	return a.read === b.read && a.readAt === b.readAt && a.createdAt === b.createdAt && a.author === b.author;
}

function sameFields(a: InboxProposal, b: InboxProposal): boolean {
	return (
		a.id === b.id &&
		a.sha === b.sha &&
		a.planSha === b.planSha &&
		a.source === b.source &&
		a.target === b.target &&
		a.targetRel === b.targetRel &&
		a.status === b.status &&
		a.summary === b.summary &&
		a.error === b.error &&
		sameReadFields(a, b)
	);
}

function samePreview(a: InboxPreview | null, b: InboxPreview | null): boolean {
	if (a === null || b === null) return a === b;
	return a.label === b.label && a.decisions.join(",") === b.decisions.join(",");
}

function sameRisk(a: InboxRisk, b: InboxRisk): boolean {
	return a.destructive === b.destructive && a.why.join("\u0001") === b.why.join("\u0001");
}

function sameStats(a: InboxStats | null, b: InboxStats | null): boolean {
	if (a === null || b === null) return a === b;
	return Object.values(a).join(",") === Object.values(b).join(",");
}

function sameThread(a: ThreadSummary | null, b: ThreadSummary | null): boolean {
	if (a === null || b === null) return a === b;
	return a.count === b.count && a.last?.ts === b.last?.ts && a.last?.text === b.last?.text;
}

function sameRiskInfo(a: InboxProposal, b: InboxProposal): boolean {
	return a.category === b.category && a.bulkWhy === b.bulkWhy && sameRisk(a.risk, b.risk) && sameStats(a.stats, b.stats);
}

function sameTriageFlags(a: InboxProposal, b: InboxProposal): boolean {
	return (
		a.bucket === b.bucket &&
		a.kind === b.kind &&
		a.bulkSafe === b.bulkSafe &&
		a.reviewRequired === b.reviewRequired &&
		a.supersededBy === b.supersededBy &&
		a.targetHint === b.targetHint &&
		a.newTarget === b.newTarget &&
		a.olderKind === b.olderKind
	);
}

function sameTriage(a: InboxProposal, b: InboxProposal): boolean {
	return (
		sameTriageFlags(a, b) &&
		a.targetCandidates.join("\u0001") === b.targetCandidates.join("\u0001") &&
		sameRiskInfo(a, b) &&
		samePreview(a.preview, b.preview) &&
		sameThread(a.thread, b.thread) &&
		autoSig(a) === autoSig(b)
	);
}

function sameBlocks(a: InboxProposal, b: InboxProposal): boolean {
	return (
		a.blocks.length === b.blocks.length &&
		a.blocks.every((block, i) => {
			const other = b.blocks[i];
			return other !== undefined && sameBlock(block, other);
		})
	);
}

function sameProposal(a: InboxProposal, b: InboxProposal): boolean {
	return sameFields(a, b) && sameTriage(a, b) && sameBlocks(a, b);
}

function rowFor(
	prev: ReadonlyMap<string, Row>,
	key: string,
	proposal: InboxProposal | null,
	state: CardState,
	ruleIds: () => string[],
): Row {
	const old = prev.get(key);
	if (
		old !== undefined &&
		old.state === state &&
		(old.proposal === proposal ||
			(old.proposal !== null && proposal !== null && sameProposal(old.proposal, proposal)))
	) {
		return old;
	}
	return { key, proposal, ruleIds: ruleIds(), state };
}

const IDLE: CardState = { kind: "idle" };
const STALE: CardState = { kind: "error", message: STALE_MESSAGE };

export const RULE_INBOX_SETTLE_MS = 800;

export interface RuleInboxPopupProps {
	pollMs?: number;
	settleMs?: number;
	refreshMs?: number;
	valueDebounceMs?: number;
}

function bucketOfRow(row: Row): InboxBucket {
	return row.proposal === null ? "install" : row.proposal.bucket;
}

function focusAfter(R: InboxRefs, key: string): string {
	const rows = R.rowsRef.current;
	const self = rows.find((r) => r.key === key);
	const onScreen = (r: Row): boolean => r.key === key || R.lowOpenRef.current || !isLowEvidence(r);
	const peers =
		self === undefined ? rows.filter(onScreen) : rows.filter((r) => bucketOfRow(r) === bucketOfRow(self) && onScreen(r));
	const index = peers.findIndex((r) => r.key === key);
	const next = peers[index + 1] ?? peers[index - 1];
	return next === undefined ? "region" : `head:${next.key}`;
}

interface InboxAnswer {
	next: InboxProposal[] | null;
	meta: InboxMeta;
	extras: ListExtras;
	signature: string | null;
	notModified: boolean;
	etag: string | null;
}

async function fetchInbox(seq: number, bucket: InboxBucket, shown: ShownAnswer, full: boolean): Promise<InboxAnswer> {
	const knownEtag = full ? null : shown.etag;
	const got: InboxRead = { next: null, meta: NO_META, extras: NO_EXTRAS, notModified: false, etag: null };
	const controller = new AbortController();
	const cancelTimeout = after(RULE_INBOX_FETCH_TIMEOUT_MS, () => controller.abort());
	try {
		await readInbox(seq, bucket, knownEtag, controller.signal, got);
	} catch {
		got.next = null;
	} finally {
		cancelTimeout();
	}
	return { ...got, signature: got.next === null ? null : signatureOf(got.next, got.meta, got.extras) };
}

type InboxRead = Omit<InboxAnswer, "signature">;

async function readInbox(
	seq: number,
	bucket: InboxBucket,
	knownEtag: string | null,
	signal: AbortSignal,
	got: InboxRead,
): Promise<void> {
	const headers: Record<string, string> = { Accept: "application/json" };
	if (knownEtag !== null) headers["If-None-Match"] = knownEtag;
	const older = bucket === "older";
	const url = older ? olderListUrl(RULE_INBOX_RENDER_CAP) : bucketListUrl(bucket, RULE_INBOX_RENDER_CAP);
	const res = await timedFetch(seq, url, { headers, signal });
	if (res.status === 304 && knownEtag !== null) {
		got.notModified = true;
		got.etag = knownEtag;
	} else if (res.ok) {
		takeBody(await timedRead(seq, res), older, res, got);
	}
}

function takeBody(body: unknown, older: boolean, res: Response, got: InboxRead): void {
	got.next = older ? parseOlder(body) : parseInbox(body);
	if (got.next === null) return;
	got.meta = older ? parseOlderMeta(body) : parseInboxMeta(body);
	got.extras = parseListExtras(body);
	got.etag = res.headers.get("ETag");
}

interface ShownAnswer {
	signature: string | null;
	etag: string | null;
}

function isSameAnswer(answer: InboxAnswer, shown: string | null): boolean {
	return answer.notModified || (answer.signature !== null && answer.signature === shown);
}

function takeAnswer(feed: Feed, answer: InboxAnswer): boolean {
	const same = isSameAnswer(answer, feed.shown.signature);
	feed.shown = { signature: answer.notModified ? feed.shown.signature : answer.signature, etag: answer.etag };
	if (!feed.apply && same) return false;
	feed.apply = false;
	return true;
}

interface Feed {
	latest: number;
	inFlight: boolean;
	shown: ShownAnswer;
	apply: boolean;
}

function newFeed(): Feed {
	return { latest: 0, inFlight: false, shown: { signature: null, etag: null }, apply: false };
}

function undoFocusTarget(
	returned: string | null,
	fallback: string | null,
	next: readonly InboxProposal[] | null,
): string | null {
	if (returned === null || next === null) return null;
	return next.some((p) => keyOf(p) === returned) ? `head:${returned}` : fallback;
}

function openRowGone(R: InboxRefs, list: readonly InboxProposal[]): boolean {
	const openKey = R.openKeyRef.current;
	if (openKey === null) return false;
	if (R.followRef.current?.key === openKey) return false;
	if (R.rowsRef.current.find((r) => r.key === openKey)?.state.kind === "installed") return false;
	return !list.some((p) => keyOf(p) === openKey);
}

function forgetGone(set: Set<string>, live: ReadonlySet<string>): void {
	for (const key of set) if (!live.has(key)) set.delete(key);
}

function liveSetsOf(list: readonly InboxProposal[]): {
	live: Set<string>;
	liveProposals: Set<string>;
	sources: Set<string>;
} {
	return {
		live: new Set(list.map((p) => keyOf(p))),
		liveProposals: new Set(list.map((p) => cardKey(p.id, p.sha))),
		sources: new Set(list.map((p) => staleKeyOf(p))),
	};
}

interface NewLabels {
	created: string[];
	blocked: string[];
}

function noteNewRow(
	row: Row,
	p: InboxProposal,
	seenProposal: Set<string>,
	undone: Set<string>,
	out: NewLabels,
): void {
	const proposalKey = cardKey(p.id, p.sha);
	const replanned = seenProposal.has(proposalKey);
	const label = sanitize(row.ruleIds.join(", ") || p.id);
	if (p.status !== "pending") {
		seenProposal.delete(proposalKey);
		out.blocked.push(label);
		return;
	}
	seenProposal.add(proposalKey);
	if (!undone.delete(row.key) && !replanned) out.created.push(label);
}

function announcementFor(
	rows: readonly Row[],
	seen: Set<string>,
	seenProposal: Set<string>,
	undone: Set<string>,
): string | null {
	const out: NewLabels = { created: [], blocked: [] };
	for (const row of rows) {
		const p = row.proposal;
		if (p === null || seen.has(row.key)) continue;
		seen.add(row.key);
		noteNewRow(row, p, seenProposal, undone, out);
	}
	const parts: string[] = [];
	if (out.created.length > 0) parts.push(`SSG rule created: ${out.created.join(", ")}`);
	if (out.blocked.length > 0) parts.push(`SSG rule staged, not installable: ${out.blocked.join(", ")}`);
	return parts.length > 0 ? parts.join(". ") : null;
}

function NoticeBar({ notice, onClose }: { notice: string | null; onClose(): void }) {
	if (notice === null) return null;
	return (
		<div className="flex shrink-0 items-center justify-between gap-2">
			<p className="text-xs font-mono text-[var(--ds-text-secondary)]">{notice}</p>
			<Button type="button" variant="outline" size="sm" aria-label="Close the notice" onClick={onClose}>
				Close
			</Button>
		</div>
	);
}

interface RowSet {
	rows: Row[];
	waiting: number;
	mounted: number;
}

function buildRows(
	proposals: readonly InboxProposal[] | null,
	dismissed: ReadonlySet<string>,
	cards: Readonly<Record<string, CardState>>,
	stale: ReadonlySet<string>,
	previous: readonly Row[],
	withInstalled: boolean,
): RowSet {
	const prev = new Map(previous.map((r) => [r.key, r] as const));
	const keep = newestInstalledKeys(cards);
	const list = installableFirst(proposals).filter((p) => !dismissed.has(keyOf(p)));
	const listedInstalled = new Set(list.map(keyOf).filter((key) => keep.has(key)));
	const head = withInstalled ? installedOnlyRows(cards, keep, listedInstalled, prev) : [];
	const room = Math.max(0, RULE_INBOX_RENDER_CAP - head.length - listedInstalled.size);
	const rows: Row[] = [];
	let waiting = 0;
	for (const p of list) {
		const key = keyOf(p);
		const state = listedStateOf(p, key, cards, stale);
		if (state.kind === "installed" ? !keep.has(key) : ++waiting > room) continue;
		rows.push(rowFor(prev, key, p, state, () => ruleIdsOf(p)));
	}
	return { rows: [...head, ...rows], waiting, mounted: Math.min(waiting, room) };
}

function newestInstalledKeys(cards: Readonly<Record<string, CardState>>): ReadonlySet<string> {
	const keys = Object.entries(cards)
		.filter(([, state]) => state.kind === "installed")
		.map(([key]) => key);
	return new Set(keys.slice(-RULE_INBOX_INSTALLED_KEEP));
}

function installableFirst(proposals: readonly InboxProposal[] | null): InboxProposal[] {
	const list = proposals ?? [];
	return [...list.filter((p) => p.status === "pending"), ...list.filter((p) => p.status !== "pending")];
}

function listedStateOf(
	p: InboxProposal,
	key: string,
	cards: Readonly<Record<string, CardState>>,
	stale: ReadonlySet<string>,
): CardState {
	return cards[key] ?? (stale.has(staleKeyOf(p)) ? STALE : IDLE);
}

function installedOnlyRows(
	cards: Readonly<Record<string, CardState>>,
	keep: ReadonlySet<string>,
	listed: ReadonlySet<string>,
	prev: ReadonlyMap<string, Row>,
): Row[] {
	const rows: Row[] = [];
	for (const [key, state] of Object.entries(cards)) {
		if (state.kind === "installed" && keep.has(key) && !listed.has(key)) rows.push(rowFor(prev, key, null, state, () => state.ruleIds));
	}
	return rows;
}

type Timer = () => void;
type SetSet = Dispatch<SetStateAction<ReadonlySet<string>>>;

interface InboxRefs {
	aliveRef: RefObject<boolean>;
	seqRef: RefObject<number>;
	busyRef: RefObject<Set<string>>;
	seenRef: RefObject<Set<string>>;
	seenProposalRef: RefObject<Set<string>>;
	timersRef: RefObject<Set<Timer>>;
	openKeyRef: RefObject<string | null>;
	settledKeyRef: RefObject<string | null>;
	settleTimerRef: RefObject<Timer | null>;
	resettleRef: RefObject<(key: string) => void>;
	nodesRef: RefObject<Map<string, HTMLElement>>;
	focusNextRef: RefObject<string | null>;
	followRef: RefObject<FollowInstall | null>;
	refocusRef: RefObject<string | null>;
	undoNextRef: RefObject<string | null>;
	undoneRef: RefObject<Set<string>>;
	staleFocusRef: RefObject<string | null>;
	rowsRef: RefObject<readonly Row[]>;
	afterInstallRef: RefObject<Promise<InboxProposal[] | null> | null>;
	toastTimerRef: RefObject<Timer | null>;
	toastNRef: RefObject<number>;
	refreshTimerRef: RefObject<Timer | null>;
	closedInFlightRef: RefObject<number>;
	holdKeysRef: RefObject<ReadonlySet<string>>;
	writtenRef: RefObject<Map<string, number>>;
	reloadSeqRef: RefObject<Record<InboxBucket, number>>;
	sentPlansRef: RefObject<Set<string>>;
	lowOpenRef: RefObject<boolean>;
}

function noResettle(): void {}

function useInboxRefs(): InboxRefs {
	const made: InboxRefs = {
		aliveRef: useRef(true),
		seqRef: useRef(0),
		busyRef: useRef(new Set<string>()),
		seenRef: useRef(new Set<string>()),
		seenProposalRef: useRef(new Set<string>()),
		timersRef: useRef(new Set<Timer>()),
		openKeyRef: useRef<string | null>(null),
		settledKeyRef: useRef<string | null>(null),
		settleTimerRef: useRef<Timer | null>(null),
		resettleRef: useRef<(key: string) => void>(noResettle),
		nodesRef: useRef(new Map<string, HTMLElement>()),
		focusNextRef: useRef<string | null>(null),
		followRef: useRef<FollowInstall | null>(null),
		refocusRef: useRef<string | null>(null),
		undoNextRef: useRef<string | null>(null),
		undoneRef: useRef(new Set<string>()),
		staleFocusRef: useRef<string | null>(null),
		rowsRef: useRef<readonly Row[]>([]),
		afterInstallRef: useRef<Promise<InboxProposal[] | null> | null>(null),
		toastTimerRef: useRef<Timer | null>(null),
		toastNRef: useRef(0),
		refreshTimerRef: useRef<Timer | null>(null),
		closedInFlightRef: useRef(0),
		holdKeysRef: useRef<ReadonlySet<string>>(new Set()),
		writtenRef: useRef(new Map<string, number>()),
		reloadSeqRef: useRef<Record<InboxBucket, number>>({ install: 0, older: 0, cannot: 0 }),
		sentPlansRef: useRef(new Set<string>()),
		lowOpenRef: useRef(false),
	};
	return useRef(made).current;
}

function useMountEffects(R: InboxRefs): void {
	useEffect(() => {
		try {
			localStorage.removeItem(RULE_INBOX_OPEN_KEY);
		} catch {
		}
	}, []);

	useEffect(() => {
		R.aliveRef.current = true;
		const timers = R.timersRef.current;
		return () => {
			R.aliveRef.current = false;
			for (const timer of timers) timer();
			timers.clear();
		};
	}, [R]);
}

function settleFired(R: InboxRefs, timer: Timer, key: string, setSettledKey: (key: string) => void): void {
	R.timersRef.current.delete(timer);
	if (R.settleTimerRef.current === timer) R.settleTimerRef.current = null;
	if (R.aliveRef.current && R.openKeyRef.current === key) setSettledKey(key);
}

function cancelSettle(R: InboxRefs): void {
	const timer = R.settleTimerRef.current;
	if (timer === null) return;
	timer();
	R.timersRef.current.delete(timer);
	R.settleTimerRef.current = null;
}

function armSettle(R: InboxRefs, settleMs: number, key: string, setSettledKey: (key: string) => void): void {
	if (settleMs <= 0) return;
	const timer = after(settleMs, () => settleFired(R, timer, key, setSettledKey));
	R.settleTimerRef.current = timer;
	R.timersRef.current.add(timer);
}

function useRowOpen(R: InboxRefs, settleMs: number) {
	const [openKey, setOpenKey] = useState<string | null>(null);
	const [settledKey, setSettledKey] = useState<string | null>(null);

	const closeRow = useCallback((): void => {
		cancelSettle(R);
		R.openKeyRef.current = null;
		setOpenKey(null);
		setSettledKey(null);
	}, [R]);

	const startSettle = useCallback((key: string): void => armSettle(R, settleMs, key, setSettledKey), [R, settleMs]);

	const openRow = useCallback(
		(key: string, settled = false): void => {
			if (R.openKeyRef.current === key) return;
			closeRow();
			R.openKeyRef.current = key;
			setOpenKey(key);
			if (settled) {
				setSettledKey(key);
				return;
			}
			startSettle(key);
		},
		[R, closeRow, startSettle],
	);

	const resettle = useCallback(
		(key: string): void => {
			if (R.openKeyRef.current !== key) return;
			cancelSettle(R);
			setSettledKey(null);
			startSettle(key);
		},
		[R, startSettle],
	);

	const closeRowIf = useCallback(
		(key: string): void => {
			if (R.openKeyRef.current === key) closeRow();
		},
		[R, closeRow],
	);

	const onToggleRow = useCallback(
		(key: string): void => {
			if (R.openKeyRef.current === key) {
				closeRow();
				R.focusNextRef.current = `toggle:${key}`;
			} else {
				openRow(key);
			}
		},
		[R, closeRow, openRow],
	);

	useLayoutEffect(() => {
		R.settledKeyRef.current = settledKey;
	}, [R, settledKey]);

	useLayoutEffect(() => {
		R.resettleRef.current = resettle;
	}, [R, resettle]);

	return { openKey, settledKey, closeRow, openRow, closeRowIf, onToggleRow, resettle };
}

interface OpenStatus {
	key: string | null;
	status: string | null;
}

function useResettleOnStatus(R: InboxRefs, openKey: string | null, row: Row | null | undefined): void {
	const seen = useRef<OpenStatus>({ key: null, status: null });
	const status = row?.proposal?.status ?? null;
	useEffect(() => {
		const last = seen.current;
		if (last.key !== openKey) {
			seen.current = { key: openKey, status };
			return;
		}
		if (openKey === null || status === null || last.status === status) return;
		seen.current = { key: openKey, status };
		R.resettleRef.current(openKey);
	}, [R, openKey, status]);
}

function focusIsFree(R: InboxRefs): boolean {
	const active = document.activeElement;
	return (
		active === null ||
		active === document.body ||
		!active.isConnected ||
		(R.nodesRef.current.get("region")?.contains(active) ?? false)
	);
}

function moveFocusNext(R: InboxRefs): void {
	const name = R.focusNextRef.current;
	if (name === null) return;
	R.focusNextRef.current = null;
	if (focusIsFree(R)) R.nodesRef.current.get(name)?.focus();
}

const SCROLL_PARTS = ["head", "body", "install", "dismiss"] as const;

function scrollRowIntoView(R: InboxRefs, openKey: string): void {
	for (const part of SCROLL_PARTS) {
		const node = R.nodesRef.current.get(`${part}:${openKey}`);
		if (node !== undefined && typeof node.scrollIntoView === "function") node.scrollIntoView({ block: "nearest" });
	}
}

function useFocusEffects(R: InboxRefs, openKey: string | null): void {
	useEffect(() => moveFocusNext(R));
	useEffect(() => {
		if (openKey !== null) scrollRowIntoView(R, openKey);
	}, [R, openKey]);
}

interface BucketData {
	proposals: InboxProposal[] | null;
	meta: InboxMeta;
	digest: string | null;
	olderDigest: string | null;
	partial: PartialArchive[] | null;
}

type Lists = Readonly<Record<InboxBucket, BucketData>>;

const NO_DATA: BucketData = { proposals: null, meta: NO_META, digest: null, olderDigest: null, partial: null };

function partialOf(lists: Lists): readonly PartialArchive[] {
	return lists.install.partial ?? lists.older.partial ?? [];
}

function olderDigestOf(lists: Lists): string | null {
	return lists.install.olderDigest ?? lists.older.olderDigest;
}
const NO_LISTS: Lists = { install: NO_DATA, older: NO_DATA, cannot: NO_DATA };

function unionOf(lists: Lists): InboxProposal[] {
	return BUCKETS.flatMap((b) => lists[b].proposals ?? []);
}

function nextCounts(prev: BucketCounts | null, bucket: InboxBucket, answer: InboxAnswer): BucketCounts | null {
	if (answer.extras.counts !== null) return answer.extras.counts;
	return bucket === "install" ? null : prev;
}

interface FeedCtx {
	R: InboxRefs;
	feeds: Record<InboxBucket, Feed>;
	listsRef: RefObject<Lists>;
	sink(bucket: InboxBucket, answer: InboxAnswer, lists: Lists): void;
	setLists(lists: Lists): void;
	setCounts(next: (prev: BucketCounts | null) => BucketCounts | null): void;
	setUnread(unread: number): void;
}

async function runRefresh(ctx: FeedCtx, bucket: InboxBucket, apply: boolean): Promise<InboxProposal[] | null> {
	const { R } = ctx;
	if (!R.aliveRef.current) return null;
	const feed = ctx.feeds[bucket];
	const seq = ++R.seqRef.current;
	feed.latest = seq;
	if (apply) feed.apply = true;
	feed.inFlight = true;
	const answer = await fetchInbox(seq, bucket, feed.shown, feed.apply);
	if (seq === feed.latest) feed.inFlight = false;
	if (!R.aliveRef.current || seq !== feed.latest) return null;
	if (answer.next !== null || answer.notModified) R.reloadSeqRef.current[bucket] = Math.max(R.reloadSeqRef.current[bucket], seq);
	if (!takeAnswer(feed, answer)) return null;
	const data: BucketData = {
		proposals: answer.next,
		meta: answer.meta,
		digest: answer.extras.digest,
		olderDigest: answer.extras.olderDigest,
		partial: answer.extras.partial,
	};
	ctx.listsRef.current = { ...ctx.listsRef.current, [bucket]: data };
	ctx.sink(bucket, answer, ctx.listsRef.current);
	ctx.setLists(ctx.listsRef.current);
	ctx.setCounts((prev) => nextCounts(prev, bucket, answer));
	if (answer.extras.unread !== null) ctx.setUnread(answer.extras.unread);
	return answer.next;
}

function refreshWanted(ctx: FeedCtx, wanted: readonly InboxBucket[], apply: boolean): Promise<InboxProposal[] | null> {
	const head = runRefresh(ctx, "install", apply);
	for (const bucket of wanted) if (bucket !== "install") void runRefresh(ctx, bucket, apply);
	return head;
}

function tabVisible(): boolean {
	return typeof document !== "undefined" && document.visibilityState === "visible";
}

function tickFeeds(ctx: FeedCtx, wanted: readonly InboxBucket[]): void {
	if (!tabVisible()) return;
	for (const bucket of wanted) if (!ctx.feeds[bucket].inFlight) void runRefresh(ctx, bucket, false);
}

function focusFeeds(ctx: FeedCtx, wanted: readonly InboxBucket[]): void {
	for (const bucket of wanted) void runRefresh(ctx, bucket, false);
}

interface FeedArgs {
	pollMs: number;
	R: InboxRefs;
	wanted: readonly InboxBucket[];
	sink(bucket: InboxBucket, answer: InboxAnswer, lists: Lists): void;
}

function useInboxFeeds({ pollMs, R, wanted, sink }: FeedArgs) {
	const [lists, setLists] = useState<Lists>(NO_LISTS);
	const [counts, setCounts] = useState<BucketCounts | null>(null);
	const [unread, setUnread] = useState<number | null>(null);
	const feeds = useRef<Record<InboxBucket, Feed>>({ install: newFeed(), older: newFeed(), cannot: newFeed() });
	const listsRef = useRef<Lists>(NO_LISTS);
	const wantedRef = useRef(wanted);
	const ctx = useMemo<FeedCtx>(
		() => ({ R, feeds: feeds.current, listsRef, sink, setLists, setCounts, setUnread }),
		[R, sink],
	);

	useLayoutEffect(() => {
		wantedRef.current = wanted;
	}, [wanted]);

	const refresh = useCallback((bucket: InboxBucket, apply = false) => runRefresh(ctx, bucket, apply), [ctx]);
	const refreshAll = useCallback((apply = false) => refreshWanted(ctx, wantedRef.current, apply), [ctx]);

	useEffect(() => {
		const tick = (): void => tickFeeds(ctx, wantedRef.current);
		const onFocus = (): void => focusFeeds(ctx, wantedRef.current);
		tick();
		const intervalId = setInterval(tick, pollMs);
		window.addEventListener("focus", onFocus);
		document.addEventListener("visibilitychange", tick);
		return () => {
			clearInterval(intervalId);
			window.removeEventListener("focus", onFocus);
			document.removeEventListener("visibilitychange", tick);
		};
	}, [pollMs, ctx]);

	return { lists, counts, unread, refresh, refreshAll, feeds: ctx.feeds };
}

interface SinkDeps {
	R: InboxRefs;
	closeRow(): void;
	setDismissed: SetSet;
	setStale: SetSet;
}

function reconcileLists(deps: SinkDeps, next: readonly InboxProposal[]): void {
	const { R } = deps;
	const { live, sources } = liveSetsOf(next);
	forgetGone(R.undoneRef.current, live);
	deps.setDismissed((prev) => keepLive(prev, live));
	if (openRowGone(R, next)) deps.closeRow();
	if (R.staleFocusRef.current !== null && !sources.has(R.staleFocusRef.current)) {
		R.staleFocusRef.current = null;
	}
	deps.setStale((prev) => keepLive(prev, sources));
}

function takeUndoFocus(R: InboxRefs, next: readonly InboxProposal[] | null): void {
	const target = undoFocusTarget(R.refocusRef.current, R.undoNextRef.current, next);
	R.refocusRef.current = null;
	R.undoNextRef.current = null;
	if (target !== null) R.focusNextRef.current = target;
}

function sinkAnswer(deps: SinkDeps, bucket: InboxBucket, answer: InboxAnswer, lists: Lists): void {
	if (bucket === "install") takeUndoFocus(deps.R, answer.next);
	const all = unionOf(lists);
	if (answer.next !== null) reconcileLists(deps, all);
	else if (openRowGone(deps.R, all)) deps.closeRow();
}

function useAnswerSink(R: InboxRefs, closeRow: () => void, setDismissed: SetSet, setStale: SetSet) {
	const deps = useMemo<SinkDeps>(() => ({ R, closeRow, setDismissed, setStale }), [R, closeRow, setDismissed, setStale]);
	return useCallback((bucket: InboxBucket, answer: InboxAnswer, lists: Lists) => sinkAnswer(deps, bucket, answer, lists), [deps]);
}

interface RowSets {
	install: RowSet;
	older: RowSet;
	cannot: RowSet;
	flat: Row[];
}

function useRowSets(
	lists: Lists,
	dismissed: ReadonlySet<string>,
	cards: Readonly<Record<string, CardState>>,
	stale: ReadonlySet<string>,
	rowsRef: RefObject<readonly Row[]>,
): RowSets {
	const install = useMemo(
		() => buildRows(lists.install.proposals, dismissed, cards, stale, rowsRef.current, true),
		[lists.install.proposals, dismissed, cards, stale, rowsRef],
	);
	const older = useMemo(
		() => buildRows(lists.older.proposals, dismissed, cards, stale, rowsRef.current, false),
		[lists.older.proposals, dismissed, cards, stale, rowsRef],
	);
	const cannot = useMemo(
		() => buildRows(lists.cannot.proposals, dismissed, cards, stale, rowsRef.current, false),
		[lists.cannot.proposals, dismissed, cards, stale, rowsRef],
	);
	const flat = useMemo(
		() => [...inRenderOrder(install.rows, "install"), ...inRenderOrder(older.rows, "older"), ...inRenderOrder(cannot.rows, "cannot")],
		[install, older, cannot],
	);
	useLayoutEffect(() => {
		rowsRef.current = flat;
	}, [rowsRef, flat]);
	return { install, older, cannot, flat };
}

function useAnnouncements(R: InboxRefs, rows: readonly Row[], announce: (text: string) => void, lists: Lists): void {
	useEffect(() => {
		markHeldSeen(R, rows);
		const text = announcementFor(rows, R.seenRef.current, R.seenProposalRef.current, R.undoneRef.current);
		if (text !== null) announce(text);
		if (lists.install.proposals === null) return;
		const { live, liveProposals } = liveSetsOf(unionOf(lists));
		forgetGone(R.seenRef.current, live);
		forgetGone(R.seenProposalRef.current, liveProposals);
	}, [R, rows, announce, lists]);
}

interface FollowInstall {
	key: string;
	applied: InboxProposal[] | undefined;
}

const FOLLOW_PARTS = ["head", "toggle", "body", "install", "undo", "dismiss"] as const;

function settleFollow(R: InboxRefs, key: string, applied: InboxProposal[] | null): void {
	const follow = R.followRef.current;
	if (follow === null || follow.key !== key) return;
	if (applied === null) R.followRef.current = null;
	else follow.applied = applied;
}

function followFocusIsFree(R: InboxRefs, key: string): boolean {
	const active = document.activeElement;
	if (active === null || active === document.body || !active.isConnected) return true;
	return FOLLOW_PARTS.some((part) => R.nodesRef.current.get(`${part}:${key}`)?.contains(active) ?? false);
}

function useFollowInstalled(R: InboxRefs, lists: Lists): void {
	useEffect(() => {
		const follow = R.followRef.current;
		if (follow === null || follow.applied === undefined) return;
		R.followRef.current = null;
		if (lists.install.proposals !== follow.applied) return;
		const undo = R.nodesRef.current.get(`undo:${follow.key}`);
		if (undo === undefined) return;
		if (typeof undo.scrollIntoView === "function") undo.scrollIntoView({ block: "nearest" });
		if (followFocusIsFree(R, follow.key)) undo.focus();
	}, [R, lists]);
}

function selectableOf(row: Row): string | null {
	if (row.proposal === null || row.state.kind === "installed" || row.proposal.olderKind !== null) return null;
	return selKey(row.proposal.id, row.proposal.sha);
}

function selectableKeys(rows: readonly Row[]): string[] {
	return rows.flatMap((row) => {
		const key = selectableOf(row);
		return key === null ? [] : [key];
	});
}

type Pool = ReadonlyMap<string, InboxProposal>;

const NO_POOL: Pool = new Map();

function spareProposals(
	list: readonly InboxProposal[] | null,
	hidden: ReadonlySet<string>,
	cards: Readonly<Record<string, CardState>>,
	pool: Pool,
): InboxProposal[] {
	const seen = new Set<string>();
	const out: InboxProposal[] = [];
	for (const p of [...(list ?? []), ...pool.values()]) {
		const key = selKey(p.id, p.sha);
		if (seen.has(key) || hidden.has(keyOf(p)) || cards[keyOf(p)]?.kind === "installed") continue;
		seen.add(key);
		out.push(p);
	}
	return out;
}

function selectedProposals(rows: readonly Row[], selected: ReadonlySet<string>, spare: readonly InboxProposal[]): InboxProposal[] {
	const shown = rows.flatMap((row) => (row.proposal !== null && selected.has(selectableOf(row) ?? "") ? [row.proposal] : []));
	const have = new Set(selectableKeys(rows));
	const extra = spare.filter((p) => selected.has(selKey(p.id, p.sha)) && !have.has(selKey(p.id, p.sha)));
	return [...shown, ...extra];
}

interface UndoStep {
	batchId: string;
	keys: readonly string[];
}

interface UndoToast {
	n: number;
	kind: "ignore" | "install" | "archive";
	steps: readonly UndoStep[];
	text: string;
}

type ConfirmMode = "install" | "ignore" | "archive";

interface ConfirmState {
	mode: ConfirmMode;
	bucket: InboxBucket | null;
	count: number;
	digest: string | null;
	error: string | null;
	busy: boolean;
	progress: string | null;
}

interface RefusedRule {
	name: string;
	reason: string;
}

interface InstallRunResult {
	summary: string;
	refused: readonly RefusedRule[];
	stopped: string | null;
}

interface BatchOutcome {
	error: string | null;
	code: string | null;
	count: number | null;
	digest: string | null;
}

const DONE: BatchOutcome = { error: null, code: null, count: null, digest: null };

function failed(error: string, code: string | null = null): BatchOutcome {
	return { error, code, count: null, digest: null };
}

const networkError = (verb: string): string => `${verb} failed. Check the connection and try again.`;

interface FlowCtx {
	R: InboxRefs;
	setCard(key: string, state: CardState): void;
	fail(key: string, control: string, message: string): void;
	markStale(p: InboxProposal, key: string, next: string): void;
	drop(key: string, next: string, soon?: boolean): void;
	announce(text: string): void;
	setNotice(text: string | null): void;
	setToast(toast: UndoToast | null): void;
	setResult(result: InstallRunResult | null): void;
	listedKeys(): ReadonlySet<string>;
	hide(keys: readonly string[]): void;
	unhide(keys: readonly string[]): void;
	refreshAll(apply: boolean): Promise<InboxProposal[] | null>;
	clearSelection(): void;
	deselect(keys: readonly string[]): void;
	lock(key: string): boolean;
}

function clearToast(ctx: FlowCtx): void {
	const { R } = ctx;
	if (R.toastTimerRef.current !== null) {
		R.toastTimerRef.current();
		R.timersRef.current.delete(R.toastTimerRef.current);
		R.toastTimerRef.current = null;
	}
	R.toastNRef.current = 0;
	ctx.setToast(null);
}

function clearToastIfCurrent(ctx: FlowCtx, toast: UndoToast): void {
	if (ctx.R.toastNRef.current === toast.n) clearToast(ctx);
}

function showToast(ctx: FlowCtx, toast: Omit<UndoToast, "n">): void {
	const { R } = ctx;
	clearToast(ctx);
	const n = ++R.seqRef.current;
	R.toastNRef.current = n;
	ctx.setToast({ ...toast, n });
	const timer = after(RULE_INBOX_UNDO_MS, () => {
		R.timersRef.current.delete(timer);
		if (R.toastTimerRef.current === timer) clearToast(ctx);
	});
	R.toastTimerRef.current = timer;
	R.timersRef.current.add(timer);
}

function firstItem(call: BatchCall): BatchItemResult | undefined {
	return call.status === 200 ? call.reply?.results[0] : undefined;
}

type ItemVerdict = "ok" | "stale" | "gone" | "applied" | "failed";

function verdictOf(item: BatchItemResult | undefined): ItemVerdict {
	if (item === undefined) return "failed";
	if (item.ok) return "ok";
	if (item.code === "stale") return "stale";
	if (item.code === "not_found") return "gone";
	return item.code === "applied" ? "applied" : "failed";
}

function failTextOf(call: BatchCall, verb: string): string {
	const error = call.reply?.results.find((r) => !r.ok && r.code !== "not_attempted")?.error ?? null;
	if (error !== null) return sanitize(error);
	if (call.status === 200) return call.reply === null ? `${verb} failed. The reply was not recognized.` : `${verb} failed.`;
	return errorTextOf(call.body) ?? `${verb} failed (HTTP ${call.status}).`;
}

function dropGone(ctx: FlowCtx, key: string, next: string, text: string): void {
	ctx.announce(text);
	ctx.setNotice(text);
	ctx.drop(key, next);
}

function ignoreFailed(ctx: FlowCtx, p: InboxProposal, key: string, next: string, verdict: ItemVerdict, call: BatchCall): void {
	if (verdict === "stale") return ctx.markStale(p, key, next);
	if (verdict === "gone") return dropGone(ctx, key, next, GONE_MESSAGE);
	if (verdict === "applied") return dropGone(ctx, key, next, "Already installed.");
	ctx.fail(key, "dismiss", failTextOf(call, "Ignore"));
}

async function ignoreRow(ctx: FlowCtx, p: InboxProposal, key: string, next: string): Promise<void> {
	ctx.setCard(key, { kind: "busy" });
	const call = await callBatch(BATCH_URL.dismiss, { items: [{ id: p.id, sha: p.sha }] });
	if (!ctx.R.aliveRef.current) return;
	if (call === null) return ctx.fail(key, "dismiss", networkError("Ignore"));
	const verdict = verdictOf(firstItem(call));
	if (verdict !== "ok") return ignoreFailed(ctx, p, key, next, verdict, call);
	const text = `Ignored ${sanitize(ruleIdsOf(p).join(", ") || p.id)}.`;
	ctx.announce(text);
	ctx.drop(key, next);
	const batchId = call.reply?.batchId ?? "";
	if (batchId !== "") showToast(ctx, { kind: "ignore", steps: [{ batchId, keys: [key] }], text });
}

function okKeys(items: readonly InboxProposal[], reply: BatchReply): string[] {
	const ok = new Set(reply.results.filter((r) => r.ok).map((r) => r.id));
	return items.filter((p) => ok.has(p.id)).map(keyOf);
}

function refusalOf(call: BatchCall, verb: string): BatchOutcome {
	const reply = call.reply;
	if (reply?.code === "digest_moved") return movedOutcome(reply);
	return failed(reply?.code === "batch_cap" ? CAP_MESSAGE : failTextOf(call, verb), refusalCodeOf(call));
}

function withStop(text: string): string {
	return /[.!?]$/.test(text) ? text : `${text}.`;
}

function notBulkSafeText(items: readonly InboxProposal[], reply: BatchReply): string | null {
	const byId = new Map(items.map((p) => [p.id, p] as const));
	const lines = refusedResults(reply)
		.map((r) => {
			const row = byId.get(r.id);
			const name = sanitize(row === undefined ? r.id : ruleIdsOf(row).join(", "));
			return `${name}: ${withStop(sanitize(r.error ?? NEEDS_REVIEW))}`;
		});
	if (lines.length === 0) return null;
	const many = lines.length > 1;
	return `Nothing was installed. The daemon refused ${lines.length} ${many ? "rules" : "rule"}. ${lines.join(" ")} Review ${many ? "each" : "it"} on its own row. ${many ? "They are" : "It is"} no longer selected.`;
}

function refusedResults(reply: BatchReply): BatchReply["results"] {
	return reply.results.filter((r) => !r.ok && r.code === "not_bulk_safe");
}

function refusedSelKeys(items: readonly InboxProposal[], reply: BatchReply): string[] {
	const refused = new Set(refusedResults(reply).map((r) => r.id));
	return items.filter((p) => refused.has(p.id)).map((p) => selKey(p.id, p.sha));
}

function installRefusal(ctx: FlowCtx, items: readonly InboxProposal[], call: BatchCall, closed: boolean): BatchOutcome {
	const reply = call.reply;
	if (closed || reply === null || reply.code !== "not_bulk_safe") return refusalOf(call, "Install");
	const text = notBulkSafeText(items, reply);
	if (text === null) return refusalOf(call, "Install");
	ctx.deselect(refusedSelKeys(items, reply));
	return failed(text, "not_bulk_safe");
}

function movedOutcome(reply: BatchReply): BatchOutcome {
	const text = `The bucket changed. ${reply.count ?? 0} rules now. Check the count and confirm again.`;
	return { error: text, code: reply.code, count: reply.count, digest: reply.digest };
}

function refusalCodeOf(call: BatchCall): string | null {
	const first = call.reply?.results.find((r) => !r.ok && r.code !== "not_attempted");
	return first?.code ?? call.reply?.code ?? null;
}

interface DismissRequest {
	rows: readonly InboxProposal[];
	bucket: InboxBucket | null;
	digest: string | null;
}

async function runBatchDismiss(ctx: FlowCtx, req: DismissRequest): Promise<BatchOutcome> {
	const body = req.bucket === null ? dismissItemsBody(req.rows) : dismissBucketBody(req.bucket, req.digest ?? "");
	if (body === null) return failed(CAP_MESSAGE, "batch_cap");
	const call = await callBatch(BATCH_URL.dismiss, body);
	if (!ctx.R.aliveRef.current) return DONE;
	if (call === null) return failed(networkError("Ignore"));
	if (call.status !== 200 || call.reply === null) return refusalOf(call, "Ignore");
	const keys = okKeys(req.rows, call.reply);
	const text = batchSummaryText("Ignored", summarizeResults(call.reply.results));
	ctx.hide(keys);
	ctx.announce(text);
	if (call.reply.batchId !== "") showToast(ctx, { kind: "ignore", steps: [{ batchId: call.reply.batchId, keys }], text });
	ctx.clearSelection();
	void ctx.refreshAll(true);
	return DONE;
}

async function runArchive(ctx: FlowCtx, digest: string | null): Promise<BatchOutcome> {
	const call = await callBatch(BATCH_URL.archive, { digest: digest ?? "" });
	if (!ctx.R.aliveRef.current) return DONE;
	if (call === null) return failed(networkError("Clear"));
	if (call.status !== 200 || call.reply === null) return refusalOf(call, "Clear");
	const count = call.reply.count ?? 0;
	const text = `Cleared ${count} installed and older ${count === 1 ? "rule" : "rules"}.`;
	ctx.announce(text);
	if (call.reply.batchId !== "") showToast(ctx, { kind: "archive", steps: [{ batchId: call.reply.batchId, keys: [] }], text });
	void ctx.refreshAll(true);
	return DONE;
}

function installedText(items: readonly InboxProposal[], reply: BatchReply): string {
	const only = items.length === 1 ? items[0] : undefined;
	if (only === undefined) return batchSummaryText("Installed", summarizeResults(reply.results));
	return `Installed ${sanitize(ruleIdsOf(only).join(", "))} into ${sanitize(only.targetRel)}. Rules synced.`;
}

const CLOSED_DROP_CODES: ReadonlySet<string | null> = new Set(["stale", "not_found", "applied"]);

async function runClosedInstall(ctx: FlowCtx, items: readonly InboxProposal[]): Promise<BatchOutcome> {
	const body = installItemsBody(items);
	if (body === null) return failed(NEEDS_REVIEW, "not_bulk_safe");
	const call = await callBatch(BATCH_URL.install, body);
	if (!ctx.R.aliveRef.current) return DONE;
	if (call === null) return failed(networkError("Install"));
	if (call.status !== 200 || call.reply === null) {
		const out = installRefusal(ctx, items, call, true);
		if (!CLOSED_DROP_CODES.has(out.code ?? null)) void ctx.refreshAll(true);
		return out;
	}
	const keys = items.map(keyOf);
	const text = installedText(items, call.reply);
	noteInstall(ctx.R, items.map((p) => p.target));
	ctx.hide(keys);
	ctx.announce(text);
	showToast(ctx, { kind: "install", steps: [{ batchId: call.reply.batchId, keys }], text });
	ctx.clearSelection();
	return DONE;
}

interface InstallRun {
	keys: string[];
	steps: UndoStep[];
	refused: RefusedRule[];
	targets: string[];
}

const NO_ANSWER = "The daemon gave no answer for this rule.";

const STAGED_CHANGED = "The staged file changed during the run. Review it on its own row.";
const NOT_LISTED_AGAIN = "The daemon did not list this rule again. Review it on its own row.";

function refusedRule(p: InboxProposal, reason: string): RefusedRule {
	return { name: sanitize(ruleIdsOf(p).join(", ") || p.id), reason: withStop(sanitize(reason)) };
}

function takeChunk(run: InstallRun, chunk: readonly InboxProposal[], reply: BatchReply): void {
	const byId = new Map(reply.results.map((r) => [r.id, r] as const));
	const keys: string[] = [];
	for (const p of chunk) {
		const result = byId.get(p.id);
		if (result?.ok === true) {
			keys.push(keyOf(p));
			run.targets.push(p.target);
		} else {
			run.refused.push(refusedRule(p, result?.error ?? NO_ANSWER));
		}
	}
	run.keys.push(...keys);
	if (keys.length > 0 && reply.batchId !== "") run.steps.push({ batchId: reply.batchId, keys });
}

function runText(result: InstallRunResult): string {
	const refused = result.refused.map((r) => `${r.name}: ${r.reason}`).join(" ");
	const head = result.refused.length === 0 ? "" : ` ${result.refused.length} ${result.refused.length === 1 ? "rule was" : "rules were"} refused. ${refused}`;
	return `${result.summary}${result.stopped === null ? "" : ` ${result.stopped}`}${head}`;
}

const NO_HELD: ReadonlySet<string> = new Set<string>();

function markHeldSeen(R: InboxRefs, rows: readonly Row[]): void {
	const held = R.holdKeysRef.current;
	if (held.size === 0) return;
	for (const row of rows) {
		const p = row.proposal;
		if (p === null || !held.has(cardKey(p.id, p.sha))) continue;
		R.seenRef.current.add(row.key);
		R.seenProposalRef.current.add(cardKey(p.id, p.sha));
	}
}

const HOLD_CREATED_MS = 2000;

function holdCreated(R: InboxRefs, listed: ReadonlySet<string>): void {
	R.holdKeysRef.current = listed;
	const timer = after(HOLD_CREATED_MS, () => {
		R.timersRef.current.delete(timer);
		R.holdKeysRef.current = NO_HELD;
	});
	R.timersRef.current.add(timer);
}

function finishRun(ctx: FlowCtx, run: InstallRun, total: number, stopped: string | null): BatchOutcome {
	const result: InstallRunResult = { summary: `Installed ${run.keys.length} of ${total}.`, refused: run.refused, stopped };
	noteInstall(ctx.R, run.targets);
	ctx.hide(run.keys);
	ctx.setResult(result);
	ctx.announce(runText(result));
	holdCreated(ctx.R, ctx.listedKeys());
	if (run.steps.length > 0) showToast(ctx, { kind: "install", steps: [...run.steps].reverse(), text: result.summary });
	ctx.clearSelection();
	void ctx.refreshAll(true);
	return DONE;
}

function firstChunkFailed(ctx: FlowCtx, chunk: readonly InboxProposal[], call: BatchCall | null): BatchOutcome {
	if (call === null) return failed(networkError("Install"));
	const out = installRefusal(ctx, chunk, call, false);
	void ctx.refreshAll(true);
	return out;
}

function planKeyOf(target: string, planSha: string): string {
	return `${target}\u0000${planSha}`;
}

function noteInstall(R: InboxRefs, targets: readonly string[]): void {
	const seq = ++R.seqRef.current;
	for (const target of targets) if (target !== "") R.writtenRef.current.set(target, seq);
}

function sameFile(a: string, b: string): boolean {
	return a === b || a.endsWith(`/${b}`) || b.endsWith(`/${a}`);
}

function writtenSinceReload(R: InboxRefs, bucket: InboxBucket, target: string): boolean {
	const reloaded = R.reloadSeqRef.current[bucket];
	return [...R.writtenRef.current].some(([file, seq]) => seq > reloaded && sameFile(file, target));
}

async function latestPlan(R: InboxRefs, p: InboxProposal, target: string): Promise<{ planSha: string } | { refused: string }> {
	const old = writtenSinceReload(R, p.bucket, target);
	if (!old && !R.sentPlansRef.current.has(planKeyOf(target, p.planSha))) return { planSha: p.planSha };
	const fresh = await pagedRows(`bucket=${p.bucket}`, (q) => q.id === p.id);
	if (fresh === null) return { planSha: p.planSha };
	const now = fresh.rows.find((q) => q.id === p.id);
	if (now === undefined) return { refused: NOT_LISTED_AGAIN };
	if (now.sha !== p.sha || now.planSha === "") return { refused: STAGED_CHANGED };
	return { planSha: now.planSha };
}

async function repinChunk(
	chunk: readonly InboxProposal[],
	written: ReadonlySet<string>,
): Promise<{ send: InboxProposal[]; refused: RefusedRule[] }> {
	if (!chunk.some((p) => written.has(p.target))) return { send: [...chunk], refused: [] };
	const fresh = await pagedRows("bulkSafe=1");
	if (fresh === null) return { send: [...chunk], refused: [] };
	const byId = new Map(fresh.rows.map((p) => [p.id, p] as const));
	const send: InboxProposal[] = [];
	const refused: RefusedRule[] = [];
	for (const p of chunk) {
		if (!written.has(p.target)) {
			send.push(p);
			continue;
		}
		const now = byId.get(p.id);
		if (now === undefined) refused.push(refusedRule(p, NOT_LISTED_AGAIN));
		else if (now.sha !== p.sha || now.planSha === "") refused.push(refusedRule(p, STAGED_CHANGED));
		else send.push({ ...p, planSha: now.planSha });
	}
	return { send, refused };
}

async function runInstallRun(ctx: FlowCtx, items: readonly InboxProposal[], onProgress: (text: string) => void): Promise<BatchOutcome> {
	const run: InstallRun = { keys: [], steps: [], refused: [], targets: [] };
	const written = new Set<string>();
	let reached = 0;
	for (const [index, chunk] of chunksByTarget(items).entries()) {
		reached += chunk.length;
		onProgress(`Installing ${reached} of ${items.length}…`);
		const out = await runOneChunk(ctx, run, { chunk, index, total: items.length }, written);
		if (out !== null) return out;
	}
	return finishRun(ctx, run, items.length, null);
}

interface ChunkAt {
	chunk: readonly InboxProposal[];
	index: number;
	total: number;
}

function readableReply(call: BatchCall | null): BatchReply | null {
	return call !== null && call.status === 200 ? call.reply : null;
}

function stopReasonOf(call: BatchCall | null): string {
	if (call === null) return networkError("Install");
	return refusalOf(call, "Install").error ?? "Install failed.";
}

function stopRun(ctx: FlowCtx, run: InstallRun, at: ChunkAt, first: () => BatchOutcome, why: string): BatchOutcome {
	return at.index === 0 ? first() : finishRun(ctx, run, at.total, `Install stopped. ${withStop(why)}`);
}

async function runOneChunk(ctx: FlowCtx, run: InstallRun, at: ChunkAt, written: Set<string>): Promise<BatchOutcome | null> {
	const pinned = await repinChunk(at.chunk, written);
	if (!ctx.R.aliveRef.current) return DONE;
	run.refused.push(...pinned.refused);
	if (pinned.send.length === 0) return null;
	const body = installItemsBody(pinned.send, true);
	if (body === null) return stopRun(ctx, run, at, () => failed(NEEDS_REVIEW, "not_bulk_safe"), NEEDS_REVIEW);
	const call = await callBatch(BATCH_URL.install, body);
	if (!ctx.R.aliveRef.current) return DONE;
	for (const p of pinned.send) written.add(p.target);
	const reply = readableReply(call);
	if (reply === null) return stopRun(ctx, run, at, () => firstChunkFailed(ctx, at.chunk, call), stopReasonOf(call));
	const sent = new Set(pinned.send.map((p) => p.id));
	takeChunk(run, at.chunk.filter((p) => sent.has(p.id)), reply);
	return null;
}

function closedInstallFailed(ctx: FlowCtx, p: InboxProposal, key: string, next: string, out: BatchOutcome): void {
	if (out.code === "stale") return ctx.markStale(p, key, next);
	if (out.code === "not_found") return dropGone(ctx, key, next, GONE_MESSAGE);
	if (out.code === "applied") return dropGone(ctx, key, next, "Already installed.");
	ctx.fail(key, "install", out.error ?? "Install failed.");
}

async function installClosed(ctx: FlowCtx, p: InboxProposal, key: string, next: string): Promise<void> {
	const { R } = ctx;
	ctx.setCard(key, { kind: "busy" });
	R.closedInFlightRef.current += 1;
	try {
		const plan = await latestPlan(R, p, p.target);
		if (!R.aliveRef.current) return;
		if ("refused" in plan) return ctx.fail(key, "install", plan.refused);
		R.sentPlansRef.current.add(planKeyOf(p.target, plan.planSha));
		const out = await runClosedInstall(ctx, [{ ...p, planSha: plan.planSha }]);
		if (!R.aliveRef.current) return;
		if (out.error !== null) return closedInstallFailed(ctx, p, key, next, out);
		ctx.drop(key, next, true);
	} finally {
		R.closedInFlightRef.current -= 1;
	}
}

function undoFailed(ctx: FlowCtx, toast: UndoToast, text: string): void {
	ctx.announce(text);
	if (ctx.R.toastNRef.current === toast.n) ctx.setToast({ ...toast, text });
}

const BATCH_LOCK = "batch-confirm";

const UNDO_LOCK = "undo-toast";

const UNDO_UNRECORDED_NOTE = "The undo history was not saved.";

function giveRowsBack(ctx: FlowCtx, toast: UndoToast): void {
	const { R } = ctx;
	const keys = toast.steps.flatMap((step) => step.keys);
	for (const key of keys) {
		R.seenRef.current.delete(key);
		R.undoneRef.current.add(key);
	}
	ctx.unhide(keys);
}

function undoDone(ctx: FlowCtx, toast: UndoToast, reply: BatchReply, note: string): void {
	giveRowsBack(ctx, toast);
	const listed = toast.kind !== "install";
	const verb = listed ? "Restored" : "Undid";
	const ok = listed ? reply.restored.length : reply.results.filter((r) => r.ok).length;
	const text = batchSummaryText(verb, { ok, already: 0, stale: reply.skipped.length, gone: 0, failed: 0 });
	ctx.announce(note === "" ? text : `${text} ${note}`);
	if (note !== "") ctx.setNotice(`${text} ${note}`);
	clearToastIfCurrent(ctx, toast);
	void ctx.refreshAll(true);
}

function undoChangedFiles(ctx: FlowCtx, toast: UndoToast, call: BatchCall): void {
	const [failedStep, ...older] = toast.steps;
	const keep = older.length > 0 && failedStep !== undefined;
	const detail = errorTextOf(call.body);
	const noReload = isRecord(call.body) && call.body["daemon_reloaded"] === false ? " The daemon did not reload the rules." : "";
	const tail = keep ? " Undo goes on with the older steps." : " Undo is not offered again.";
	const text = `Undo changed the rules files and then failed.${tail}${detail === null ? "" : ` ${detail}`}${noReload}`;
	ctx.announce(text);
	ctx.setNotice(text);
	if (keep) {
		giveRowsBack(ctx, { ...toast, steps: [failedStep] });
		if (ctx.R.toastNRef.current === toast.n) ctx.setToast({ ...toast, steps: older });
	} else {
		giveRowsBack(ctx, toast);
		clearToastIfCurrent(ctx, toast);
	}
	void ctx.refreshAll(true);
}

function filesChanged(call: BatchCall): boolean {
	return isRecord(call.body) && typeof call.body["daemon_reloaded"] === "boolean";
}

function mergeReplies(replies: readonly BatchReply[]): BatchReply {
	const [first, ...rest] = replies;
	if (first === undefined) return { batchId: "", results: [], restored: [], skipped: [], tag: "", counts: null, count: null, digest: null, code: null };
	return {
		...first,
		results: replies.flatMap((r) => r.results),
		restored: replies.flatMap((r) => r.restored),
		skipped: replies.flatMap((r) => r.skipped),
		code: rest.length === 0 ? first.code : null,
	};
}

function undoUrlOf(kind: UndoToast["kind"]): string {
	if (kind === "ignore") return BATCH_URL.undismiss;
	return kind === "archive" ? BATCH_URL.unarchive : BATCH_URL.undo;
}

async function undoBatch(ctx: FlowCtx, toast: UndoToast): Promise<void> {
	const url = undoUrlOf(toast.kind);
	const replies: BatchReply[] = [];
	let note = "";
	for (const [index, step] of toast.steps.entries()) {
		const call = await callBatch(url, batchIdBody(step.batchId));
		if (!ctx.R.aliveRef.current) return;
		const got = undoStepReply(call);
		if (got === null) return undoStepFailed(ctx, toast, index, call);
		replies.push(got.reply);
		if (got.note !== "") note = got.note;
	}
	undoDone(ctx, toast, mergeReplies(replies), note);
}

function undoPartial(ctx: FlowCtx, partial: readonly PartialArchive[]): Promise<void> {
	const toast: Omit<UndoToast, "n"> = {
		kind: "archive",
		steps: partial.map((p) => ({ batchId: p.batchId, keys: [] })),
		text: "Restoring the files that stayed archived.",
	};
	showToast(ctx, toast);
	return undoBatch(ctx, { ...toast, n: ctx.R.toastNRef.current });
}

function undoStepReply(call: BatchCall | null): { reply: BatchReply; note: string } | null {
	if (call === null || call.reply === null) return null;
	if (call.status === 200) return { reply: call.reply, note: "" };
	return call.status === 500 && call.reply.code === "undo_unrecorded" ? { reply: call.reply, note: UNDO_UNRECORDED_NOTE } : null;
}

function undoStepFailed(ctx: FlowCtx, toast: UndoToast, index: number, call: BatchCall | null): void {
	if (index > 0) giveRowsBack(ctx, { ...toast, steps: toast.steps.slice(0, index) });
	const left: UndoToast = { ...toast, steps: toast.steps.slice(index) };
	if (call === null) undoFailed(ctx, left, networkError("Undo"));
	else undoRefused(ctx, left, call);
}

function undoRefused(ctx: FlowCtx, toast: UndoToast, call: BatchCall): void {
	if (filesChanged(call)) return undoChangedFiles(ctx, toast, call);
	void ctx.refreshAll(true);
	undoFailed(ctx, toast, errorTextOf(call.body) ?? `Undo failed (HTTP ${call.status}).`);
}

function installProposals(rows: readonly Row[], lowOpen: boolean, keepId: string): InboxProposal[] {
	return rows.flatMap((r) => {
		const p = r.proposal;
		if (p === null || p.bucket !== "install") return [];
		return lowOpen || !isLowEvidence(r) || p.id === keepId ? [p] : [];
	});
}

function takeAfterInstall(R: InboxRefs): Promise<InboxProposal[] | null> | null {
	const pending = R.afterInstallRef.current;
	R.afterInstallRef.current = null;
	return pending;
}

async function runInstallNext(
	R: InboxRefs,
	install: (p: InboxProposal, next: string) => Promise<void>,
	openRow: (key: string, settled?: boolean) => void,
	key: string,
): Promise<void> {
	const p = pendingRowProposal(R, key);
	if (p === null) return;
	const nextId = nextReviewId(installProposals(R.rowsRef.current, R.lowOpenRef.current, p.id), p.id);
	takeAfterInstall(R);
	await install(p, focusAfter(R, key));
	const reload = takeAfterInstall(R);
	if (reload === null || nextId === null) return;
	openNextRow(R, openRow, await reload, nextId);
}

function pendingRowProposal(R: InboxRefs, key: string): InboxProposal | null {
	const p = R.rowsRef.current.find((r) => r.key === key)?.proposal;
	return p !== null && p !== undefined && p.status === "pending" ? p : null;
}

function openNextRow(
	R: InboxRefs,
	openRow: (key: string, settled?: boolean) => void,
	list: readonly InboxProposal[] | null,
	nextId: string,
): void {
	const next = list?.find((q) => q.id === nextId && q.status === "pending");
	if (next !== undefined && next.evidence?.low === true && !R.lowOpenRef.current) return;
	if (next !== undefined && R.aliveRef.current) openRow(keyOf(next), next.bulkSafe && !next.risk.destructive);
}

interface FlowArgs {
	R: InboxRefs;
	prim: CardPrimitives;
	setDismissed: SetSet;
	refreshAll(apply: boolean): Promise<InboxProposal[] | null>;
	clearSelection(): void;
	deselect(keys: readonly string[]): void;
	setResult(result: InstallRunResult | null): void;
	listedKeys(): ReadonlySet<string>;
	onBatchConfirmed(): void;
	selected: readonly InboxProposal[];
	bucketRows(bucket: InboxBucket): { rows: readonly InboxProposal[]; count: number; digest: string | null };
}

function useBatchFlows(a: FlowArgs) {
	const { R, prim, setDismissed } = a;
	const [toast, setToast] = useState<UndoToast | null>(null);
	const [confirm, setConfirm] = useState<ConfirmState | null>(null);
	const ctx = useMemo<FlowCtx>(
		() => ({
			R,
			setCard: prim.setCard,
			fail: prim.fail,
			markStale: prim.markStale,
			drop: prim.drop,
			announce: prim.announce,
			setNotice: prim.setNotice,
			setToast,
			setResult: a.setResult,
			listedKeys: a.listedKeys,
			hide: (keys) => setDismissed((prev) => new Set([...prev, ...keys])),
			unhide: (keys) => setDismissed((prev) => new Set([...prev].filter((k) => !keys.includes(k)))),
			refreshAll: a.refreshAll,
			clearSelection: a.clearSelection,
			deselect: a.deselect,
			lock: prim.lock,
		}),
		[R, prim, setDismissed, a.refreshAll, a.clearSelection, a.deselect, a.setResult, a.listedKeys],
	);

	const onIgnore = useCallback(
		(key: string): void => {
			const p = listedProposal(R, key);
			if (p === null) return;
			runFlowLocked(ctx, key, () => ignoreRow(ctx, p, key, focusAfter(R, key)));
		},
		[R, ctx],
	);

	const onInstallClosed = useCallback(
		(key: string): void => {
			const p = listedProposal(R, key);
			if (p === null) return;
			runFlowLocked(ctx, key, () => installClosed(ctx, p, key, focusAfter(R, key)));
		},
		[R, ctx],
	);

	const onUndoToast = useCallback((): void => {
		if (toast === null) return;
		runFlowLocked(ctx, UNDO_LOCK, () => undoBatch(ctx, toast));
	}, [ctx, toast]);

	const onUndoPartial = useCallback(
		(partial: readonly PartialArchive[]): void => {
			if (partial.length === 0) return;
			runFlowLocked(ctx, UNDO_LOCK, () => undoPartial(ctx, partial));
		},
		[ctx],
	);

	const openConfirm = useCallback(
		(mode: ConfirmMode, bucket: InboxBucket | null): void => setConfirm(confirmFor(a, mode, bucket)),
		// eslint-disable-next-line react-hooks/exhaustive-deps
		[a.selected, a.bucketRows],
	);

	const onCancelConfirm = useCallback((): void => setConfirm(null), []);
	const onIgnoreSelected = useCallback((): void => openConfirm("ignore", null), [openConfirm]);
	const onInstallSelected = useCallback((): void => openConfirm("install", null), [openConfirm]);

	const onConfirm = useCallback((): void => {
		if (confirm === null) return;
		runFlowLocked(ctx, BATCH_LOCK, () => confirmBatch(ctx, a, confirm, setConfirm));
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [ctx, confirm, a.selected, a.bucketRows]);

	return {
		toast,
		confirm,
		busy: confirm !== null && confirm.busy,
		onIgnore,
		onInstallClosed,
		onUndoToast,
		onUndoPartial,
		openConfirm,
		onIgnoreSelected,
		onInstallSelected,
		onConfirm,
		onCancelConfirm,
	};
}

function runFlowLocked(ctx: FlowCtx, key: string, run: () => Promise<unknown>): void {
	if (!ctx.lock(key)) return;
	void run().finally(() => ctx.R.busyRef.current.delete(key));
}

function listedProposal(R: InboxRefs, key: string): InboxProposal | null {
	const row = rowOf(R, key);
	return row === null || row.state.kind === "installed" ? null : row.proposal;
}

function confirmFor(a: FlowArgs, mode: ConfirmMode, bucket: InboxBucket | null): ConfirmState {
	const count = mode === "install" ? installableOf(a.selected).length : a.selected.length;
	const base: ConfirmState = { mode, bucket, count, digest: null, error: null, busy: false, progress: null };
	if (bucket === null) return base;
	const loaded = a.bucketRows(bucket);
	return { ...base, count: loaded.count, digest: loaded.digest };
}

async function confirmBatch(
	ctx: FlowCtx,
	a: FlowArgs,
	confirm: ConfirmState,
	setConfirm: (next: ConfirmState | null) => void,
): Promise<void> {
	setConfirm({ ...confirm, busy: true, error: null, progress: null });
	if (confirm.mode === "install") {
		a.onBatchConfirmed();
		a.setResult(null);
	}
	const progress = (text: string): void => setConfirm({ ...confirm, busy: true, error: null, progress: text });
	const out = await runConfirmed(ctx, a, confirm, progress);
	if (!ctx.R.aliveRef.current) return;
	if (out.error === null) {
		if (confirm.mode === "install") ctx.R.focusNextRef.current = "result";
		return setConfirm(null);
	}
	setConfirm({ ...confirm, busy: false, progress: null, error: out.error, count: out.count ?? confirm.count, digest: out.digest ?? confirm.digest });
}

function runConfirmed(ctx: FlowCtx, a: FlowArgs, confirm: ConfirmState, progress: (text: string) => void): Promise<BatchOutcome> {
	if (confirm.mode === "install") return runInstallRun(ctx, installableOf(a.selected), progress);
	if (confirm.mode === "archive") return runArchive(ctx, confirm.digest);
	return runBatchDismiss(ctx, requestFor(a, confirm));
}

function requestFor(a: FlowArgs, confirm: ConfirmState): DismissRequest {
	if (confirm.bucket === null) return { rows: a.selected, bucket: null, digest: null };
	return { rows: a.bucketRows(confirm.bucket).rows, bucket: confirm.bucket, digest: confirm.digest };
}

interface KeyDeps {
	R: InboxRefs;
	settleMs: number;
	onOpenRow(key: string): void;
	onMarkUnread(key: string): void;
	onSelect(key: string, range: boolean): void;
	onIgnore(key: string): void;
	onInstallNext(key: string): void;
}

function rowKeyOf(target: unknown): string | null {
	const node = target as { closest?: (selector: string) => { getAttribute(name: string): string | null } | null };
	if (typeof node.closest !== "function") return null;
	return node.closest("[data-ri-key]")?.getAttribute("data-ri-key") ?? null;
}

function moveRowFocus(R: InboxRefs, region: ParentNode, current: string | null, step: 1 | -1): void {
	const keys = Array.from(region.querySelectorAll("[data-ri-key]"), (n) => n.getAttribute("data-ri-key") ?? "");
	if (keys.length === 0) return;
	const at = current === null ? -1 : keys.indexOf(current);
	const first = step > 0 ? 0 : keys.length - 1;
	const target = keys[at < 0 ? first : Math.min(Math.max(at + step, 0), keys.length - 1)];
	if (target !== undefined) R.nodesRef.current.get(`head:${target}`)?.focus();
}

function rowOf(R: InboxRefs, key: string): Row | null {
	return R.rowsRef.current.find((r) => r.key === key) ?? null;
}

function canOpen(R: InboxRefs, key: string): boolean {
	const row = rowOf(R, key);
	return row !== null && row.proposal !== null;
}

function toggleOpenKey(d: KeyDeps, key: string, tag: string, pressed: string): boolean {
	const ownClick = pressed === "Enter" && (tag === "BUTTON" || tag === "A");
	if (ownClick || !canOpen(d.R, key)) return false;
	d.onOpenRow(key);
	return true;
}

function installNextKey(d: KeyDeps, key: string): boolean {
	const settled = d.settleMs <= 0 || d.R.settledKeyRef.current === key;
	if (d.R.openKeyRef.current !== key || !settled) return false;
	if (rowOf(d.R, key)?.proposal?.risk.destructive !== false) return false;
	d.onInstallNext(key);
	return true;
}

function runRowAction(d: KeyDeps, action: InboxKeyAction, key: string, tag: string, pressed: string): boolean {
	switch (action) {
		case "toggleOpen":
			return toggleOpenKey(d, key, tag, pressed);
		case "select":
			d.onSelect(key, false);
			return true;
		case "ignore":
			d.onIgnore(key);
			return true;
		case "markUnread":
			d.onMarkUnread(key);
			return true;
		case "installNext":
			return installNextKey(d, key);
		default:
			return false;
	}
}

function runKeyAction(d: KeyDeps, action: InboxKeyAction, e: { target: unknown; key: string }, region: ParentNode): boolean {
	const key = rowKeyOf(e.target) ?? d.R.openKeyRef.current;
	const tag = String((e.target as { tagName?: unknown }).tagName ?? "").toUpperCase();
	if (action === "next" || action === "prev") {
		if (tag === "PRE") return false;
		moveRowFocus(d.R, region, key, action === "next" ? 1 : -1);
		return true;
	}
	return key !== null && runRowAction(d, action, key, tag, e.key);
}

function useInboxKeys(d: KeyDeps) {
	const { R, settleMs, onOpenRow, onMarkUnread, onSelect, onIgnore, onInstallNext } = d;
	return useCallback(
		(event: ReactKeyboardEvent<HTMLElement>): void => {
			const action = keyActionOf(event);
			if (action === null) return;
			if (event.repeat && action !== "next" && action !== "prev") return;
			const deps: KeyDeps = { R, settleMs, onOpenRow, onMarkUnread, onSelect, onIgnore, onInstallNext };
			if (runKeyAction(deps, action, event, event.currentTarget)) event.preventDefault();
		},
		[R, settleMs, onOpenRow, onMarkUnread, onSelect, onIgnore, onInstallNext],
	);
}

function bindElement(R: InboxRefs, name: string, el: HTMLElement | null): void {
	if (el) R.nodesRef.current.set(name, el);
	else R.nodesRef.current.delete(name);
}

type SetCards = Dispatch<SetStateAction<Record<string, CardState>>>;

function setCardIn(R: InboxRefs, setCards: SetCards, key: string, next: CardState): void {
	if (!R.aliveRef.current) return;
	setCards((prev) => {
		if (next.kind !== "installed") return { ...prev, [key]: next };
		const rest = { ...prev };
		delete rest[key];
		return { ...rest, [key]: next };
	});
}

function removeCardIn(setCards: SetCards, key: string): void {
	setCards((prev) => {
		const next = { ...prev };
		delete next[key];
		return next;
	});
}

function patchUndoIn(R: InboxRefs, setCards: SetCards, key: string, patch: { undoing: boolean; undoError: string | null }): void {
	if (!R.aliveRef.current) return;
	setCards((prev) => {
		const current = prev[key];
		if (current?.kind !== "installed") return prev;
		return { ...prev, [key]: { ...current, ...patch } };
	});
}

interface CardPrimitives {
	bind(name: string): RefSetter;
	bindNode(key: string, part: string): RefSetter;
	announce(text: string): void;
	setNotice(text: string | null): void;
	setCard(key: string, next: CardState): void;
	removeCard(key: string): void;
	fail(key: string, control: string, message: string): void;
	drop(key: string, next: string, soon?: boolean): void;
	markStale(p: InboxProposal, key: string, next: string): void;
	patchUndo(key: string, patch: { undoing: boolean; undoError: string | null }): void;
	lock(key: string): boolean;
}

interface PrimitiveArgs {
	R: InboxRefs;
	setCards: SetCards;
	setDismissed: SetSet;
	setStale: SetSet;
	setAnnouncement: Dispatch<SetStateAction<{ text: string; n: number }>>;
	setNotice: Dispatch<SetStateAction<string | null>>;
	closeRowIf(key: string): void;
	refreshAll(apply: boolean): Promise<InboxProposal[] | null>;
	refreshMs: number;
}

export const RULE_INBOX_REFRESH_MS = 300;

function scheduleRefresh(R: InboxRefs, refreshAll: (apply: boolean) => Promise<InboxProposal[] | null>, ms: number): void {
	const waiting = R.refreshTimerRef.current;
	if (waiting !== null) {
		waiting();
		R.timersRef.current.delete(waiting);
	}
	const timer = after(ms, () => {
		R.timersRef.current.delete(timer);
		if (R.refreshTimerRef.current === timer) R.refreshTimerRef.current = null;
		if (!R.aliveRef.current) return;
		if (R.closedInFlightRef.current > 0) return scheduleRefresh(R, refreshAll, ms);
		void refreshAll(true);
	});
	R.refreshTimerRef.current = timer;
	R.timersRef.current.add(timer);
}

function useCardPrimitives(a: PrimitiveArgs): CardPrimitives {
	const { R, setCards, setDismissed, setStale, setAnnouncement, setNotice, closeRowIf, refreshAll, refreshMs } = a;
	const bind = useCallback((name: string): RefSetter => (el) => bindElement(R, name, el), [R]);
	const bindNode = useCallback((key: string, part: string): RefSetter => bind(`${part}:${key}`), [bind]);
	const announce = useCallback((text: string): void => setAnnouncement((prev) => ({ text, n: prev.n + 1 })), [setAnnouncement]);
	const setCard = useCallback((key: string, next: CardState): void => setCardIn(R, setCards, key, next), [R, setCards]);
	const removeCard = useCallback((key: string): void => removeCardIn(setCards, key), [setCards]);
	const fail = useCallback(
		(key: string, control: string, message: string): void => {
			setCard(key, { kind: "error", message });
			R.focusNextRef.current = `${control}:${key}`;
		},
		[R, setCard],
	);
	const drop = useCallback(
		(key: string, next: string, soon = false): void => {
			setDismissed((prev) => new Set(prev).add(key));
			removeCard(key);
			closeRowIf(key);
			R.focusNextRef.current = next;
			if (soon) scheduleRefresh(R, refreshAll, refreshMs);
			else void refreshAll(true);
		},
		[R, setDismissed, removeCard, closeRowIf, refreshAll, refreshMs],
	);
	const markStale = useCallback(
		(p: InboxProposal, key: string, next: string): void => {
			setStale((prev) => new Set(prev).add(staleKeyOf(p)));
			if (next === "region") R.staleFocusRef.current = staleKeyOf(p);
			drop(key, next);
		},
		[R, setStale, drop],
	);
	const patchUndo = useCallback(
		(key: string, patch: { undoing: boolean; undoError: string | null }): void => patchUndoIn(R, setCards, key, patch),
		[R, setCards],
	);
	const lock = useCallback(
		(key: string): boolean => {
			if (R.busyRef.current.has(key)) return false;
			R.busyRef.current.add(key);
			setNotice(null);
			return true;
		},
		[R, setNotice],
	);
	return useMemo(
		() => ({ bind, bindNode, announce, setNotice, setCard, removeCard, fail, drop, markStale, patchUndo, lock }),
		[bind, bindNode, announce, setNotice, setCard, removeCard, fail, drop, markStale, patchUndo, lock],
	);
}

function skipOf(row: Row): "destructive" | "review" | null {
	const p = row.proposal;
	if (p === null) return null;
	if (p.risk.destructive) return "destructive";
	return p.bucket === "install" && !p.bulkSafe ? "review" : null;
}

function guardedKeys(rows: readonly Row[]): { keys: string[]; dropped: number } & Skipped {
	const items = rows.flatMap((row) => {
		const key = selectableOf(row);
		const why = skipOf(row);
		return key === null ? [] : [{ key, destructive: why === "destructive", review: why === "review" }];
	});
	return selectAllKeys(items);
}

interface RangeResult {
	keys: string[];
	skipped: Skipped;
	closed: number;
}

function rangeKeys(
	rows: readonly Row[],
	anchor: string,
	key: string,
	selected: ReadonlySet<string>,
	shown: (row: Row) => boolean,
): RangeResult | null {
	const full = selectableKeys(rows);
	const from = full.indexOf(anchor);
	const to = full.indexOf(key);
	if (from < 0 || to < 0) return null;
	const why = new Map(rows.flatMap((r) => {
		const k = selectableOf(r);
		return k === null ? [] : [[k, skipOf(r)] as const];
	}));
	const hidden = new Set(rows.flatMap((r) => (shown(r) ? [] : [selectableOf(r) ?? ""])));
	const inRange = full.slice(Math.min(from, to), Math.max(from, to) + 1);
	const slice = inRange.filter((k) => !hidden.has(k));
	const left = slice.filter((k) => why.get(k) !== null && !selected.has(k));
	return {
		keys: slice.filter((k) => why.get(k) === null),
		closed: inRange.filter((k) => hidden.has(k) && why.get(k) === null && !selected.has(k)).length,
		skipped: {
			destructive: left.filter((k) => why.get(k) === "destructive").length,
			review: left.filter((k) => why.get(k) === "review").length,
		},
	};
}

function selectActionFor(
	rows: readonly Row[],
	key: string,
	range: boolean,
	anchor: string | null,
	selected: ReadonlySet<string>,
	shown: (row: Row) => boolean,
): { action: SelectionAction; skipped: Skipped; closed: number } | null {
	const row = rows.find((r) => r.key === key);
	const sel = row === undefined ? null : selectableOf(row);
	if (sel === null) return null;
	const span = range && anchor !== null ? rangeKeys(rows, anchor, sel, selected, shown) : null;
	if (span === null) return { action: { type: "toggle", key: sel }, skipped: NO_SKIPPED, closed: 0 };
	return { action: { type: "selectAll", keys: span.keys }, skipped: span.skipped, closed: span.closed };
}

function selectAllIn(
	dispatch: (action: SelectionAction) => void,
	rows: readonly Row[],
	selected: ReadonlySet<string>,
	onDropped: (skipped: Skipped) => void,
): void {
	const { keys, destructive, review } = guardedKeys(rows);
	if (keys.length > 0 && keys.every((k) => selected.has(k))) {
		for (const key of keys) dispatch({ type: "toggle", key });
		onDropped(NO_SKIPPED);
	} else {
		dispatch({ type: "selectAll", keys });
		onDropped({ destructive, review });
	}
}

const SELECT_LOCK = "select-all";

const REVIEW_FALLBACK = "This rule needs its own review.";

const SELECT_FAILED = "Select all could not load every bulk-safe rule. The selection is unchanged.";

function reviewReasonOf(p: InboxProposal): string {
	return p.bulkWhy ?? p.risk.why[0] ?? REVIEW_FALLBACK;
}

interface WholePick {
	take: InboxProposal[];
	skipped: Skipped;
	whys: string[];
	reviewRows: string[];
}

function wholePick(list: readonly InboxProposal[], hidden: ReadonlySet<string>, cards: Readonly<Record<string, CardState>>): WholePick {
	const live = list.filter((p) => !hidden.has(keyOf(p)) && cards[keyOf(p)]?.kind !== "installed" && p.evidence?.low !== true);
	const take = live.filter((p) => p.bulkSafe && !p.risk.destructive);
	const left = live.filter((p) => !(p.bulkSafe && !p.risk.destructive));
	const destructive = left.filter((p) => p.risk.destructive).length;
	return {
		take,
		skipped: { destructive, review: left.length - destructive },
		whys: left.map(reviewReasonOf),
		reviewRows: left.map((p) => `${sanitize(ruleIdsOf(p).join(", ") || p.id)}: ${reviewReasonOf(p)}`),
	};
}

async function wholeInstallList(data: BucketData): Promise<{ list: InboxProposal[]; more: number; failed: boolean }> {
	const loaded = data.proposals ?? [];
	if (data.meta.unlisted === 0) return { list: loaded, more: 0, failed: false };
	try {
		const res = await fetch(bucketListUrl("install", loaded.length + data.meta.unlisted), { headers: { Accept: "application/json" } });
		const body = res.ok ? await readJson(res) : null;
		const list = parseInbox(body);
		if (list === null) return { list: loaded, more: data.meta.unlisted, failed: true };
		return { list, more: parseInboxMeta(body).unlisted, failed: false };
	} catch {
		return { list: loaded, more: data.meta.unlisted, failed: true };
	}
}

const BULK_PAGE = 200;

interface PagedRows {
	rows: InboxProposal[];
	complete: boolean;
}

interface InboxPage {
	list: InboxProposal[];
	meta: ReturnType<typeof parseInboxMeta>;
}

async function fetchInboxPage(query: string, page: number): Promise<InboxPage | null> {
	try {
		const res = await fetch(`/api/rules/inbox?${query}&limit=${BULK_PAGE}&offset=${page * BULK_PAGE}`, {
			headers: { Accept: "application/json" },
		});
		if (!res.ok) return null;
		const body = await readJson(res);
		const list = parseInbox(body);
		return list === null ? null : { list, meta: parseInboxMeta(body) };
	} catch {
		return null;
	}
}

function addUnseen(rows: InboxProposal[], seen: Set<string>, list: readonly InboxProposal[]): void {
	for (const p of list) {
		const key = keyOf(p);
		if (seen.has(key)) continue;
		seen.add(key);
		rows.push(p);
	}
}

function pagesDone(pg: InboxPage): boolean {
	return pg.list.length === 0 || !pg.meta.truncated;
}

async function pagedRows(query: string, stopAt?: (p: InboxProposal) => boolean): Promise<PagedRows | null> {
	const rows: InboxProposal[] = [];
	const seen = new Set<string>();
	let maxPages = Number.POSITIVE_INFINITY;
	for (let page = 0; page < maxPages; page++) {
		const pg = await fetchInboxPage(query, page);
		if (pg === null) return null;
		if (page === 0) maxPages = Math.floor((pg.list.length + pg.meta.unlisted) / BULK_PAGE) + 2;
		addUnseen(rows, seen, pg.list);
		if (stopAt !== undefined && pg.list.some(stopAt)) return { rows, complete: false };
		if (pagesDone(pg)) return { rows, complete: true };
	}
	return { rows, complete: false };
}

interface WholeList {
	list: InboxProposal[];
	more: number;
	bulkComplete: boolean;
}

function wholeSelectList(data: BucketData, bulk: PagedRows, install: PagedRows): WholeList {
	const loaded = data.proposals ?? [];
	const seen = new Set(loaded.map(keyOf));
	const beyond: InboxProposal[] = [];
	for (const p of [...bulk.rows, ...install.rows]) {
		const key = keyOf(p);
		if (seen.has(key)) continue;
		seen.add(key);
		beyond.push(p);
	}
	return { list: [...loaded, ...beyond], more: Math.max(0, data.meta.unlisted - beyond.length), bulkComplete: bulk.complete };
}

function summaryLinesOf(pick: WholePick, more: number): string[] {
	const review = pick.skipped.destructive + pick.skipped.review;
	if (review === 0 && more === 0) return [];
	const lines = [selectSummary(pick.take.length, review), ...reasonLines(pick.whys)];
	if (more > 0) lines.push(`${more} more ${more === 1 ? "rule is" : "rules are"} not loaded. ${more === 1 ? "It needs" : "They need"} one-by-one review.`);
	if (review > 0) lines.push(review === 1 ? "Review it on its own row." : "Review each of these on its own row.");
	if (review > 0) lines.push(`Needs one-by-one review (${review})`, ...pick.reviewRows);
	return lines;
}

interface WholeSelect {
	R: InboxRefs;
	data: BucketData;
	hidden: ReadonlySet<string>;
	cards: Readonly<Record<string, CardState>>;
	selected(): ReadonlySet<string>;
	pool(): Pool;
	dispatchSel(action: SelectionAction): void;
	setPool(pool: Pool): void;
	setGuardDropped(skipped: Skipped, range?: boolean, closed?: number): void;
	setSummaryLines(lines: readonly string[]): void;
	announce(text: string): void;
	setNotice(text: string | null): void;
}

function selectWholeInstall(c: WholeSelect): void {
	const { R } = c;
	if (c.data.meta.unlisted === 0) return applyWholeSelect(c, { list: c.data.proposals ?? [], more: 0, bulkComplete: true });
	if (R.busyRef.current.has(SELECT_LOCK)) return;
	R.busyRef.current.add(SELECT_LOCK);
	void Promise.all([pagedRows("bulkSafe=1"), pagedRows("bucket=install")])
		.then(([bulk, install]) => {
			if (!R.aliveRef.current) return;
			if (bulk === null || install === null) c.setNotice(SELECT_FAILED);
			else applyWholeSelect(c, wholeSelectList(c.data, bulk, install));
		})
		.finally(() => R.busyRef.current.delete(SELECT_LOCK));
}

function applyWholeSelect(c: WholeSelect, whole: WholeList): void {
	const pick = wholePick(whole.list, c.hidden, c.cards);
	const keys = pick.take.map((p) => selKey(p.id, p.sha));
	if (whole.bulkComplete && keys.length > 0 && keys.every((k) => c.selected().has(k))) {
		c.dispatchSel({ type: "remove", keys });
		c.setPool(NO_POOL);
		c.setGuardDropped(NO_SKIPPED);
		return;
	}
	const listed = new Set((c.data.proposals ?? []).map((p) => selKey(p.id, p.sha)));
	const beyond = pick.take.filter((p) => !listed.has(selKey(p.id, p.sha))).map((p) => [selKey(p.id, p.sha), p] as const);
	if (beyond.length > 0) c.setPool(new Map([...c.pool(), ...beyond]));
	c.dispatchSel({ type: "selectAll", keys });
	c.setGuardDropped(pick.skipped);
	const lines = summaryLinesOf(pick, whole.more);
	c.setSummaryLines(lines);
	if (lines.length > 0) c.announce(lines.join(" "));
}

interface BucketActionArgs {
	R: InboxRefs;
	sets: RowSets;
	selection: SelectionState;
	dispatchSel(action: SelectionAction): void;
	setGuardDropped(skipped: Skipped, range?: boolean, closed?: number): void;
	openConfirm(mode: ConfirmMode, bucket: InboxBucket | null): void;
	lists: Lists;
	dismissed: ReadonlySet<string>;
	cards: Readonly<Record<string, CardState>>;
	pool: Pool;
	setPool(pool: Pool): void;
	setSummaryLines(lines: readonly string[]): void;
	announce(text: string): void;
	setNotice(text: string | null): void;
}

function useBucketActions(a: BucketActionArgs) {
	const { R, sets, selection, dispatchSel, setGuardDropped, openConfirm } = a;
	const selectionRef = useRef(selection);
	selectionRef.current = selection;
	const poolRef = useRef(a.pool);
	poolRef.current = a.pool;
	const onSelect = useCallback(
		(key: string, range: boolean): void => {
			const { anchor, selected } = selectionRef.current;
			const shown = (row: Row): boolean => R.nodesRef.current.has(`head:${row.key}`);
			const picked = selectActionFor(R.rowsRef.current, key, range, anchor, selected, shown);
			if (picked === null) return;
			dispatchSel(picked.action);
			setGuardDropped(picked.skipped, range, picked.closed);
		},
		[R, dispatchSel, setGuardDropped],
	);
	const onSelectRows = useCallback(
		(rows: readonly Row[]): void => selectAllIn(dispatchSel, rows, selection.selected, setGuardDropped),
		[selection, dispatchSel, setGuardDropped],
	);
	const { lists, dismissed, cards, setPool, setSummaryLines, announce, setNotice } = a;
	const onSelectAll = useCallback(
		(bucket: InboxBucket): void => {
			if (bucket !== "install") return onSelectRows(sets[bucket].rows);
			void selectWholeInstall({
				R,
				data: lists.install,
				hidden: dismissed,
				cards,
				selected: () => selectionRef.current.selected,
				pool: () => poolRef.current,
				dispatchSel,
				setPool,
				setGuardDropped,
				setSummaryLines,
				announce,
				setNotice,
			});
		},
		[R, sets, lists, dismissed, cards, dispatchSel, setPool, setGuardDropped, setSummaryLines, announce, setNotice, onSelectRows],
	);
	const onIgnoreAll = useCallback(
		(bucket: InboxBucket): void => openConfirm(bucket === "older" ? "archive" : "ignore", bucket),
		[openConfirm],
	);
	return { onSelect, onSelectAll, onSelectRows, onIgnoreAll };
}

function useInstallNext(
	R: InboxRefs,
	install: (p: InboxProposal, next: string) => Promise<void>,
	openRow: (key: string, settled?: boolean) => void,
): (key: string) => void {
	return useCallback((key: string): void => void runInstallNext(R, install, openRow, key), [R, install, openRow]);
}

function bucketCount(counts: BucketCounts | null, bucket: InboxBucket, set: RowSet, data: BucketData): number {
	if (counts !== null) return counts[bucket];
	return bucket === "install" ? set.waiting + data.meta.unlisted : set.rows.length;
}

function bucketDigestOf(bucket: InboxBucket, lists: Lists): string | null {
	return bucket === "older" ? olderDigestOf(lists) : lists[bucket].digest;
}

function canIgnoreAllOf(bucket: InboxBucket, lists: Lists, count: number): boolean {
	return bucket !== "install" && bucketDigestOf(bucket, lists) !== null && count > 0;
}

function ignorableProposals(rows: readonly Row[]): InboxProposal[] {
	return rows.flatMap((r) => (r.proposal !== null && r.state.kind !== "installed" ? [r.proposal] : []));
}

function inRenderOrder(rows: readonly Row[], bucket: InboxBucket): Row[] {
	if (bucket !== "install") return orderedRows(rows);
	const { rest, low } = splitLowEvidence(rows);
	return [...orderedRows(rest), ...low];
}

function UndoToastView({ toast, onUndo }: { toast: UndoToast | null; onUndo(): void }) {
	const off = useRoleDisabled("config_admin", false);
	if (toast === null) return null;
	return (
		<div className="ri-toast">
			<Toast
				floating={false}
				role="group"
				aria-label="Last action"
				action={
					<Button type="button" variant="secondary" size="sm" onClick={onUndo} disabled={off} title={roleLimit("config_admin")}>
						Undo
					</Button>
				}
			>
				{toast.text}
			</Toast>
		</div>
	);
}

const NO_ITEMS: readonly InboxProposal[] = [];

type SheetProps = Pick<BatchConfirmProps, "open" | "mode" | "count" | "autoCount" | "bucketLabel" | "items" | "busy" | "error" | "progress">;

function sheetItems(confirm: ConfirmState, selected: readonly InboxProposal[]): readonly InboxProposal[] {
	if (confirm.mode === "install") return installableOf(selected);
	return confirm.bucket === null ? selected : NO_ITEMS;
}

function sheetPropsOf(confirm: ConfirmState | null, selected: readonly InboxProposal[], autoCount: number | null): SheetProps {
	if (confirm === null) {
		return { open: false, mode: "ignore", count: 0, autoCount: 0, bucketLabel: null, items: NO_ITEMS, busy: false, error: null, progress: null };
	}
	return {
		open: true,
		mode: confirm.mode,
		count: confirm.count,
		autoCount: confirm.mode === "archive" ? autoCount : 0,
		bucketLabel: confirm.bucket === null ? null : BUCKET_LABEL[confirm.bucket],
		items: sheetItems(confirm, selected),
		busy: confirm.busy,
		error: confirm.error,
		progress: confirm.progress,
	};
}

interface ConfirmSheetProps {
	confirm: ConfirmState | null;
	selected: readonly InboxProposal[];
	autoCount: number | null;
	settleMs: number;
	onConfirm(): void;
	onCancel(): void;
}

function ConfirmSheet({ confirm, selected, autoCount, settleMs, onConfirm, onCancel }: ConfirmSheetProps) {
	return <BatchConfirm {...sheetPropsOf(confirm, selected, autoCount)} settleMs={settleMs} onConfirm={onConfirm} onCancel={onCancel} />;
}

function wantedBuckets(open: boolean, bucketsOpen: ReadonlySet<InboxBucket>, withAutoInstalled: boolean): InboxBucket[] {
	return BUCKETS.filter((b) => b === "install" || (open && (bucketsOpen.has(b) || (b === "older" && withAutoInstalled))));
}

function totalOf(counts: BucketCounts | null, install: RowSet, lists: Lists): number {
	if (counts !== null) return counts.install;
	return install.waiting + lists.install.meta.unlisted;
}

const NO_KEYS: string[] = [];

function closedInstallKeys(rows: readonly Row[], visible: boolean): string[] {
	if (!visible) return NO_KEYS;
	return rows.flatMap((r) =>
		r.proposal !== null && r.proposal.bulkSafe && r.proposal.status === "pending" && r.state.kind !== "installed" ? [r.key] : [],
	);
}

function settledOf(
	settleMs: number,
	key: string,
	openKey: string | null,
	settledKey: string | null,
	closedSettled: ReadonlySet<string>,
	settleOver: boolean,
): boolean {
	if (settleMs <= 0) return true;
	if (key === openKey) return key === settledKey;
	return settleOver || closedSettled.has(key);
}

function isSelected(selected: ReadonlySet<string>, row: Row): boolean {
	const key = selectableOf(row);
	return key !== null && selected.has(key);
}

function destructiveCount(selected: readonly InboxProposal[]): number {
	return selected.filter((p) => p.risk.destructive).length;
}

function installableOf(selected: readonly InboxProposal[]): InboxProposal[] {
	return selected.filter((p) => p.bulkSafe && p.status === "pending" && !p.risk.destructive);
}

function skippedWhy(selected: readonly InboxProposal[]): string | undefined {
	const skipped = selected.filter((p) => !installableOf([p]).length && p.bulkWhy !== null);
	return (skipped.find((p) => p.risk.destructive) ?? skipped[0])?.bulkWhy ?? undefined;
}

function skippedWhys(selected: readonly InboxProposal[]): string[] {
	return selected.flatMap((p) => (installableOf([p]).length || p.bulkWhy === null ? [] : [p.bulkWhy]));
}

function installedOf(p: InboxProposal, reply: { installId: string; ruleIds: string[]; target: string }) {
	const ruleIds = reply.ruleIds.length > 0 ? reply.ruleIds : ruleIdsOf(p);
	const target = reply.target || p.targetRel;
	const card: CardState = { kind: "installed", installId: reply.installId, ruleIds, target, undoing: false, undoError: null };
	return { card, text: `Installed ${sanitize(ruleIds.join(", "))} into ${sanitize(target)}. Rules synced.` };
}

function revertStateOf(p: InboxProposal, body: unknown, target: string | null): CardState {
	const named = isRecord(body) ? stringsOf(body["ruleIds"]) : [];
	const newerId = isRecord(body) && typeof body["newerId"] === "string" ? body["newerId"] : "";
	return { kind: "revert", ruleIds: named.length > 0 ? named : ruleIdsOf(p), newerId, target };
}

function installRefused(
	prim: CardPrimitives,
	p: InboxProposal,
	key: string,
	next: string,
	res: Response,
	body: unknown,
	target: string | null,
): void {
	const code = res.status === 409 ? codeOf(body) : null;
	if (res.status === 404) {
		prim.announce(GONE_MESSAGE);
		prim.setNotice(GONE_MESSAGE);
		prim.drop(key, next);
	} else if (code === "applied") {
		prim.announce("Already installed.");
		prim.setNotice("Already installed.");
		prim.drop(key, next);
	} else if (code === "would_revert") {
		const card = revertStateOf(p, body, target);
		prim.setCard(key, card);
		if (card.kind === "revert") {
			const names = sanitize(card.ruleIds.join(", "));
			prim.announce(`Install waits for confirmation. It would replace rule ${names} that a newer proposal installed.`);
		}
	} else if (res.status === 409 && (code === null || code === "stale")) {
		prim.markStale(p, key, next);
	} else {
		prim.fail(key, "install", errorTextOf(body) ?? `Install failed (HTTP ${res.status}).`);
	}
}

interface ActionDeps {
	R: InboxRefs;
	prim: CardPrimitives;
	closeRowIf(key: string): void;
	refreshAll(apply: boolean): Promise<InboxProposal[] | null>;
}

function installAnswered(d: ActionDeps, p: InboxProposal, key: string, body: unknown, opts: InstallOpts): void {
	const { R, prim, refreshAll } = d;
	const reply = parseInstallReply(body);
	if (reply === null) {
		prim.fail(key, "install", "Install failed. The reply was not recognized.");
	} else {
		const done = installedOf(p, reply);
		prim.setCard(key, done.card);
		prim.announce(done.text);
		R.focusNextRef.current = `undo:${key}`;
	}
	noteInstall(R, [opts.target ?? p.target, reply?.target ?? ""]);
	const reload = refreshAll(true);
	R.afterInstallRef.current = reload;
	R.followRef.current = { key, applied: undefined };
	const settle = (applied: InboxProposal[] | null): void => settleFollow(R, key, applied);
	void reload.then(settle, () => settle(null));
}

function installBody(p: InboxProposal, planSha: string, opts: InstallOpts): Record<string, unknown> {
	return {
		sha: p.sha,
		planSha,
		...(opts.target === undefined ? {} : { target: opts.target }),
		...(opts.confirmRevert === true ? { confirmRevert: true } : {}),
	};
}

async function runInstall(d: ActionDeps, p: InboxProposal, key: string, next: string, opts: InstallOpts): Promise<void> {
	const { R, prim } = d;
	const url = `${INBOX_URL}/${encodeURIComponent(p.id)}/install`;
	const refusal = callRefusal("POST", url);
	if (refusal !== null) {
		prim.fail(key, "install", refusal);
		return;
	}
	prim.setCard(key, { kind: "busy" });
	const target = opts.target ?? p.target;
	const plan = await latestPlan(R, p, target);
	if (!R.aliveRef.current) return;
	if ("refused" in plan) {
		prim.fail(key, "install", plan.refused);
		return;
	}
	R.sentPlansRef.current.add(planKeyOf(target, plan.planSha));
	let res: Response;
	try {
		res = await fetch(url, postJson(installBody(p, plan.planSha, opts)));
	} catch {
		prim.fail(key, "install", "Install failed. Check the connection and try again.");
		return;
	}
	const body = await readJson(res);
	if (!R.aliveRef.current) return;
	if (res.status === 200) {
		installAnswered(d, p, key, body, opts);
	} else {
		installRefused(prim, p, key, next, res, body, opts.target ?? null);
	}
}

async function runRestore(d: ActionDeps, p: InboxProposal, key: string): Promise<void> {
	const { R, prim, refreshAll } = d;
	const url = `${INBOX_URL}/${encodeURIComponent(p.id)}/restore`;
	const refusal = callRefusal("POST", url);
	if (refusal !== null) {
		prim.fail(key, "restore", refusal);
		return;
	}
	prim.setCard(key, { kind: "busy" });
	let res: Response;
	try {
		res = await fetch(url, postJson({ sha: p.sha }));
	} catch {
		prim.fail(key, "restore", networkError("Restore"));
		return;
	}
	const body = await readJson(res);
	if (!R.aliveRef.current) return;
	if (res.status === 200) {
		const text = restoredText(p, body);
		prim.removeCard(key);
		prim.announce(text);
		prim.setNotice(text);
	} else if (res.status === 404 || res.status === 409) {
		prim.removeCard(key);
		const text = errorTextOf(body) ?? (res.status === 404 ? GONE_MESSAGE : STALE_MESSAGE);
		prim.announce(text);
		prim.setNotice(text);
	} else {
		prim.fail(key, "restore", errorTextOf(body) ?? `Restore failed (HTTP ${res.status}).`);
		return;
	}
	void refreshAll(true);
}

function revertIdsOf(body: unknown): string[] {
	const list = isRecord(body) && Array.isArray(body["wouldRevert"]) ? body["wouldRevert"] : [];
	return list.flatMap((item) => (isRecord(item) && typeof item["ruleId"] === "string" ? [item["ruleId"]] : []));
}

function restoredText(p: InboxProposal, body: unknown): string {
	const label = sanitize(ruleIdsOf(p).join(", ") || p.id);
	const ids = revertIdsOf(body);
	if (ids.length === 0) return `Restored ${label}. It waits in Can install.`;
	return `Restored ${label}. It replaces rule ${sanitize(ids.join(", "))} that a newer proposal holds. The install asks you first.`;
}

function undoFailIn(d: ActionDeps, key: string, message: string): void {
	d.prim.patchUndo(key, { undoing: false, undoError: message });
	d.R.focusNextRef.current = `undo:${key}`;
}

function undoEnded(d: ActionDeps, key: string, label: string, next: string, status: number, body: unknown): void {
	const { R, prim, refreshAll } = d;
	prim.removeCard(key);
	R.seenRef.current.delete(key);
	R.undoneRef.current.add(key);
	if (status === 200) {
		prim.announce(`Undid ${label}. Review it again.`);
	} else {
		const text = errorTextOf(body) ?? UNDONE_MESSAGE;
		prim.setNotice(text);
		prim.announce(text);
	}
	R.refocusRef.current = key;
	R.undoNextRef.current = next;
	R.resettleRef.current(key);
	void refreshAll(true);
}

async function runUndo(
	d: ActionDeps,
	key: string,
	installId: string,
	label: string,
	next: string,
	onFail: (message: string) => void = (message) => undoFailIn(d, key, message),
): Promise<void> {
	const { R, prim } = d;
	const refusal = callRefusal("POST", `${INBOX_URL}/${encodeURIComponent(installId)}/undo`);
	if (refusal !== null) {
		onFail(refusal);
		return;
	}
	prim.patchUndo(key, { undoing: true, undoError: null });
	let res: Response;
	try {
		res = await fetch(`${INBOX_URL}/${encodeURIComponent(installId)}/undo`, {
			method: "POST",
			headers: { Accept: "application/json", ...csrfHeaders() },
		});
	} catch {
		onFail("Undo failed. Check the connection and try again.");
		return;
	}
	const ended = res.status === 200 || res.status === 404 || res.status === 409;
	const body = res.status === 200 ? null : await readJson(res);
	if (!R.aliveRef.current) return;
	if (ended) {
		undoEnded(d, key, label, next, res.status, body);
		return;
	}
	onFail(errorTextOf(body) ?? `Undo failed (HTTP ${res.status}).`);
}

async function runLocked(d: ActionDeps, key: string, run: () => Promise<void>): Promise<void> {
	if (!d.prim.lock(key)) return;
	try {
		await run();
	} finally {
		d.R.busyRef.current.delete(key);
	}
}

function useCardActions(d: ActionDeps) {
	const { R, prim, closeRowIf, refreshAll } = d;
	const install = useCallback(
		(p: InboxProposal, next: string, opts: InstallOpts = NO_OPTS): Promise<void> => {
			const key = keyOf(p);
			const deps = { R, prim, closeRowIf, refreshAll };
			return runLocked(deps, key, () => runInstall(deps, p, key, next, opts));
		},
		[R, prim, closeRowIf, refreshAll],
	);
	const restore = useCallback(
		(p: InboxProposal): Promise<void> => {
			const key = keyOf(p);
			const deps = { R, prim, closeRowIf, refreshAll };
			return runLocked(deps, key, () => runRestore(deps, p, key));
		},
		[R, prim, closeRowIf, refreshAll],
	);
	const undo = useCallback(
		(key: string, installId: string, label: string, next: string, onFail?: (message: string) => void): Promise<void> => {
			const deps = { R, prim, closeRowIf, refreshAll };
			return runLocked(deps, key, () => runUndo(deps, key, installId, label, next, onFail));
		},
		[R, prim, closeRowIf, refreshAll],
	);
	return { install, undo, restore };
}

type CardActions = ReturnType<typeof useCardActions>;

function useCardHandlers(R: InboxRefs, prim: CardPrimitives, actions: CardActions) {
	const { install, undo, restore } = actions;
	const { removeCard } = prim;
	const { rowsRef, focusNextRef } = R;
	const onInstall = useCallback(
		(key: string): void => {
			const p = rowsRef.current.find((r) => r.key === key)?.proposal;
			if (p !== null && p !== undefined) void install(p, focusAfter(R, key));
		},
		[install, R, rowsRef],
	);
	const onInstallWith = useCallback(
		(key: string, opts: InstallOpts): void => {
			const p = rowsRef.current.find((r) => r.key === key)?.proposal;
			if (p !== null && p !== undefined) void install(p, focusAfter(R, key), opts);
		},
		[install, R, rowsRef],
	);
	const onRestore = useCallback(
		(key: string): void => {
			const row = rowsRef.current.find((r) => r.key === key);
			if (row !== undefined && row.proposal !== null && row.proposal.olderKind !== null) void restore(row.proposal);
		},
		[restore, rowsRef],
	);
	const onUndo = useCallback(
		(key: string): void => {
			const row = rowsRef.current.find((r) => r.key === key);
			if (row !== undefined && row.state.kind === "installed") {
				void undo(key, row.state.installId, sanitize(row.state.ruleIds.join(", ")), focusAfter(R, key));
			}
		},
		[undo, R, rowsRef],
	);
	const onClose = useCallback(
		(key: string): void => {
			const keeps = rowsRef.current.find((r) => r.key === key)?.state.kind === "revert";
			focusNextRef.current = keeps ? `install:${key}` : focusAfter(R, key);
			removeCard(key);
		},
		[removeCard, focusNextRef, R, rowsRef],
	);
	return { onInstall, onInstallWith, onRestore, onUndo, onClose };
}

function useInboxValue(R: InboxRefs) {
	const [value, setValue] = useState<InboxValue | null>(null);
	const [failed, setFailed] = useState(false);
	const seqRef = useRef(0);
	const refreshValue = useCallback((): void => {
		const mine = ++seqRef.current;
		void fetchValue().then((res) => {
			if (!R.aliveRef.current || mine !== seqRef.current) return;
			setFailed(!res.ok && res.status !== 404);
			if (!res.ok) return;
			setValue(res.value);
		});
	}, [R]);
	return { value, failed, refreshValue };
}

function badgeOf(value: InboxValue | null, total: number): number {
	return value === null ? total : value.awaitingReview;
}

interface AutoSettingsState {
	settings: AutoSettings | null;
	settled: boolean;
	saving: boolean;
	error: string | null;
	onChange(next: boolean): void;
}

function useAutoFetch(
	R: InboxRefs,
	open: boolean,
	setSettings: (s: AutoSettings) => void,
	setSettled: (v: boolean) => void,
): void {
	useEffect(() => {
		if (!open) return;
		void fetchAutoSettings().then((res) => {
			if (!R.aliveRef.current) return;
			if (res.ok) setSettings(res.settings);
			setSettled(true);
		});
	}, [R, open, setSettings, setSettled]);
}

function useAutoSettings(R: InboxRefs, open: boolean, onSaved: () => void): AutoSettingsState {
	const [settings, setSettings] = useState<AutoSettings | null>(null);
	const [settled, setSettled] = useState(false);
	const [saving, setSaving] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const savingRef = useRef(false);
	useAutoFetch(R, open, setSettings, setSettled);
	const onChange = useCallback(
		(next: boolean): void => {
			if (savingRef.current) return;
			savingRef.current = true;
			setSaving(true);
			setError(null);
			void saveAutoEnabled(next).then((res) => {
				savingRef.current = false;
				if (!R.aliveRef.current) return;
				setSaving(false);
				if (res.ok) {
					setSettings(res.settings);
					onSaved();
				} else {
					setError(res.message);
				}
			});
		},
		[R, onSaved],
	);
	return { settings, settled, saving, error, onChange };
}

const AUTO_UNAVAILABLE = "The daemon did not send the auto-install setting.";

interface AutoPanelProps {
	auto: AutoSettingsState;
	value: InboxValue | null;
	valueFailed: boolean;
	valueDebounceMs?: number | undefined;
	onRefreshValue(): void;
}

function settingFieldsOf(settings: AutoSettings | null): { enabled: boolean; stopped: string | null; paused: boolean } {
	return {
		enabled: settings?.enabled ?? false,
		stopped: settings?.stopped ?? null,
		paused: settings?.paused ?? false,
	};
}

function autoOffReason(roleOff: boolean, noSetting: boolean): string | undefined {
	if (roleOff) return roleLimit("config_admin");
	return noSetting ? AUTO_UNAVAILABLE : undefined;
}

function useWholeHeldCount(R: InboxRefs, enabled: boolean, refreshKey: unknown, loaded: number): number {
	const [whole, setWhole] = useState<number | null>(null);
	useEffect(() => {
		if (!enabled) {
			setWhole(null);
			return;
		}
		let live = true;
		void pagedRows("bucket=install").then((all) => {
			if (live && R.aliveRef.current && all !== null) setWhole(heldProposalCount(all.rows));
		});
		return () => {
			live = false;
		};
	}, [R, enabled, refreshKey]);
	return enabled && whole !== null ? whole : loaded;
}

function AutoHeaderToggle({ auto, heldCount }: { auto: AutoSettingsState; heldCount: number }) {
	const roleOff = useRoleDisabled("config_admin", false);
	const noSetting = auto.settings === null;
	return (
		<AutoInstallToggle
			{...settingFieldsOf(auto.settings)}
			loading={auto.saving}
			error={auto.error}
			disabled={roleOff || noSetting}
			disabledReason={autoOffReason(roleOff, noSetting && auto.settled)}
			heldCount={heldCount}
			onChange={auto.onChange}
		/>
	);
}

function ValuePanel({ auto, value, valueFailed, valueDebounceMs, onRefreshValue }: AutoPanelProps) {
	if (auto.settings === null && value === null && !valueFailed) return null;
	return (
		<ValueStrip
			value={value}
			onRefresh={onRefreshValue}
			{...(valueDebounceMs === undefined ? {} : { debounceMs: valueDebounceMs })}
			failed={valueFailed}
			onRetry={onRefreshValue}
		/>
	);
}

function isLowEvidence(row: Row): boolean {
	return row.proposal !== null && row.state.kind !== "installed" && row.proposal.evidence?.low === true;
}

function isAutoInstalledRow(row: Row): boolean {
	const p = row.proposal;
	return p !== null && p.installedBy === "auto" && p.auto?.installId !== undefined;
}

function splitLowEvidence(rows: readonly Row[]): { rest: readonly Row[]; low: readonly Row[] } {
	const low = rows.filter(isLowEvidence);
	return low.length === 0 ? { rest: rows, low } : { rest: rows.filter((r) => !isLowEvidence(r)), low };
}

interface AutoUndoState {
	undoing: boolean;
	error: string | null;
}

type AutoUndoMap = Readonly<Record<string, AutoUndoState>>;

function useHold(d: ActionDeps, refreshValue: () => void): (key: string, hold: boolean) => void {
	const { R, prim, closeRowIf, refreshAll } = d;
	return useCallback(
		(key: string, hold: boolean): void => {
			const p = R.rowsRef.current.find((r) => r.key === key)?.proposal;
			if (p === null || p === undefined) return;
			const label = sanitize(ruleIdsOf(p).join(", ") || p.id);
			const run = async (): Promise<void> => {
				prim.setCard(key, { kind: "busy" });
				const res = await setHold(p.id, hold);
				if (!R.aliveRef.current) return;
				if (!res.ok) {
					prim.fail(key, "hold", res.message);
					return;
				}
				prim.removeCard(key);
				prim.announce(hold ? `Held ${label}. It will not install automatically.` : `Released the hold on ${label}.`);
				void refreshAll(true);
				refreshValue();
			};
			void runLocked({ R, prim, closeRowIf, refreshAll }, key, run);
		},
		[R, prim, closeRowIf, refreshAll, refreshValue],
	);
}

function useAutoUndo(
	R: InboxRefs,
	actions: CardActions,
	olderRowsRef: RefObject<readonly Row[]>,
): { autoUndo: AutoUndoMap; onUndoAuto: (key: string) => void } {
	const { undo } = actions;
	const [autoUndo, setAutoUndo] = useState<AutoUndoMap>({});
	const onUndoAuto = useCallback(
		(key: string): void => {
			const row = R.rowsRef.current.find((r) => r.key === key) ?? olderRowsRef.current.find((r) => r.key === key);
			const p = row?.proposal;
			const installId = p?.auto?.installId;
			if (p === null || p === undefined || installId === undefined) return;
			const put = (state: AutoUndoState | null): void => {
				if (!R.aliveRef.current) return;
				setAutoUndo((prev) => {
					const next = { ...prev };
					delete next[key];
					return state === null ? next : { ...next, [key]: state };
				});
			};
			let failed = false;
			put({ undoing: true, error: null });
			const label = sanitize(ruleIdsOf(p).join(", ") || p.id);
			const fail = (message: string): void => {
				failed = true;
				put({ undoing: false, error: message });
			};
			void undo(key, installId, label, focusAfter(R, key), fail).then(() => {
				if (!failed) put(null);
			});
		},
		[R, undo, olderRowsRef],
	);
	return { autoUndo, onUndoAuto };
}

const NO_LINES: readonly string[] = [];

const NO_OPTS: InstallOpts = {};

function useInboxState() {
	const [cards, setCards] = useState<Record<string, CardState>>({});
	const [dismissed, setDismissed] = useState<ReadonlySet<string>>(new Set());
	const [stale, setStale] = useState<ReadonlySet<string>>(new Set());
	const [announcement, setAnnouncement] = useState({ text: "", n: 0 });
	const [notice, setNotice] = useState<string | null>(null);
	const [tab, setTab] = useState<InboxTab>("ready");
	const [query, setQuery] = useState("");
	const [lowOpen, setLowOpen] = useState(false);
	const [selection, dispatchSel] = useReducer(selectionReducer, EMPTY_SELECTION);
	const [guardDropped, setGuard] = useState<GuardNote>({ ...NO_SKIPPED, range: false, closed: 0 });
	const [summaryLines, setSummaryLines] = useState<readonly string[]>(NO_LINES);
	const setGuardDropped = useCallback((skipped: Skipped, range = false, closed = 0): void => {
		setGuard({ ...skipped, range, closed });
		setSummaryLines(NO_LINES);
	}, []);
	const [pool, setPool] = useState<Pool>(NO_POOL);
	const [result, setResult] = useState<InstallRunResult | null>(null);
	const [settleOver, setSettleOver] = useState(false);
	return {
		guardDropped,
		setGuardDropped,
		summaryLines,
		setSummaryLines,
		pool,
		setPool,
		result,
		setResult,
		settleOver,
		setSettleOver,
		cards,
		setCards,
		dismissed,
		setDismissed,
		stale,
		setStale,
		announcement,
		setAnnouncement,
		notice,
		setNotice,
		tab,
		setTab,
		query,
		setQuery,
		lowOpen,
		setLowOpen,
		selection,
		dispatchSel,
	};
}

function shownStaleRows(flat: readonly Row[], stale: ReadonlySet<string>): Row[] {
	return flat.filter((r) => r.proposal !== null && stale.has(staleKeyOf(r.proposal)));
}

function takeStaleFocus(R: InboxRefs, shown: readonly Row[]): void {
	const focusRow = shown.find((r) => r.proposal !== null && staleKeyOf(r.proposal) === R.staleFocusRef.current);
	if (focusRow === undefined) return;
	R.staleFocusRef.current = null;
	R.focusNextRef.current = `head:${focusRow.key}`;
}

function withStaleCards(prev: Record<string, CardState>, shown: readonly Row[]): Record<string, CardState> {
	const next = { ...prev };
	for (const r of shown) if (next[r.key] === undefined) next[r.key] = STALE;
	return next;
}

function withoutShownStale(prev: ReadonlySet<string>, shown: readonly Row[]): ReadonlySet<string> {
	const next = new Set(prev);
	for (const r of shown) if (r.proposal !== null) next.delete(staleKeyOf(r.proposal));
	return next;
}

function useStaleNotice(R: InboxRefs, flat: readonly Row[], stale: ReadonlySet<string>, setCards: SetCards, setStale: SetSet): void {
	useEffect(() => {
		if (stale.size === 0) return;
		const shown = shownStaleRows(flat, stale);
		if (shown.length === 0) return;
		takeStaleFocus(R, shown);
		setCards((prev) => withStaleCards(prev, shown));
		setStale((prev) => withoutShownStale(prev, shown));
	}, [flat, stale, R, setCards, setStale]);
}

function useSelection(
	flat: readonly Row[],
	selection: SelectionState,
	dispatchSel: (action: SelectionAction) => void,
	onPruned: () => void,
	spare: readonly InboxProposal[],
	setPool: (pool: Pool) => void,
	lowOpen: boolean,
) {
	const liveSel = useMemo(() => {
		const rows = lowOpen ? flat : flat.filter((r) => !isLowEvidence(r));
		const spareShown = lowOpen ? spare : spare.filter((p) => p.evidence?.low !== true);
		return new Set([...selectableKeys(rows), ...spareShown.map((p) => selKey(p.id, p.sha))]);
	}, [flat, spare, lowOpen]);
	const selectionRef = useRef(selection);
	selectionRef.current = selection;
	useEffect(() => {
		if ([...selectionRef.current.selected].some((k) => !liveSel.has(k))) onPruned();
		dispatchSel({ type: "prune", live: liveSel });
	}, [liveSel, dispatchSel, onPruned]);
	const selected = useMemo(() => selectedProposals(flat, selection.selected, spare), [flat, selection, spare]);
	const clearSelection = useCallback((): void => {
		setPool(NO_POOL);
		dispatchSel({ type: "clear" });
	}, [dispatchSel, setPool]);
	const deselect = useCallback((keys: readonly string[]): void => dispatchSel({ type: "remove", keys }), [dispatchSel]);
	return { selected, clearSelection, deselect };
}

function useBucketRows(sets: RowSets, counts: BucketCounts | null, lists: Lists) {
	return useCallback(
		(bucket: InboxBucket) => ({
			rows: ignorableProposals(sets[bucket].rows),
			count: bucketCount(counts, bucket, sets[bucket], lists[bucket]),
			digest: bucketDigestOf(bucket, lists),
		}),
		[sets, counts, lists],
	);
}

function useCloseNotice(R: InboxRefs, setNotice: Dispatch<SetStateAction<string | null>>): () => void {
	const { focusNextRef } = R;
	return useCallback((): void => {
		setNotice(null);
		focusNextRef.current = "region";
	}, [setNotice, focusNextRef]);
}

type BatchFlows = ReturnType<typeof useBatchFlows>;

function RunResultView({ result, bindRef, onClose }: { result: InstallRunResult | null; bindRef: RefSetter; onClose(): void }) {
	if (result === null) return null;
	return (
		<div ref={bindRef} tabIndex={-1} className="flex shrink-0 items-start justify-between gap-2" data-ri-result="">
			<div className="min-w-0 text-sm text-[var(--ds-text-primary)]">
				<p className="break-words font-medium">{result.summary}</p>
				{result.stopped !== null && <p className="break-words">{result.stopped}</p>}
				{result.refused.length > 0 && (
					<>
						<p className="break-words">{`${result.refused.length} ${result.refused.length === 1 ? "rule was" : "rules were"} refused. Review ${result.refused.length === 1 ? "it" : "each"} on its own row.`}</p>
						<ul className="list-disc pl-5">
							{result.refused.map((r, index) => (
								<li key={`${r.name}:${index}`} className="break-words">{`${r.name}: ${r.reason}`}</li>
							))}
						</ul>
					</>
				)}
			</div>
			<Button type="button" variant="outline" size="sm" onClick={onClose}>
				Close
			</Button>
		</div>
	);
}

interface GuardNote extends Skipped {
	range: boolean;
	closed: number;
}

function guardNoteText({ range, closed, ...skipped }: GuardNote): string {
	const lead = range ? "The selection skipped" : "Select all skipped";
	const reasons = skipped.destructive + skipped.review > 0 ? skippedNote(skipped) : "";
	if (closed === 0) return `${lead} ${reasons}`;
	return reasons === "" ? `${lead} ${closedNote(closed)}` : `${lead} ${reasons} It also skipped ${closedNote(closed)}`;
}

function hasAutoInstalls(value: InboxValue | null): boolean {
	return value !== null && value.autoInstalled7d !== 0;
}


interface TabRows {
	rest: Row[];
	low: Row[];
}

function rowsForTab(sets: RowSets, buckets: readonly InboxBucket[], query: string): TabRows {
	const rest: Row[] = [];
	const low: Row[] = [];
	for (const bucket of buckets) {
		if (bucket === "install") {
			const split = splitLowEvidence(sets.install.rows);
			rest.push(...orderedRows(split.rest));
			low.push(...orderedRows(split.low));
		} else if (bucket === "older") {
			rest.push(...orderedRows(sets.older.rows));
		} else {
			rest.push(...orderedRows(sets.cannot.rows));
		}
	}
	return { rest: conversationsOf(rest, query), low: conversationsOf(low, query) };
}

function tabCountsOf(counts: BucketCounts | null, sets: RowSets, lists: Lists): Record<InboxTab, number> {
	const ready = bucketCount(counts, "install", sets.install, lists.install);
	const older = Math.max(0, bucketCount(counts, "older", sets.older, lists.older));
	const cannot = bucketCount(counts, "cannot", sets.cannot, lists.cannot);
	return { ready, older, cannot, all: ready + older + cannot };
}

function effectiveRead(proposal: InboxProposal, overlay: ReadonlyMap<string, boolean>): boolean {
	return overlay.get(proposal.id) ?? proposal.read;
}

function showingOf(buckets: readonly InboxBucket[], counts: BucketCounts | null, sets: RowSets, lists: Lists): Showing {
	const showing: Showing = { total: 0, mounted: 0, truncated: false };
	for (const bucket of buckets) {
		showing.total += Math.max(0, bucketCount(counts, bucket, sets[bucket], lists[bucket]));
		showing.mounted += sets[bucket].mounted;
		showing.truncated = showing.truncated || lists[bucket].meta.truncated;
	}
	return showing;
}

interface ConversationArgs {
	R: InboxRefs;
	openRow(key: string, settled?: boolean): void;
	read: ReadState;
	live: readonly InboxProposal[];
}

function useConversationActions({ R, openRow, read, live }: ConversationArgs) {
	const overlayRef = useRef(read.overlay);
	overlayRef.current = read.overlay;
	const liveRef = useRef(live);
	liveRef.current = live;
	const { markRead, markUnread } = read;
	const proposalOf = useCallback(
		(key: string): InboxProposal | null =>
			R.rowsRef.current.find((r) => r.key === key)?.proposal ?? liveRef.current.find((p) => keyOf(p) === key) ?? null,
		[R],
	);
	const onOpenRow = useCallback(
		(key: string, settled = false): void => {
			openRow(key, settled);
			const p = proposalOf(key);
			if (p !== null && !effectiveRead(p, overlayRef.current)) markRead(p.id);
		},
		[openRow, proposalOf, markRead],
	);
	const onMarkUnread = useCallback(
		(key: string): void => {
			const p = proposalOf(key);
			if (p !== null && p.status === "pending") markUnread(p.id);
		},
		[proposalOf, markUnread],
	);
	const onToggleRead = useCallback(
		(key: string): void => {
			const p = proposalOf(key);
			if (p === null) return;
			if (effectiveRead(p, overlayRef.current)) markUnread(p.id);
			else markRead(p.id);
		},
		[proposalOf, markRead, markUnread],
	);
	return { onOpenRow, onMarkUnread, onToggleRead };
}

function unreadIdsOf(list: readonly InboxProposal[] | null, overlay: ReadonlyMap<string, boolean>): string[] {
	return (list ?? []).filter((p) => p.status === "pending" && !effectiveRead(p, overlay)).map((p) => p.id);
}

async function markEveryUnreadRead(
	data: BucketData,
	read: ReadState,
	refresh: (bucket: InboxBucket, apply?: boolean) => Promise<unknown>,
): Promise<void> {
	const listed = unreadIdsOf(data.proposals, read.overlay);
	if (data.meta.unlisted === 0 && read.unread <= listed.length) {
		await read.markAllRead(listed);
		return;
	}
	const loaded = data.proposals?.length ?? 0;
	const unlisted = Math.max(data.meta.unlisted, read.unread - loaded, 1);
	const whole = await wholeInstallList({ ...data, meta: { ...data.meta, unlisted } });
	await read.markAllRead(unreadIdsOf(whole.list, read.overlay));
	await refresh("install", true);
}

const NO_PROPOSALS: readonly InboxProposal[] = [];

function pendingOf(list: readonly InboxProposal[] | null): readonly InboxProposal[] {
	return list === null ? NO_PROPOSALS : list.filter((p) => p.status === "pending");
}

function minuteNow(): number {
	return Math.ceil(Date.now() / 60_000) * 60_000;
}

interface PanelFlowArgs {
	flows: BatchFlows;
	selected: readonly InboxProposal[];
	guardDropped: GuardNote;
	summaryLines: readonly string[];
	notice: string | null;
	result: InstallRunResult | null;
	bind(name: string): RefSetter;
	onCloseNotice(): void;
	onCloseResult(): void;
	onClear(): void;
}

function guardNoteOf(summaryLines: readonly string[], g: GuardNote): string {
	if (summaryLines.length > 0) return "";
	return g.destructive + g.review + g.closed > 0 ? guardNoteText(g) : "";
}

function PanelNotices(a: PanelFlowArgs) {
	return (
		<>
			<NoticeBar notice={a.notice} onClose={a.onCloseNotice} />
			<RunResultView result={a.result} bindRef={a.bind("result")} onClose={a.onCloseResult} />
			<BulkBar
				count={a.selected.length}
				installable={installableOf(a.selected).length}
				destructive={destructiveCount(a.selected)}
				bulkWhy={skippedWhy(a.selected)}
				skipWhys={skippedWhys(a.selected)}
				busy={a.flows.busy}
				onIgnore={a.flows.onIgnoreSelected}
				onInstall={a.flows.onInstallSelected}
				summaryLines={a.summaryLines}
				guardNote={guardNoteOf(a.summaryLines, a.guardDropped)}
				onClear={a.onClear}
			/>
		</>
	);
}

interface TabControlArgs {
	tab: InboxTab;
	rest: readonly Row[];
	counts: Record<InboxTab, number>;
	lists: Lists;
	selected: ReadonlySet<string>;
	onSelectAll(bucket: InboxBucket): void;
	onIgnoreAll(bucket: InboxBucket): void;
}

function tabControlOf(a: TabControlArgs): TabControl | null {
	const bucket = tabSpec(a.tab).buckets[0];
	if (a.tab === "all" || bucket === undefined) return null;
	const keys = guardedKeys(a.rest).keys;
	const count = a.counts[a.tab];
	return {
		selectable: selectableKeys(a.rest).length,
		allSelected: keys.length > 0 && keys.every((k) => a.selected.has(k)),
		ignoreLabel: canIgnoreAllOf(bucket, a.lists, count) ? (bucket === "older" ? CLEAR_LABEL : `Ignore all (${count})`) : null,
		onSelectAll: () => a.onSelectAll(bucket),
		onIgnoreAll: () => a.onIgnoreAll(bucket),
	};
}

type RefreshAll = ReturnType<typeof useInboxFeeds>["refreshAll"];
type CloseRowIf = ReturnType<typeof useRowOpen>["closeRowIf"];

interface CardOpsArgs {
	R: InboxRefs;
	ui: InboxUi;
	closeRowIf: CloseRowIf;
	refreshAll: RefreshAll;
	refreshMs: number;
	refreshValue(): void;
}

function useCardOps({ R, ui, closeRowIf, refreshAll, refreshMs, refreshValue }: CardOpsArgs) {
	const prim = useCardPrimitives({
		R,
		setCards: ui.setCards,
		setDismissed: ui.setDismissed,
		setStale: ui.setStale,
		setAnnouncement: ui.setAnnouncement,
		setNotice: ui.setNotice,
		closeRowIf,
		refreshAll,
		refreshMs,
	});
	const actions = useCardActions({ R, prim, closeRowIf, refreshAll });
	const handlers = useCardHandlers(R, prim, actions);
	const onHold = useHold({ R, prim, closeRowIf, refreshAll }, refreshValue);
	const olderRowsRef = useRef<readonly Row[]>([]);
	const auto = useAutoUndo(R, actions, olderRowsRef);
	return { prim, actions, ...handlers, onHold, ...auto, olderRowsRef };
}

interface SelectionFlowArgs {
	R: InboxRefs;
	ui: InboxUi;
	prim: InboxPrim;
	lists: Lists;
	counts: BucketCounts | null;
	sets: RowSets;
	refreshAll: RefreshAll;
}

function useSelectionFlows({ R, ui, prim, lists, counts, sets, refreshAll }: SelectionFlowArgs) {
	const { cards, dismissed, selection, dispatchSel, lowOpen, setGuardDropped, setSettleOver } = ui;
	const resetNote = useCallback((): void => setGuardDropped(NO_SKIPPED), [setGuardDropped]);
	const spare = useMemo(
		() => spareProposals(lists.install.proposals, dismissed, cards, ui.pool),
		[lists.install.proposals, dismissed, cards, ui.pool],
	);
	const { selected, clearSelection, deselect } = useSelection(sets.flat, selection, dispatchSel, resetNote, spare, ui.setPool, lowOpen);
	const onClearSelection = useCallback((): void => {
		resetNote();
		clearSelection();
	}, [resetNote, clearSelection]);
	const bucketRows = useBucketRows(sets, counts, lists);
	const listed = useMemo(() => new Set(spare.map((p) => cardKey(p.id, p.sha))), [spare]);
	const listedRef = useRef<ReadonlySet<string>>(listed);
	listedRef.current = listed;
	const listedKeys = useCallback((): ReadonlySet<string> => listedRef.current, []);
	const onBatchConfirmed = useCallback((): void => setSettleOver(true), [setSettleOver]);
	const flows = useBatchFlows({
		R,
		prim,
		setDismissed: ui.setDismissed,
		refreshAll,
		clearSelection: onClearSelection,
		deselect,
		setResult: ui.setResult,
		listedKeys,
		onBatchConfirmed,
		selected,
		bucketRows,
	});
	return { selected, onClearSelection, flows };
}

type PanelList = InboxPanelProps["list"];
type InboxUi = ReturnType<typeof useInboxState>;
type InboxFlows = ReturnType<typeof useBatchFlows>;
type InboxPrim = ReturnType<typeof useCardPrimitives>;

interface ListHandlers {
	onTab: PanelList["onTab"];
	onMarkAllRead: PanelList["onMarkAllRead"];
	onOpen: PanelList["onOpen"];
	onSelect: PanelList["onSelect"];
	onSelectAll(bucket: InboxBucket): void;
	onIgnoreAll(bucket: InboxBucket): void;
	onInstallClosed: PanelList["onInstallClosed"];
	onToggleRead: PanelList["onToggleRead"];
	onToggleLow(): void;
	onCloseNotice(): void;
	onCloseResult(): void;
	onClearSelection(): void;
}

interface ListModelArgs {
	ui: InboxUi;
	flows: InboxFlows;
	prim: InboxPrim;
	read: ReadState;
	sets: RowSets;
	lists: Lists;
	counts: BucketCounts | null;
	selected: readonly InboxProposal[];
	tabRows: TabRows;
	tabCounts: Record<InboxTab, number>;
	partialNote: PartialNote | null;
	openKey: string | null;
	nowMs: number;
	settledFor(key: string): boolean;
	settings: ReactNode;
	autoControl: ReactNode;
	autoUndo: Readonly<Record<string, AutoRowUndo>>;
	onUndoAuto(key: string): void;
	handlers: ListHandlers;
}

function bulkNodeOf(a: ListModelArgs): ReactNode {
	const { ui, handlers: h } = a;
	return (
		<PanelNotices
			flows={a.flows}
			selected={a.selected}
			guardDropped={ui.guardDropped}
			summaryLines={ui.summaryLines}
			notice={ui.notice}
			result={ui.result}
			bind={a.prim.bind}
			onCloseNotice={h.onCloseNotice}
			onCloseResult={h.onCloseResult}
			onClear={h.onClearSelection}
		/>
	);
}

function listModelOf(a: ListModelArgs): PanelList {
	const { ui, read, handlers: h } = a;
	const buckets = tabSpec(ui.tab).buckets;
	return {
		rows: a.tabRows.rest,
		showing: showingOf(buckets, a.counts, a.sets, a.lists),
		low: { rows: a.tabRows.low, open: ui.lowOpen, onToggle: h.onToggleLow },
		tab: ui.tab,
		counts: a.tabCounts,
		query: ui.query,
		unread: read.unread,
		overlay: read.overlay,
		openKey: a.openKey,
		isChecked: (row: Row): boolean => isSelected(ui.selection.selected, row),
		nowMs: a.nowMs,
		tabControl: tabControlOf({ tab: ui.tab, rest: a.tabRows.rest, counts: a.tabCounts, lists: a.lists, selected: ui.selection.selected, onSelectAll: h.onSelectAll, onIgnoreAll: h.onIgnoreAll }),
		note: a.partialNote,
		bulk: bulkNodeOf(a),
		settings: a.settings,
		autoControl: a.autoControl,
		autoUndo: a.autoUndo,
		onUndoAuto: a.onUndoAuto,
		settledOf: a.settledFor,
		bindNode: a.prim.bindNode,
		onTab: h.onTab,
		onQuery: ui.setQuery,
		onMarkAllRead: h.onMarkAllRead,
		onOpen: h.onOpen,
		onSelect: h.onSelect,
		onInstallClosed: h.onInstallClosed,
		onIgnore: a.flows.onIgnore,
		onToggleRead: h.onToggleRead,
	};
}

function partialNoteOf(tab: InboxTab, partial: readonly PartialArchive[], onUndo: (partial: readonly PartialArchive[]) => void): PartialNote | null {
	const text = tab === "older" || tab === "all" ? partialArchiveNote(partial) : "";
	return text === "" ? null : { text, onUndo: () => onUndo(partial) };
}

interface FeedEffectArgs {
	open: boolean;
	withAutoInstalled: boolean;
	installList: readonly InboxProposal[] | null;
	refresh(bucket: InboxBucket, apply?: boolean): Promise<unknown>;
	refreshValue(): void;
}

function useFeedEffects({ open, withAutoInstalled, installList, refresh, refreshValue }: FeedEffectArgs): void {
	useEffect(() => {
		if (installList !== null) refreshValue();
	}, [installList, refreshValue]);
	useEffect(() => {
		if (open && withAutoInstalled) void refresh("older");
	}, [open, withAutoInstalled, refresh]);
}

interface PanelNavArgs {
	R: InboxRefs;
	open: boolean;
	closeRow(): void;
	setTab(tab: InboxTab): void;
	refresh(bucket: InboxBucket, apply?: boolean): Promise<unknown>;
}

function usePanelNav({ R, open, closeRow, setTab, refresh }: PanelNavArgs) {
	const onBack = useCallback((): void => {
		if (R.openKeyRef.current !== null) R.focusNextRef.current = `head:${R.openKeyRef.current}`;
		closeRow();
	}, [R, closeRow]);
	const onClosePanel = useCallback((): void => {
		closeRow();
		closeInboxPanel();
		focusInboxButton();
	}, [closeRow]);
	useEffect(() => {
		if (open) R.nodesRef.current.get("region")?.focus();
	}, [open, R]);
	const onTab = useCallback(
		(next: InboxTab): void => {
			setTab(next);
			for (const bucket of tabSpec(next).buckets) if (bucket !== "install") void refresh(bucket, true);
		},
		[setTab, refresh],
	);
	return { onBack, onClosePanel, onTab };
}

function settleDelayOf(settleOver: boolean, settleMs: number): number {
	return settleOver ? 0 : settleMs;
}

function autoEnabledOf(auto: AutoSettingsState): boolean {
	return auto.settings?.enabled === true;
}

export function RuleInboxPopup({
	pollMs = RULE_INBOX_POLL_MS,
	settleMs = RULE_INBOX_SETTLE_MS,
	refreshMs = RULE_INBOX_REFRESH_MS,
	valueDebounceMs,
}: RuleInboxPopupProps = {}) {
	const R = useInboxRefs();
	const ui = useInboxState();
	const { cards, dismissed, stale, tab, selection, dispatchSel, setNotice, lowOpen } = ui;
	const { open } = useInboxPanel();
	R.lowOpenRef.current = lowOpen;
	const { setLowOpen } = ui;
	const onToggleLow = useCallback((): void => setLowOpen((v) => !v), [setLowOpen]);
	const tabBuckets = useMemo(() => new Set(tabSpec(tab).buckets), [tab]);

	useMountEffects(R);
	const { openKey, settledKey, closeRow, openRow, closeRowIf } = useRowOpen(R, settleMs);
	const { value, failed: valueFailed, refreshValue } = useInboxValue(R);
	const withAutoInstalled = hasAutoInstalls(value);
	const wanted = useMemo(() => wantedBuckets(open, tabBuckets, withAutoInstalled), [open, tabBuckets, withAutoInstalled]);
	const sink = useAnswerSink(R, closeRow, ui.setDismissed, ui.setStale);
	const { lists, counts, unread: listUnread, refresh, refreshAll } = useInboxFeeds({ pollMs, R, wanted, sink });
	const installList = lists.install.proposals;
	useFeedEffects({ open, withAutoInstalled, installList, refresh, refreshValue });
	const onAutoSaved = useCallback((): void => {
		void refreshAll(true);
		refreshValue();
	}, [refreshAll, refreshValue]);
	const autoSettings = useAutoSettings(R, open, onAutoSaved);
	useFocusEffects(R, openKey);
	const { prim, actions, onInstall, onInstallWith, onRestore, onUndo, onClose, onHold, autoUndo, onUndoAuto, olderRowsRef } = useCardOps({
		R,
		ui,
		closeRowIf,
		refreshAll,
		refreshMs,
		refreshValue,
	});

	const sets = useRowSets(lists, dismissed, cards, stale, R.rowsRef);
	useEffect(() => {
		olderRowsRef.current = sets.older.rows;
	}, [sets.older.rows]);
	const { flat } = sets;
	useResettleOnStatus(R, openKey, openRowOf(flat, openKey));
	useAnnouncements(R, sets.install.rows, prim.announce, lists);
	useFollowInstalled(R, lists);
	const installShows = open && tabBuckets.has("install");
	const closedKeys = useMemo(() => closedInstallKeys(sets.install.rows, installShows), [sets.install, installShows]);
	const { settleOver, setSettleOver } = ui;
	const closedSettled = useClosedSettle(closedKeys, settleDelayOf(settleOver, settleMs));
	useStaleNotice(R, flat, stale, ui.setCards, ui.setStale);

	const { selected, onClearSelection, flows } = useSelectionFlows({ R, ui, prim, lists, counts, sets, refreshAll });

	const total = totalOf(counts, sets.install, lists);
	const allProposals = useMemo(() => unionOf(lists), [lists]);
	const pending = useMemo(() => pendingOf(installList), [installList]);
	const read = useReadState(allProposals, pending, listUnread ?? badgeOf(value, total));
	useEffect(() => publishUnread(read.unread), [read.unread]);
	const { onOpenRow, onMarkUnread, onToggleRead } = useConversationActions({ R, openRow, read, live: allProposals });
	const onInstallNext = useInstallNext(R, actions.install, onOpenRow);
	const { onSelect, onSelectAll, onIgnoreAll } = useBucketActions({
		R,
		sets,
		selection,
		dispatchSel,
		setGuardDropped: ui.setGuardDropped,
		openConfirm: flows.openConfirm,
		lists,
		dismissed,
		cards,
		pool: ui.pool,
		setPool: ui.setPool,
		setSummaryLines: ui.setSummaryLines,
		announce: prim.announce,
		setNotice,
	});
	const { onInstallClosed: installClosedRow } = flows;
	const onInstallClosed = useCallback(
		(key: string): void => {
			setSettleOver(true);
			installClosedRow(key);
		},
		[setSettleOver, installClosedRow],
	);
	const { setResult, setTab } = ui;
	const onCloseResult = useCallback((): void => setResult(null), [setResult]);
	const onKeyDown = useInboxKeys({ R, settleMs, onOpenRow, onMarkUnread, onSelect, onIgnore: flows.onIgnore, onInstallNext });
	const onCloseNotice = useCloseNotice(R, setNotice);

	const { onBack, onClosePanel, onTab } = usePanelNav({ R, open, closeRow, setTab, refresh });
	const installData = lists.install;
	const onMarkAllRead = useCallback((): void => {
		void markEveryUnreadRead(installData, read, refresh);
	}, [installData, read, refresh]);

	const tabRows = rowsForTab(sets, tabSpec(tab).buckets, ui.query);
	const tabCounts = tabCountsOf(counts, sets, lists);
	const olderAutoCount = sets.older.rows.filter(isAutoInstalledRow).length;
	const loadedHeld = useMemo(() => heldCountOf(sets.install.rows), [sets.install.rows]);
	const heldCount = useWholeHeldCount(R, autoEnabledOf(autoSettings), installData, loadedHeld);
	const partialNote = partialNoteOf(tab, partialOf(lists), flows.onUndoPartial);
	const nowMs = minuteNow();
	const onClosePane = useCallback(
		(key: string): void => {
			onClose(key);
			closeRowIf(key);
		},
		[onClose, closeRowIf],
	);
	const settledFor = (key: string): boolean => settledOf(settleMs, key, openKey, settledKey, closedSettled, settleOver);
	const pane = paneOf({
		row: openRowOf(flat, openKey),
		overlay: read.overlay,
		settledFor,
		nowMs,
		bindNode: prim.bindNode,
		handlers: {
			onInstall,
			onInstallClosed,
			onInstallNext,
			onInstallWith,
			onIgnore: flows.onIgnore,
			onRestore,
			onUndo,
			onClose: onClosePane,
			onHold,
			onToggleRead,
		},
	});
	const toastNode = <UndoToastView toast={flows.toast} onUndo={flows.onUndoToast} />;
	const listArgs: ListModelArgs = {
		ui,
		flows,
		prim,
		read,
		sets,
		lists,
		counts,
		selected,
		tabRows,
		tabCounts,
		partialNote,
		openKey,
		nowMs,
		settledFor,
		settings: (
			<ValuePanel
				auto={autoSettings}
				value={value}
				valueFailed={valueFailed}
				valueDebounceMs={valueDebounceMs}
				onRefreshValue={refreshValue}
			/>
		),
		autoControl: <AutoHeaderToggle auto={autoSettings} heldCount={heldCount} />,
		autoUndo,
		onUndoAuto,
		handlers: {
			onTab,
			onMarkAllRead,
			onOpen: onOpenRow,
			onSelect,
			onSelectAll,
			onIgnoreAll,
			onInstallClosed,
			onToggleRead,
			onToggleLow,
			onCloseNotice,
			onCloseResult,
			onClearSelection,
		},
	};

	return (
		<>
			<div role="status" aria-live="polite" className="sr-only">
				<span key={ui.announcement.n}>{ui.announcement.text}</span>
			</div>
			{open ? (
				<InboxPanel
					region={prim.bind("region")}
					onKeyDown={onKeyDown}
					onClose={onClosePanel}
					onBack={onBack}
					footer={toastNode}
					list={listModelOf(listArgs)}
					pane={pane}
				/>
			) : (
				toastNode
			)}
			<ConfirmSheet
				confirm={flows.confirm}
				selected={selected}
				autoCount={lists.older.meta.truncated ? null : olderAutoCount}
				settleMs={settleMs}
				onConfirm={flows.onConfirm}
				onCancel={flows.onCancelConfirm}
			/>
		</>
	);
}
