import {RULE_CATEGORIES} from "../../core/categories";

export type InboxBucket = "install" | "older" | "cannot";
export type InboxKind = "add" | "replace" | "mixed";

export interface InboxPreview {
	label: string;
	decisions: string[];
}

export interface InboxRisk {
	destructive: boolean;
	why: string[];
}

export interface InboxStats {
	asked: number;
	blocked: number;
	days: number;
	askedAll: number;
	blockedAll: number;
}

export const UNCATEGORIZED = "uncategorized";
export const DESTRUCTIVE_CATEGORY = "destructive-ops";
export const RISK_UNKNOWN: InboxRisk = {destructive: true, why: ["The risk of this rule is unknown. Treat it as destructive."]};

export interface TriageFields {
	kind: InboxKind | null;
	bulkSafe: boolean;
	reviewRequired: boolean;
	supersededBy: string | null;
	bucket: InboxBucket;
	targetHint: string | null;
	preview: InboxPreview | null;
	category: string;
	risk: InboxRisk;
	stats: InboxStats | null;
	bulkWhy: string | null;
}

export interface BucketCounts {
	install: number;
	older: number;
	cannot: number;
	bulkSafe: number;
}

export const BUCKETS: readonly InboxBucket[] = ["install", "older", "cannot"];

export const BUCKET_LABEL: Readonly<Record<InboxBucket, string>> = {
	install: "Can install",
	older: "Older versions",
	cannot: "Cannot install",
};

export const DISMISS_CAP = 200;
export const INSTALL_CAP = 50;

export const BATCH_URL = {
	dismiss: "/api/rules/inbox/batch/dismiss",
	undismiss: "/api/rules/inbox/batch/undismiss",
	install: "/api/rules/inbox/batch/install",
	undo: "/api/rules/inbox/batch/undo",
	archive: "/api/rules/inbox/batch/archive",
	unarchive: "/api/rules/inbox/batch/unarchive",
} as const;

export const RULE_INBOX_UNDO_MS = 10_000;

type Dict = Record<string, unknown>;

function isRecord(value: unknown): value is Dict {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isBucket(value: unknown): value is InboxBucket {
	return value === "install" || value === "older" || value === "cannot";
}

function nonEmptyString(value: unknown): string | null {
	return typeof value === "string" && value !== "" ? value : null;
}

function count(value: unknown): number | null {
	return typeof value === "number" && Number.isInteger(value) && value >= 0 ? value : null;
}

function kindOf(value: unknown): InboxKind | null {
	return value === "add" || value === "replace" || value === "mixed" ? value : null;
}

function previewOf(value: unknown): InboxPreview | null {
	if (!isRecord(value) || typeof value["label"] !== "string") return null;
	const decisions = Array.isArray(value["decisions"])
		? value["decisions"].filter((d): d is string => typeof d === "string")
		: [];
	return {label: value["label"], decisions};
}

const KNOWN_CATEGORIES: ReadonlySet<string> = new Set(RULE_CATEGORIES.map((c) => c.id));

export function parseCategory(value: unknown): string {
	return typeof value === "string" && KNOWN_CATEGORIES.has(value) ? value : UNCATEGORIZED;
}

export function parseRisk(value: unknown): InboxRisk {
	if (!isRecord(value) || typeof value["destructive"] !== "boolean") return RISK_UNKNOWN;
	const why = Array.isArray(value["why"]) ? value["why"].filter((w): w is string => typeof w === "string") : [];
	return {destructive: value["destructive"], why};
}

export function parseStats(value: unknown): InboxStats | null {
	if (!isRecord(value)) return null;
	const asked = count(value["asked"]);
	const blocked = count(value["blocked"]);
	const days = count(value["days"]);
	const askedAll = count(value["askedAll"]);
	const blockedAll = count(value["blockedAll"]);
	if (asked === null || blocked === null || days === null || askedAll === null || blockedAll === null) return null;
	return {asked, blocked, days, askedAll, blockedAll};
}

export function parseTriage(raw: Record<string, unknown>, status: string): TriageFields {
	const risk = parseRisk(raw["risk"]);
	const extra = {
		category: parseCategory(raw["category"]),
		risk,
		stats: parseStats(raw["stats"]),
		bulkWhy: nonEmptyString(raw["bulkWhy"]),
	};
	const pending = status === "pending";
	if (!("bucket" in raw)) {
		return {
			...extra,
			kind: null,
			bulkSafe: false,
			reviewRequired: pending,
			supersededBy: nonEmptyString(raw["supersededBy"]),
			bucket: pending ? "install" : "cannot",
			targetHint: null,
			preview: null,
		};
	}
	const known = isBucket(raw["bucket"]);
	const bucket: InboxBucket = isBucket(raw["bucket"]) ? raw["bucket"] : "cannot";
	return {
		...extra,
		kind: kindOf(raw["kind"]),
		bulkSafe: known && pending && raw["bulkSafe"] === true && !risk.destructive,
		reviewRequired: known && raw["reviewRequired"] === true,
		supersededBy: nonEmptyString(raw["supersededBy"]),
		bucket,
		targetHint: nonEmptyString(raw["targetHint"]),
		preview: previewOf(raw["preview"]),
	};
}

export function parseBucketCounts(body: unknown): BucketCounts | null {
	if (!isRecord(body) || !isRecord(body["counts"])) return null;
	const c = body["counts"];
	const install = count(c["install"]);
	const older = count(c["older"]);
	const cannot = count(c["cannot"]);
	const bulkSafe = count(c["bulkSafe"]);
	if (install === null || older === null || cannot === null || bulkSafe === null) return null;
	return {install, older, cannot, bulkSafe};
}

export interface PartialArchive {
	batchId: string;
	files: number;
}

export function parsePartialArchives(body: unknown): PartialArchive[] | null {
	if (!isRecord(body) || !Array.isArray(body["partialArchives"])) return null;
	return body["partialArchives"].flatMap((row): PartialArchive[] => {
		if (!isRecord(row)) return [];
		const batchId = nonEmptyString(row["batchId"]);
		const files = count(row["files"]);
		return batchId !== null && files !== null && files > 0 ? [{batchId, files}] : [];
	});
}

export function partialArchiveNote(partial: readonly PartialArchive[]): string {
	const files = partial.reduce((sum, p) => sum + p.files, 0);
	if (files === 0) return "";
	return files === 1
		? "1 file is still archived from an unfinished clear. Undo to restore it."
		: `${files} files are still archived from an unfinished clear. Undo to restore them.`;
}

export function bucketListUrl(bucket: InboxBucket, limit = 50): string {
	return `/api/rules/inbox?bucket=${bucket}&limit=${limit}`;
}

export function olderListUrl(limit = 50): string {
	return `/api/rules/inbox?limit=${limit}`;
}

export function bucketsOf<T extends {bucket: InboxBucket}>(rows: readonly T[]): Record<InboxBucket, T[]> {
	const out: Record<InboxBucket, T[]> = {install: [], older: [], cannot: []};
	for (const row of rows) {
		out[row.bucket].push(row);
	}
	return out;
}

export function categoryRank(id: string): number {
	if (id === DESTRUCTIVE_CATEGORY) return -1;
	if (id === UNCATEGORIZED) return Number.MAX_SAFE_INTEGER;
	const index = RULE_CATEGORIES.findIndex((c) => c.id === id);
	return index < 0 ? Number.MAX_SAFE_INTEGER : index;
}

export function categoryTitle(id: string): string {
	return id === UNCATEGORIZED ? "Uncategorized" : (RULE_CATEGORIES.find((c) => c.id === id)?.title ?? "Uncategorized");
}

export function groupByCategory<T extends {category: string; risk: InboxRisk}>(
	rows: readonly T[],
): Array<{category: string; rows: T[]; destructive: number}> {
	const groups = new Map<string, T[]>();
	for (const row of rows) {
		const group = groups.get(row.category);
		if (group === undefined) {
			groups.set(row.category, [row]);
		} else {
			group.push(row);
		}
	}
	return [...groups]
		.map(([category, groupRows]) => ({
			category,
			rows: groupRows,
			destructive: groupRows.filter((r) => r.risk.destructive).length,
		}))
		.sort((a, b) => categoryRank(a.category) - categoryRank(b.category));
}

export interface Skipped {
	destructive: number;
	review: number;
}

export const NO_SKIPPED: Skipped = {destructive: 0, review: 0};

export function selectAllKeys(
	items: readonly {key: string; destructive: boolean; review?: boolean}[],
): {keys: string[]; dropped: number} & Skipped {
	const keys = items.filter((i) => !i.destructive && i.review !== true).map((i) => i.key);
	const destructive = items.filter((i) => i.destructive).length;
	return {keys, dropped: items.length - keys.length, destructive, review: items.length - keys.length - destructive};
}

export function skippedSummary(s: Skipped): string {
	const parts: string[] = [];
	if (s.destructive > 0) parts.push(`${s.destructive} destructive ${s.destructive === 1 ? "rule" : "rules"}`);
	if (s.review > 0) parts.push(`${s.review} ${s.review === 1 ? "rule that needs its own review" : "rules that need their own review"}`);
	return parts.join(" and ");
}

const MAX_REASON_LINES = 3;

export function skipReasonLines(whys: readonly string[]): string[] {
	const counts = new Map<string, number>();
	for (const w of whys) counts.set(w, (counts.get(w) ?? 0) + 1);
	const lines = [...counts].map(([why, n]) => (n === 1 || counts.size === 1 ? why : `${why} (${n} rules)`));
	if (lines.length <= MAX_REASON_LINES) return lines;
	const rest = [...counts.values()].slice(MAX_REASON_LINES - 1).reduce((a, b) => a + b, 0);
	return [...lines.slice(0, MAX_REASON_LINES - 1), `${rest} more rules have other reasons.`];
}

const MAX_SUMMARY_REASONS = 5;

export function selectSummary(selected: number, review: number): string {
	if (review === 0) return `${selected} selected`;
	return `${selected} selected · ${review} ${review === 1 ? "needs" : "need"} review`;
}

export function reasonLines(whys: readonly string[]): string[] {
	const counts = new Map<string, number>();
	for (const why of whys) counts.set(why, (counts.get(why) ?? 0) + 1);
	const ranked = [...counts].sort((a, b) => b[1] - a[1]);
	const line = ([why, n]: [string, number]): string => `${why} (${n} ${n === 1 ? "rule" : "rules"})`;
	if (ranked.length <= MAX_SUMMARY_REASONS) return ranked.map(line);
	const rest = ranked.slice(MAX_SUMMARY_REASONS - 1).reduce((sum, [, n]) => sum + n, 0);
	return [...ranked.slice(0, MAX_SUMMARY_REASONS - 1).map(line), `${rest} more rules have other reasons.`];
}

export function skippedNote(s: Skipped): string {
	const total = s.destructive + s.review;
	return `${skippedSummary(s)}. Review ${total === 1 ? "it" : "each"} on its own row.`;
}

export function closedNote(n: number): string {
	return `${n} ${n === 1 ? "rule" : "rules"} in closed groups or lists.`;
}

export function selKey(id: string, sha: string): string {
	return `${id}:${sha}`;
}

export interface SelectionState {
	readonly selected: ReadonlySet<string>;
	readonly anchor: string | null;
}

export const EMPTY_SELECTION: SelectionState = {selected: new Set<string>(), anchor: null};

export type SelectionAction =
	| {type: "toggle"; key: string}
	| {type: "range"; key: string; order: readonly string[]}
	| {type: "selectAll"; keys: readonly string[]}
	| {type: "clear"}
	| {type: "remove"; keys: readonly string[]}
	| {type: "prune"; live: ReadonlySet<string>};

function withToggle(state: SelectionState, key: string): SelectionState {
	const selected = new Set(state.selected);
	if (selected.has(key)) {
		selected.delete(key);
	} else {
		selected.add(key);
	}
	return {selected, anchor: key};
}

function withRange(state: SelectionState, key: string, order: readonly string[]): SelectionState {
	const from = order.indexOf(state.anchor ?? "");
	const to = order.indexOf(key);
	if (state.anchor === null || from < 0 || to < 0) return withToggle(state, key);
	const selected = new Set(state.selected);
	for (const k of order.slice(Math.min(from, to), Math.max(from, to) + 1)) {
		selected.add(k);
	}
	return {selected, anchor: state.anchor};
}

function withRemove(state: SelectionState, keys: readonly string[]): SelectionState {
	const gone = new Set(keys);
	const selected = new Set([...state.selected].filter((k) => !gone.has(k)));
	const anchor = state.anchor !== null && gone.has(state.anchor) ? null : state.anchor;
	const unchanged = selected.size === state.selected.size && anchor === state.anchor;
	return unchanged ? state : {selected, anchor};
}

function withPrune(state: SelectionState, live: ReadonlySet<string>): SelectionState {
	const selected = new Set([...state.selected].filter((k) => live.has(k)));
	const anchor = state.anchor !== null && live.has(state.anchor) ? state.anchor : null;
	const unchanged = selected.size === state.selected.size && anchor === state.anchor;
	return unchanged ? state : {selected, anchor};
}

export function selectionReducer(state: SelectionState, action: SelectionAction): SelectionState {
	switch (action.type) {
		case "toggle":
			return withToggle(state, action.key);
		case "range":
			return withRange(state, action.key, action.order);
		case "selectAll":
			return {selected: new Set([...state.selected, ...action.keys]), anchor: state.anchor};
		case "clear":
			return EMPTY_SELECTION;
		case "remove":
			return withRemove(state, action.keys);
		case "prune":
			return withPrune(state, action.live);
	}
}

export function dismissItemsBody(
	rows: readonly {id: string; sha: string}[],
): {items: {id: string; sha: string}[]} | null {
	if (rows.length === 0 || rows.length > DISMISS_CAP) return null;
	return {items: rows.map((r) => ({id: r.id, sha: r.sha}))};
}

export function dismissBucketBody(bucket: InboxBucket, digest: string): {bucket: InboxBucket; digest: string} {
	return {bucket, digest};
}

export function installItemsBody(
	rows: readonly {id: string; sha: string; planSha: string; bulkSafe: boolean}[],
	partial = false,
): {items: {id: string; sha: string; planSha: string}[]; partial?: true} | null {
	if (rows.length === 0 || rows.length > INSTALL_CAP) return null;
	if (rows.some((r) => !r.bulkSafe || r.planSha === "")) return null;
	const items = rows.map((r) => ({id: r.id, sha: r.sha, planSha: r.planSha}));
	return partial ? {items, partial: true} : {items};
}

export function chunksByTarget<T extends {target: string}>(items: readonly T[], size = INSTALL_CAP): T[][] {
	const closed: T[][] = [];
	let open: T[] = [];
	for (const group of groupByTarget(items)) open = packGroup(closed, open, group, size);
	if (open.length > 0) closed.push(open);
	return closed;
}

function groupByTarget<T extends {target: string}>(items: readonly T[]): T[][] {
	const groups = new Map<string, T[]>();
	for (const item of items) groups.set(item.target, [...(groups.get(item.target) ?? []), item]);
	return [...groups.values()];
}

function packGroup<T>(closed: T[][], open: T[], group: T[], size: number): T[] {
	if (group.length > size) {
		if (open.length > 0) closed.push(open);
		const parts = chunksOf(group, size);
		closed.push(...parts.slice(0, -1));
		return parts[parts.length - 1] ?? [];
	}
	if (open.length + group.length <= size) return [...open, ...group];
	closed.push(open);
	return [...group];
}

export function chunksOf<T>(items: readonly T[], size = INSTALL_CAP): T[][] {
	const chunks: T[][] = [];
	for (let at = 0; at < items.length; at += size) chunks.push(items.slice(at, at + size));
	return chunks;
}

export function batchIdBody(batchId: string): {batchId: string} {
	return {batchId};
}

export interface BatchItemResult {
	id: string;
	ok: boolean;
	already: boolean;
	code: string | null;
	error: string | null;
}

export interface BatchReply {
	batchId: string;
	results: BatchItemResult[];
	restored: string[];
	skipped: string[];
	tag: string;
	counts: BucketCounts | null;
	count: number | null;
	digest: string | null;
	code: string | null;
}

function strings(value: unknown): string[] {
	return Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : [];
}

function batchItemOf(value: unknown): BatchItemResult {
	if (!isRecord(value) || typeof value["id"] !== "string") {
		return {id: "", ok: false, already: false, code: "bad_reply", error: null};
	}
	return {
		id: value["id"],
		ok: value["ok"] === true || value["status"] === "installed",
		already: value["already"] === true,
		code: nonEmptyString(value["code"]),
		error: nonEmptyString(value["error"]) ?? nonEmptyString(value["reason"]),
	};
}

export function parseBatchReply(body: unknown): BatchReply | null {
	if (!isRecord(body)) return null;
	const rawResults = body["results"];
	const hasLists = Array.isArray(body["restored"]) || Array.isArray(body["skipped"]);
	if (!Array.isArray(rawResults) && typeof body["code"] !== "string" && !hasLists) return null;
	return {
		batchId: typeof body["batchId"] === "string" ? body["batchId"] : "",
		results: Array.isArray(rawResults) ? rawResults.map(batchItemOf) : [],
		restored: strings(body["restored"]),
		skipped: strings(body["skipped"]),
		tag: typeof body["tag"] === "string" ? body["tag"] : "",
		counts: parseBucketCounts(body),
		count: count(body["count"]),
		digest: nonEmptyString(body["digest"]),
		code: nonEmptyString(body["code"]),
	};
}

export interface BatchSummary {
	ok: number;
	already: number;
	stale: number;
	gone: number;
	failed: number;
}

export function summarizeResults(results: readonly BatchItemResult[]): BatchSummary {
	const s: BatchSummary = {ok: 0, already: 0, stale: 0, gone: 0, failed: 0};
	for (const r of results) {
		if (r.ok) {
			if (r.already) s.already++;
			else s.ok++;
		} else if (r.code === "stale" || r.code === "collision") {
			s.stale++;
		} else if (r.code === "not_found") {
			s.gone++;
		} else {
			s.failed++;
		}
	}
	return s;
}

function plural(n: number, word: string): string {
	return `${n} ${word}${n === 1 ? "" : "s"}`;
}

export function batchSummaryText(verb: "Ignored" | "Installed" | "Restored" | "Undid", s: BatchSummary): string {
	const head = `${verb} ${plural(s.ok, "rule")}. ${s.stale} changed, ${s.gone} gone, ${s.failed} failed.`;
	return s.already > 0 ? `${head} ${s.already} already done.` : head;
}

export function installConfirmLabel(rules: number, newFiles: number, files: number): string {
	const head = `Install ${plural(rules, "rule")}`;
	if (newFiles === 0) return `${head} into ${plural(files, "file")}`;
	if (newFiles === files) return `${head} into ${plural(files, "new file")}`;
	return `${head} into ${plural(files, "file")} (${newFiles} new)`;
}

export type InboxKeyAction = "next" | "prev" | "toggleOpen" | "select" | "ignore" | "installNext" | "markUnread" | "close";

export const INBOX_KEYMAP: Readonly<Record<string, InboxKeyAction>> = {
	j: "next",
	ArrowDown: "next",
	k: "prev",
	ArrowUp: "prev",
	Enter: "toggleOpen",
	o: "toggleOpen",
	x: "select",
	i: "ignore",
	n: "installNext",
	u: "markUnread",
	Escape: "close",
};

export const INBOX_ARIA_KEYSHORTCUTS = "j k ArrowDown ArrowUp Enter o x i n u Escape";

const TEXT_ENTRY_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT"]);
const TERMINAL_SELECTOR = ".xterm,[data-terminal]";

interface KeyTarget {
	tagName?: unknown;
	isContentEditable?: unknown;
	getAttribute?: unknown;
	closest?: unknown;
}

function isTextEntry(target: KeyTarget): boolean {
	if (typeof target.tagName !== "string") return true;
	if (TEXT_ENTRY_TAGS.has(target.tagName.toUpperCase())) return true;
	if (target.isContentEditable === true) return true;
	if (typeof target.getAttribute !== "function") return false;
	const editable = (target.getAttribute as (name: string) => string | null).call(target, "contenteditable");
	return editable !== null && editable !== "false";
}

function isInTerminal(target: KeyTarget): boolean {
	if (typeof target.closest !== "function") return false;
	return (target.closest as (selector: string) => unknown).call(target, TERMINAL_SELECTOR) != null;
}

export function keyActionOf(e: {
	key: string;
	ctrlKey: boolean;
	metaKey: boolean;
	altKey: boolean;
	target: unknown;
}): InboxKeyAction | null {
	if (e.ctrlKey || e.metaKey || e.altKey) return null;
	if (typeof e.target !== "object" || e.target === null) return null;
	const target = e.target as KeyTarget;
	if (isTextEntry(target) || isInTerminal(target)) return null;
	if (!Object.keys(INBOX_KEYMAP).includes(e.key)) return null;
	return INBOX_KEYMAP[e.key] ?? null;
}

export function nextReviewId(
	rows: readonly {id: string; status: string; bulkSafe: boolean; reviewRequired: boolean}[],
	fromId: string,
): string | null {
	const start = rows.findIndex((r) => r.id === fromId);
	if (start < 0) return null;
	const next = rows
		.slice(start + 1)
		.find((r) => r.status === "pending" && (r.bulkSafe || r.reviewRequired));
	return next === undefined ? null : next.id;
}
