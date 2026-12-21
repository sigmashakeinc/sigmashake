import { csrfHeaders } from "../lib/csrf";
import { isRecord } from "./launch";

export const REMOTE_PROMPT_MAX_BYTES = 8 * 1024;

export const REMOTE_COMMAND_MAX_BYTES = 2 * 1024;

export const WINDOWS_PROMPT_LIMIT = 3000;

export const PREVIEW_LINES = 200;

export const CLIENT_UNREACHABLE = "client_unreachable";

export const BAD_REPLY = "bad_reply";

const DETAIL_MAX_CHARS = 200;

export function utf8Length(text: string): number {
	return new TextEncoder().encode(text).length;
}

export interface WindowsBudget {
	limit: number;
	used: number;
	remaining: number;
	over: boolean;
}

export function windowsBudget(
	text: string,
	limit: number = WINDOWS_PROMPT_LIMIT,
): WindowsBudget {
	const used = utf8Length(text);
	return { limit, used, remaining: limit - used, over: used > limit };
}

export interface RemoteError {
	status: number | null;
	code: string;
	message: string;
}

export type RemoteResult<T> =
	| { ok: true; data: T }
	| { ok: false; error: RemoteError };

export function isMeshCode(code: string): boolean {
	return code.startsWith("mesh_");
}

function cap(text: string): string {
	return text.length > DETAIL_MAX_CHARS ? `${text.slice(0, DETAIL_MAX_CHARS)}...` : text;
}

const FIXED_ERROR_TEXT: ReadonlyMap<string, string> = new Map([
	["runner_busy", "The host is busy with another request. Try again in a moment."],
	[
		"mesh_auth_failed",
		"The gov server could not sign in to the mesh planner. This is a server setup fault, not a browser fault.",
	],
	[
		"mesh_unauthorized",
		"The gov server could not sign in to the mesh planner. This is a server setup fault, not a browser fault.",
	],
	["use_local", "This host is the gov host itself. Use the local launch."],
	[
		BAD_REPLY,
		"The daemon answered with an unknown shape. A session can exist. Check the Sessions page before you launch again.",
	],
]);

const DETAIL_ERROR_TEXT: ReadonlyMap<
	string,
	(detail: string, peerStatus: number | null) => string
> = new Map<string, (detail: string, peerStatus: number | null) => string>([
	["invalid_body", (d) => `The host refused the request as invalid${d}.`],
	["invalid_runner", (d) => `The host refused the request as invalid${d}.`],
	["invalid_session_id", (d) => `The host refused the request as invalid${d}.`],
	["unknown_runner", (d) => `The mesh does not know this host${d}.`],
	[
		"runner_not_ready",
		(d) => `The host is not ready. Refresh the host list and wait until it shows online${d}.`,
	],
	[
		"payload_too_large",
		(d) =>
			`The request is too large. A Windows host refuses an ssh command over 8000 characters. Shorten the prompt or the command${d}.`,
	],
	[
		"peer_error",
		(d, peerStatus) =>
			`The host or its ssh link failed${peerStatus === null ? "" : ` (host HTTP ${peerStatus})`}${d}.`,
	],
	["peer_timeout", (d) => `The host did not answer in time${d}.`],
	["mesh_unreachable", (d) => `The mesh planner is not reachable. Only this host is available${d}.`],
	[CLIENT_UNREACHABLE, (d) => `Could not reach the daemon${d}.`],
]);

export function errorText(
	code: string,
	status: number | null,
	serverMessage: string,
	peerStatus: number | null = null,
): string {
	const fixed = FIXED_ERROR_TEXT.get(code);
	if (fixed !== undefined) return fixed;
	const message = serverMessage.trim();
	const detail = message === "" ? "" : ` (${cap(message)})`;
	const withDetail = DETAIL_ERROR_TEXT.get(code);
	if (withDetail) return withDetail(detail, peerStatus);
	if (code === "peer_not_governed" && message === "") {
		return "The host started the session without SSG governance, so the session was refused. Update ssg on the host.";
	}
	return message === ""
		? `The request failed (${status === null ? "no answer" : `HTTP ${status}`}).`
		: cap(message);
}

function failure(
	status: number | null,
	code: string,
	serverMessage: string,
	peerStatus: number | null = null,
): { ok: false; error: RemoteError } {
	return {
		ok: false,
		error: { status, code, message: errorText(code, status, serverMessage, peerStatus) },
	};
}

function errorFromBody(status: number, body: unknown): { ok: false; error: RemoteError } {
	const record = isRecord(body) ? body : {};
	const code =
		typeof record["code"] === "string" && record["code"] !== ""
			? record["code"]
			: `HTTP ${status}`;
	const message = typeof record["error"] === "string" ? record["error"] : "";
	const peer = record["peer_status"];
	return failure(status, code, message, typeof peer === "number" ? peer : null);
}

async function call<T>(
	path: string,
	init: RequestInit,
	fetchImpl: typeof fetch,
	parse: (body: Record<string, unknown>) => T | null,
): Promise<RemoteResult<T>> {
	try {
		const res = await fetchImpl(path, init);
		const body: unknown = await res.json().catch(() => null);
		if (!res.ok) return errorFromBody(res.status, body);
		const data = isRecord(body) ? parse(body) : null;
		if (data === null) return failure(res.status, BAD_REPLY, "");
		return { ok: true, data };
	} catch (err) {
		return failure(null, CLIENT_UNREACHABLE, err instanceof Error ? err.message : String(err));
	}
}

function postInit(body: unknown): RequestInit {
	return {
		method: "POST",
		headers: { "Content-Type": "application/json", ...csrfHeaders() },
		body: JSON.stringify(body),
	};
}

function remoteBase(runner: string): string {
	return `/api/terminal/remote/${encodeURIComponent(runner)}`;
}

export interface RemoteSession {
	id: string;
}

export function createRemoteSession(
	runner: string,
	request: { prompt: string; cwd: string; title: string },
	fetchImpl: typeof fetch = fetch,
): Promise<RemoteResult<RemoteSession>> {
	const body: Record<string, string> = {
		agent: "claude",
		prompt: request.prompt,
		title: request.title,
	};
	if (request.cwd !== "") body["cwd"] = request.cwd;
	return call(`${remoteBase(runner)}/sessions`, postInit(body), fetchImpl, (reply) => {
		const session = reply["session"];
		const id = isRecord(session) ? session["id"] : undefined;
		return typeof id === "string" && id !== "" ? { id } : null;
	});
}

export interface ExecReply {
	sessionId: string;
}

function parseExec(reply: Record<string, unknown>): ExecReply | null {
	const id = reply["sessionId"];
	return typeof id === "string" && id !== "" ? { sessionId: id } : null;
}

function execBody(request: { command: string; cwd: string; title: string }) {
	const body: Record<string, string> = { command: request.command, title: request.title };
	if (request.cwd !== "") body["cwd"] = request.cwd;
	return body;
}

export function execRemote(
	runner: string,
	request: { command: string; cwd: string; title: string },
	fetchImpl: typeof fetch = fetch,
): Promise<RemoteResult<ExecReply>> {
	return call(`${remoteBase(runner)}/exec`, postInit(execBody(request)), fetchImpl, parseExec);
}

export function execLocal(
	request: { command: string; cwd: string; title: string },
	fetchImpl: typeof fetch = fetch,
): Promise<RemoteResult<ExecReply>> {
	return call("/api/terminal/exec", postInit(execBody(request)), fetchImpl, parseExec);
}

export interface PreviewReply {
	preview: string;
	truncated: boolean;
	latencyMs: number | null;
}

export function fetchRemotePreview(
	runner: string,
	sessionId: string,
	lines: number = PREVIEW_LINES,
	fetchImpl: typeof fetch = fetch,
): Promise<RemoteResult<PreviewReply>> {
	const path = `${remoteBase(runner)}/sessions/${encodeURIComponent(sessionId)}/preview?lines=${lines}`;
	return call(path, { headers: csrfHeaders() }, fetchImpl, (reply) => {
		const preview = reply["preview"];
		if (typeof preview !== "string") return null;
		const latency = reply["latency_ms"];
		return {
			preview,
			truncated: reply["truncated"] === true,
			latencyMs: typeof latency === "number" ? latency : null,
		};
	});
}

export function killRemoteSession(
	runner: string,
	sessionId: string,
	fetchImpl: typeof fetch = fetch,
): Promise<RemoteResult<Record<string, never>>> {
	const path = `${remoteBase(runner)}/sessions/${encodeURIComponent(sessionId)}`;
	return call(path, { method: "DELETE", headers: csrfHeaders() }, fetchImpl, () => ({}));
}
