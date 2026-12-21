import { csrfHeaders } from "../lib/csrf";
import { callRefusal } from "../lib/whoami";
import { isRecord } from "./launch";
import {
	BAD_REPLY,
	CLIENT_UNREACHABLE,
	type MailboxError,
	type MailboxResult,
	ROLE_DENIED,
} from "./mailbox";

export const EVIDENCE_PATH = "/api/json/workspace/platform-parity/agent-evidence";

export const EVIDENCE_DECIDE_PATH = `${EVIDENCE_PATH}/decide`;

export const EVIDENCE_DECIDE_MAX = 100;

export type EvidenceDecision = "approve" | "reject";

export interface EvidenceEntry {
	id: string;
	featureId: string;
	os: string;
	command: string;
	rc: number;
	logSha256: string;
	gitSha: string;
	note: string;
	submittedAt: number;
	submittedBy: string;
}

export interface EvidenceList {
	entries: EvidenceEntry[];
	pending: number;
	pendingCap: number;
	os: string;
	truncated: boolean;
}

export interface EvidenceRefusal {
	id: string;
	code: string;
}

export interface DecideResult {
	decision: EvidenceDecision;
	decided: string[];
	refused: EvidenceRefusal[];
	by: string;
}

const FIXED_TEXT: Record<string, string> = {
	[CLIENT_UNREACHABLE]: "Could not reach the dashboard daemon.",
	[BAD_REPLY]: "The dashboard daemon answered with an unknown shape.",
	evidence_none_decidable: "Nothing changed. Those entries were already decided, or the rows changed. The list shows the new state.",
	evidence_parity_write_failed: "The parity store could not be written. No entry changed.",
	evidence_store_busy: "The queue is busy. Try again in a few seconds.",
	evidence_store_error: "The queue could not be saved. No entry changed.",
	evidence_principal_refused: "Only the owner or a named operator can decide on evidence.",
	evidence_bad_ids: "The selection is not valid. Select between 1 and 100 entries.",
	attest_bad_body: "The request was not valid.",
	not_found: "The evidence queue is not in this build of the daemon.",
};

const TEXT_MAX_CHARS = 200;

function cap(text: string): string {
	const trimmed = text.trim();
	return trimmed.length > TEXT_MAX_CHARS ? `${trimmed.slice(0, TEXT_MAX_CHARS)}...` : trimmed;
}

export function parityErrorText(code: string, status: number | null): string {
	const fixed = Object.hasOwn(FIXED_TEXT, code) ? FIXED_TEXT[code] : undefined;
	if (fixed !== undefined) return fixed;
	return `The request failed (${status === null ? "no answer" : `HTTP ${status}`}${code === "" ? "" : `, ${cap(code)}`}).`;
}

function failure(status: number | null, code: string): { ok: false; error: MailboxError } {
	return { ok: false, error: { status, code, message: parityErrorText(code, status), hint: "" } };
}

function roleRefusal(method: "GET" | "POST", path: string): { ok: false; error: MailboxError } | null {
	if (method !== "POST") return null;
	const refusal = callRefusal("POST", path);
	if (refusal === null) return null;
	const failed = failure(403, ROLE_DENIED);
	failed.error.message = refusal;
	return failed;
}

function requestInit(method: "GET" | "POST", body: unknown): RequestInit {
	if (method === "GET") return { headers: csrfHeaders() };
	return { method, headers: { "Content-Type": "application/json", ...csrfHeaders() }, body: JSON.stringify(body) };
}

function errorCode(record: Record<string, unknown> | null, status: number): string {
	if (record && typeof record["code"] === "string") return record["code"];
	return status === 404 ? "not_found" : `HTTP ${status}`;
}

async function call<T>(
	method: "GET" | "POST",
	path: string,
	body: unknown,
	fetchImpl: typeof fetch,
	parse: (record: Record<string, unknown>) => T | null,
): Promise<MailboxResult<T>> {
	const refused = roleRefusal(method, path);
	if (refused !== null) return refused;
	try {
		const res = await fetchImpl(path, requestInit(method, body));
		const reply: unknown = await res.json().catch(() => null);
		const record = isRecord(reply) ? reply : null;
		if (!res.ok) return failure(res.status, errorCode(record, res.status));
		const data = record ? parse(record) : null;
		return data === null ? failure(res.status, BAD_REPLY) : { ok: true, data };
	} catch {
		return failure(null, CLIENT_UNREACHABLE);
	}
}

function str(value: unknown): string {
	return typeof value === "string" ? value : "";
}

function num(value: unknown): number {
	return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function parseEntry(item: unknown): EvidenceEntry | null {
	if (!isRecord(item) || str(item["id"]) === "") return null;
	return {
		id: str(item["id"]),
		featureId: str(item["featureId"]),
		os: str(item["os"]),
		command: str(item["command"]),
		rc: num(item["rc"]),
		logSha256: str(item["logSha256"]),
		gitSha: str(item["gitSha"]),
		note: str(item["note"]),
		submittedAt: num(item["submittedAt"]),
		submittedBy: str(item["submittedBy"]),
	};
}

export function parseEvidenceList(body: Record<string, unknown>): EvidenceList | null {
	if (!Array.isArray(body["entries"])) return null;
	const entries = (body["entries"] as unknown[]).flatMap((item) => parseEntry(item) ?? []);
	return {
		entries,
		pending: num(body["pending"]) || entries.length,
		pendingCap: num(body["pendingCap"]),
		os: str(body["os"]),
		truncated: body["truncated"] === true,
	};
}

export function parseDecide(body: Record<string, unknown>): DecideResult | null {
	const decision = body["decision"];
	if (decision !== "approve" && decision !== "reject") return null;
	if (!Array.isArray(body["decided"])) return null;
	const decided = (body["decided"] as unknown[]).filter((id): id is string => typeof id === "string");
	const refused = Array.isArray(body["refused"])
		? (body["refused"] as unknown[]).flatMap((item) =>
				isRecord(item) && str(item["id"]) !== "" ? [{ id: str(item["id"]), code: str(item["code"]) }] : [],
			)
		: [];
	return { decision, decided, refused, by: str(body["by"]) };
}

export function fetchPendingEvidence(fetchImpl: typeof fetch = fetch): Promise<MailboxResult<EvidenceList>> {
	return call("GET", `${EVIDENCE_PATH}?status=pending`, null, fetchImpl, parseEvidenceList);
}

export function decideEvidence(
	ids: readonly string[],
	decision: EvidenceDecision,
	fetchImpl: typeof fetch = fetch,
): Promise<MailboxResult<DecideResult>> {
	if (ids.length === 0 || ids.length > EVIDENCE_DECIDE_MAX) {
		return Promise.resolve(failure(null, "evidence_bad_ids"));
	}
	return call("POST", EVIDENCE_DECIDE_PATH, { ids, decision }, fetchImpl, parseDecide);
}

export function pruneSelection(selected: ReadonlySet<string>, entries: readonly EvidenceEntry[]): Set<string> {
	const live = new Set(entries.map((entry) => entry.id));
	return new Set([...selected].filter((id) => live.has(id)));
}

export function toggleSelected(selected: ReadonlySet<string>, id: string): Set<string> {
	const next = new Set(selected);
	if (next.has(id)) next.delete(id);
	else next.add(id);
	return next;
}

export function toggleAll(selected: ReadonlySet<string>, entries: readonly EvidenceEntry[]): Set<string> {
	const everyone = entries.length > 0 && entries.every((entry) => selected.has(entry.id));
	return everyone ? new Set() : new Set(entries.map((entry) => entry.id));
}

export function ageText(thenMs: number, nowMs: number): string {
	const seconds = Math.max(0, Math.floor((nowMs - thenMs) / 1000));
	if (seconds < 60) return `${seconds} s`;
	if (seconds < 3600) return `${Math.floor(seconds / 60)} min`;
	if (seconds < 86400) return `${Math.floor(seconds / 3600)} h`;
	return `${Math.floor(seconds / 86400)} d`;
}

export function shortHash(hash: string, n = 12): string {
	return hash.length > n ? hash.slice(0, n) : hash;
}

export function confirmText(decision: EvidenceDecision, selected: readonly EvidenceEntry[]): string {
	const count = selected.length;
	const noun = count === 1 ? "entry" : "entries";
	if (decision === "reject") return `Reject ${count} ${noun}? No parity cell changes.`;
	const failing = selected.filter((entry) => entry.rc !== 0).length;
	const tail = failing === 0 ? "" : ` ${failing} of them have a non-zero exit code and write a fail cell.`;
	return `Approve ${count} ${noun}? Each one writes a parity cell for its row on this OS: pass when the exit code is 0, fail otherwise.${tail}`;
}

export function decideNotice(result: DecideResult): string {
	const verb = result.decision === "approve" ? "Approved" : "Rejected";
	const done = `${verb} ${result.decided.length} ${result.decided.length === 1 ? "entry" : "entries"}.`;
	if (result.refused.length === 0) return done;
	const codes = [...new Set(result.refused.map((r) => r.code).filter((c) => c !== ""))].join(", ");
	return `${done} ${result.refused.length} not changed${codes === "" ? "" : ` (${codes})`}.`;
}
