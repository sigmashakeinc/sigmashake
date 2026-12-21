import { csrfHeaders } from "../lib/csrf";
import { BACKGROUND_HEADER, callRefusal } from "../lib/whoami";
import { isRecord } from "./launch";

export const MAILBOX_BASE = "/api/mono/mailbox";

export const DASHBOARD_SENDER = "dashboard";

export const MAILBOX_POLL_MS = 5000;

export const MAILBOX_LIST_LIMIT = 200;

export const CLIENT_UNREACHABLE = "client_unreachable";

export const BAD_REPLY = "bad_reply";

export const ROLE_DENIED = "role_denied";

export const MAILBOX_OFFLINE = "mailbox_offline";

const TEXT_MAX_CHARS = 200;

export interface MailboxError {
	status: number | null;
	code: string;
	message: string;
	hint: string;
}

export type MailboxResult<T> = { ok: true; data: T } | { ok: false; error: MailboxError };

function cap(text: string): string {
	const trimmed = text.trim();
	return trimmed.length > TEXT_MAX_CHARS ? `${trimmed.slice(0, TEXT_MAX_CHARS)}...` : trimmed;
}

const FIXED_ERROR_TEXT: Record<string, string> = {
	[MAILBOX_OFFLINE]: "The mailbox is not running on this host.",
	mailbox_key_unavailable: "The mailbox key is missing on this host. The dashboard cannot sign a request.",
	mailbox_auth_failed: "The running mailbox refused the signed request of this host.",
	mailbox_upgrade_required: "The mailbox needs a newer signature. Update the dashboard and the mailbox.",
	mailbox_unavailable: "The mailbox is busy or has just started. Try again in a few seconds.",
	mailbox_nonce_unavailable: "The dashboard could not make a request nonce. Try again.",
	mailbox_bad_response: "The mailbox sent an answer that the dashboard cannot use.",
	mailbox_error: "The mailbox sent an answer that the dashboard cannot use.",
	mailbox_reply_too_large: "The mailbox answer is too large to show. Update and restart the mailbox.",
	invalid_status: "The mailbox rejected the list request.",
	invalid_limit: "The mailbox rejected the list request.",
	path_not_allowed: "This mailbox is too old for that action. Update and restart it.",
	not_found: "This mailbox is too old for that action. Update and restart it.",
	unknown_op: "This mailbox is too old for that action. Update and restart it.",
	unknown_recipient: "No mailbox has that address.",
	unknown_message: "That message does not exist any more.",
	unknown_swarm: "That swarm does not exist any more.",
	invalid_address: "The address is not valid. Use an id, or id@host.",
	invalid_sender: "The sender name is not valid. Use letters, digits and . _ : -",
	empty_body: "The message has no text.",
	body_too_large: "The text is too large.",
	goal_too_large: "The text is too large.",
	empty_goal: "The goal has no text.",
	already_cancelled: "That swarm has already finished.",
	already_done: "That swarm has already finished.",
	already_failed: "That swarm has already finished.",
	swarm_closed: "The swarm is not in a state that allows that action.",
	not_planned: "The swarm is not in a state that allows that action.",
	[CLIENT_UNREACHABLE]: "Could not reach the dashboard daemon.",
	[BAD_REPLY]: "The dashboard daemon answered with an unknown shape.",
};

export function errorText(code: string, status: number | null): string {
	const fixed = Object.hasOwn(FIXED_ERROR_TEXT, code) ? FIXED_ERROR_TEXT[code] : undefined;
	if (fixed !== undefined) return fixed;
	return `The request failed (${status === null ? "no answer" : `HTTP ${status}`}${code === "" ? "" : `, ${cap(code)}`}).`;
}

function failure(status: number | null, code: string, hint = "") {
	const error: MailboxError = { status, code, message: errorText(code, status), hint: cap(hint) };
	return { ok: false as const, error };
}

function httpFailure(res: Response, record: Record<string, unknown> | null) {
	const code = record && typeof record["error"] === "string" ? record["error"] : `HTTP ${res.status}`;
	const hint = record && typeof record["hint"] === "string" ? record["hint"] : "";
	return failure(res.status, code, hint);
}

interface CallOptions {
	background?: boolean;
}

function roleFailure(reason: string) {
	const failed = failure(403, ROLE_DENIED);
	failed.error.message = reason;
	return failed;
}

async function call<T>(
	path: string,
	init: RequestInit,
	fetchImpl: typeof fetch,
	parse: (body: Record<string, unknown>) => T | null,
	opts: CallOptions = {},
): Promise<MailboxResult<T>> {
	const refusal = init.method === "POST" ? callRefusal("POST", `${MAILBOX_BASE}/`, opts) : null;
	if (refusal !== null) return roleFailure(refusal);
	try {
		const res = await fetchImpl(`${MAILBOX_BASE}${path}`, init);
		const body: unknown = await res.json().catch(() => null);
		const record = isRecord(body) ? body : null;
		if (!res.ok) return httpFailure(res, record);
		const data = record ? parse(record) : null;
		return data === null ? failure(res.status, BAD_REPLY) : { ok: true, data };
	} catch {
		return failure(null, CLIENT_UNREACHABLE);
	}
}

function getInit(): RequestInit {
	return { headers: csrfHeaders() };
}

function postInit(body: unknown, background = false): RequestInit {
	return {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			...csrfHeaders(),
			...(background ? { [BACKGROUND_HEADER]: "1" } : {}),
		},
		body: JSON.stringify(body),
	};
}

function str(value: unknown): string {
	return typeof value === "string" ? value : "";
}

function num(value: unknown): number {
	return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function records(value: unknown): Record<string, unknown>[] {
	return Array.isArray(value) ? (value as unknown[]).filter(isRecord) : [];
}

export type MailboxStatus = "alive" | "dead" | "stale";

export function isMailboxStatus(value: string): value is MailboxStatus {
	return value === "alive" || value === "dead" || value === "stale";
}

export interface MailboxInfo {
	id: string;
	host: string;
	kind: string;
	harness: string;
	status: MailboxStatus;
	lastSeenAt: number;
}

export interface MailboxList {
	rows: MailboxInfo[];
	total: number;
	truncated: boolean;
}

export function parseMailboxes(body: Record<string, unknown>): MailboxList | null {
	if (!Array.isArray(body["mailboxes"])) return null;
	const rows: MailboxInfo[] = records(body["mailboxes"])
		.filter((m) => str(m["id"]) !== "")
		.map((m) => {
			const status = str(m["status"]);
			return {
				id: str(m["id"]),
				host: str(m["host"]),
				kind: str(m["kind"]),
				harness: str(m["harness"]),
				status: status === "dead" || status === "stale" ? status : "alive",
				lastSeenAt: num(m["last_seen_at"]),
			};
		});
	const reported = body["total"];
	const total = typeof reported === "number" && Number.isInteger(reported) && reported >= 0 ? reported : rows.length;
	return { rows, total, truncated: body["truncated"] === true && total > rows.length };
}

export interface MailMessage {
	id: string;
	fromId: string;
	fromHost: string;
	toId: string;
	subject: string;
	body: string;
	createdAt: number;
	readAt: number | null;
	ackedAt: number | null;
}

function parseMessage(m: Record<string, unknown>): MailMessage | null {
	const id = str(m["id"]);
	if (id === "") return null;
	return {
		id,
		fromId: str(m["from_id"]),
		fromHost: str(m["from_host"]),
		toId: str(m["to_id"]),
		subject: str(m["subject"]),
		body: str(m["body"]),
		createdAt: num(m["created_at"]),
		readAt: typeof m["read_at"] === "number" ? m["read_at"] : null,
		ackedAt: typeof m["acked_at"] === "number" ? m["acked_at"] : null,
	};
}

export function parseInbox(body: Record<string, unknown>): MailMessage[] | null {
	if (!Array.isArray(body["messages"])) return null;
	return records(body["messages"]).flatMap((m) => parseMessage(m) ?? []);
}

export type TaskStatus = "open" | "claimed" | "done" | "failed" | "cancelled";

const TASK_STATUSES: readonly TaskStatus[] = ["open", "claimed", "done", "failed", "cancelled"];

export interface SwarmMember {
	address: string;
	role: string;
	lastSeen: number;
}

export interface SwarmSummary {
	id: string;
	ref: string;
	goal: string;
	status: string;
	ownerHost: string;
	maxPerHost: number;
	createdAt: number;
	counts: Record<TaskStatus, number>;
	blocked: number;
	members: SwarmMember[];
}

function parseSummary(item: Record<string, unknown>): SwarmSummary | null {
	const swarm = item["swarm"];
	if (!isRecord(swarm) || str(swarm["id"]) === "") return null;
	const counts: Record<TaskStatus, number> = { open: 0, claimed: 0, done: 0, failed: 0, cancelled: 0 };
	const rawCounts = item["counts"];
	if (isRecord(rawCounts)) for (const status of TASK_STATUSES) counts[status] = num(rawCounts[status]);
	const ownerHost = str(swarm["owner_host"]);
	return {
		id: str(swarm["id"]),
		ref: ownerHost === "" ? str(swarm["id"]) : `${str(swarm["id"])}@${ownerHost}`,
		goal: str(swarm["goal"]),
		status: str(swarm["status"]),
		ownerHost,
		maxPerHost: num(swarm["max_per_host"]),
		createdAt: num(swarm["created_at"]),
		counts,
		blocked: num(item["blocked"]),
		members: records(item["members"]).map((m) => ({
			address: str(m["address"]),
			role: str(m["role"]),
			lastSeen: num(m["last_seen"]),
		})),
	};
}

export function parseSwarms(body: Record<string, unknown>): SwarmSummary[] | null {
	if (!Array.isArray(body["swarms"])) return null;
	return records(body["swarms"]).flatMap((s) => parseSummary(s) ?? []);
}

export interface SwarmTask {
	id: string;
	seq: number;
	kind: string;
	title: string;
	status: string;
	os: string;
	claimedBy: string;
	result: string;
}

export function parseTasks(body: Record<string, unknown>): SwarmTask[] | null {
	if (!Array.isArray(body["tasks"])) return null;
	return records(body["tasks"]).map((t) => {
		const by = str(t["claimed_by"]);
		const host = str(t["claimed_host"]);
		return {
			id: str(t["id"]),
			seq: num(t["seq"]),
			kind: str(t["kind"]),
			title: str(t["title"]),
			status: str(t["status"]),
			os: str(t["os"]),
			claimedBy: by === "" ? "" : host === "" ? by : `${by}@${host}`,
			result: str(t["result"]),
		};
	});
}

export interface MailboxHealth {
	host: string;
	version: string;
}

export function fetchMailboxHealth(fetchImpl: typeof fetch = fetch): Promise<MailboxResult<MailboxHealth>> {
	return call("/health", getInit(), fetchImpl, (b) => ({ host: str(b["host"]), version: str(b["version"]) }));
}

export function fetchMailboxes(
	status: MailboxStatus,
	fetchImpl: typeof fetch = fetch,
): Promise<MailboxResult<MailboxList>> {
	const query = new URLSearchParams({ status, limit: String(MAILBOX_LIST_LIMIT) });
	return call(`/mailboxes?${query.toString()}`, getInit(), fetchImpl, parseMailboxes);
}

export function fetchInbox(
	id: string,
	all: boolean,
	fetchImpl: typeof fetch = fetch,
): Promise<MailboxResult<MailMessage[]>> {
	return call(`/inbox/${encodeURIComponent(id)}${all ? "?all=1" : ""}`, getInit(), fetchImpl, parseInbox);
}

function parseOneMessage(body: Record<string, unknown>): MailMessage | null {
	const message = body["message"];
	return isRecord(message) ? parseMessage(message) : null;
}

export function readMailMessage(id: string, fetchImpl: typeof fetch = fetch): Promise<MailboxResult<MailMessage>> {
	return call("/message/read", postInit({ id }), fetchImpl, parseOneMessage);
}

export function ackMailMessage(id: string, fetchImpl: typeof fetch = fetch): Promise<MailboxResult<MailMessage>> {
	return call("/message/ack", postInit({ id }), fetchImpl, parseOneMessage);
}

export interface SendRequest {
	from: string;
	to: string;
	subject: string;
	body: string;
}

export interface SendReply {
	status: string;
	toId: string;
}

export function sendMailMessage(request: SendRequest, fetchImpl: typeof fetch = fetch): Promise<MailboxResult<SendReply>> {
	return call("/message/send", postInit(request), fetchImpl, (b) =>
		str(b["status"]) === "" ? null : { status: str(b["status"]), toId: str(b["to_id"]) },
	);
}

export function fetchSwarms(fetchImpl: typeof fetch = fetch): Promise<MailboxResult<SwarmSummary[]>> {
	return call("/swarm/list", postInit({}, true), fetchImpl, parseSwarms, { background: true });
}

export function fetchSwarmTasks(ref: string, fetchImpl: typeof fetch = fetch): Promise<MailboxResult<SwarmTask[]>> {
	return call("/swarm/tasks", postInit({ swarm: ref }, true), fetchImpl, parseTasks, { background: true });
}

export interface NewSwarm {
	goal: string;
	os: string;
	maxPerHost: number;
	autoStart: boolean;
}

export function createSwarm(request: NewSwarm, fetchImpl: typeof fetch = fetch): Promise<MailboxResult<{ ref: string }>> {
	const body: Record<string, unknown> = {
		goal: request.goal,
		max_per_host: request.maxPerHost,
		auto_start: request.autoStart,
		created_by: DASHBOARD_SENDER,
	};
	if (request.os !== "") body["os"] = request.os;
	return call("/swarm/create", postInit(body), fetchImpl, (b) =>
		str(b["ref"]) === "" ? null : { ref: str(b["ref"]) },
	);
}

export function startSwarm(ref: string, fetchImpl: typeof fetch = fetch): Promise<MailboxResult<Record<string, never>>> {
	return call("/swarm/start", postInit({ swarm: ref }), fetchImpl, () => ({}));
}

const CANCELLABLE: readonly string[] = ["planning", "planned", "running"];

export function canCancel(status: string): boolean {
	return CANCELLABLE.includes(status);
}

export function cancelSwarm(ref: string, fetchImpl: typeof fetch = fetch): Promise<MailboxResult<{ cancelledTasks: number }>> {
	return call("/swarm/cancel", postInit({ swarm: ref }), fetchImpl, (b) => ({ cancelledTasks: num(b["cancelled_tasks"]) }));
}

export async function cancelConfirmed(
	ref: string,
	confirmed: boolean,
	fetchImpl: typeof fetch = fetch,
): Promise<MailboxResult<{ cancelledTasks: number }> | null> {
	return confirmed ? cancelSwarm(ref, fetchImpl) : null;
}

export function badgeState(status: string): string {
	switch (status) {
		case "running":
			return "working";
		case "done":
		case "alive":
			return "live";
		case "planning":
		case "planned":
		case "stale":
			return "idle";
		case "failed":
		case "dead":
			return "error";
		default:
			return "";
	}
}

export function formatTime(ms: number): string {
	return ms > 0 ? new Date(ms).toLocaleString() : "";
}

export function countsText(counts: Record<TaskStatus, number>): string {
	const parts = TASK_STATUSES.filter((status) => counts[status] > 0).map((status) => `${counts[status]} ${status}`);
	return parts.length === 0 ? "no tasks" : parts.join(", ");
}

export function unreadCount(messages: readonly MailMessage[]): number {
	return messages.filter((m) => m.readAt === null).length;
}

export function sendProblem(request: SendRequest): string | null {
	if (request.to.trim() === "") return "Enter the address of the mailbox.";
	if (request.from.trim() === "") return "Enter a sender name.";
	if (request.body.trim() === "") return "Enter the message text.";
	return null;
}
