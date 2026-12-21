import { csrfHeaders } from "../../lib/csrf";
import { callRefusal } from "../../lib/whoami";

export const AUTO_URL = "/api/rules/inbox/auto";
export const VALUE_URL = "/api/rules/inbox/value";
export const VALUE_EVENT = "rule-inbox-value";

export type InstalledBy = "auto" | "human";

export interface AutoSettings {
	enabled: boolean;
	paused: boolean;
	graceSeconds: number;
	updatedAt: string | null;
	updatedBy: string | null;
	stopped: string | null;
}

export interface AutoState {
	eligible: boolean;
	reason: string;
	installAt: string | null;
	hold: boolean;
	installId?: string;
}

export interface Evidence {
	wouldFire: number | null;
	windowDays: number;
	low: boolean;
}

export interface ValueCounts {
	blocked: number | null;
	asked: number | null;
}

export interface InboxValue {
	asOf: string;
	h24: ValueCounts;
	d7: ValueCounts;
	autoInstalled7d: number | null;
	awaitingReview: number;
	lowEvidence: number;
}

export type AutoFetch = { ok: true; settings: AutoSettings } | { ok: false; message: string };
export type ValueFetch = { ok: true; value: InboxValue } | { ok: false; message: string; status?: number };
export type HoldFetch = { ok: true; id: string; hold: boolean } | { ok: false; message: string };

type Plain = Record<string, unknown>;

function isPlain(v: unknown): v is Plain {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}

function textOrNull(v: unknown): string | null | undefined {
	if (v === null) return null;
	return typeof v === "string" ? v : undefined;
}

function countOrNull(v: unknown): number | null | undefined {
	return v === null ? null : countValue(v);
}

function countValue(v: unknown): number | undefined {
	return typeof v === "number" && Number.isFinite(v) && v >= 0 ? v : undefined;
}

export function parseAutoSettings(body: unknown): AutoSettings | null {
	if (!isPlain(body)) return null;
	const updatedAt = textOrNull(body["updatedAt"]);
	const updatedBy = textOrNull(body["updatedBy"]);
	const graceSeconds = countValue(body["graceSeconds"]);
	if (typeof body["enabled"] !== "boolean" || typeof body["paused"] !== "boolean") return null;
	if (graceSeconds === undefined || updatedAt === undefined || updatedBy === undefined) return null;
	const stopped = body["stopped"] === undefined ? null : textOrNull(body["stopped"]);
	if (stopped === undefined) return null;
	return { enabled: body["enabled"], paused: body["paused"], graceSeconds, updatedAt, updatedBy, stopped };
}

export function parseAutoState(body: unknown): AutoState | null {
	if (!isPlain(body)) return null;
	const installAt = textOrNull(body["installAt"]);
	if (typeof body["eligible"] !== "boolean" || typeof body["hold"] !== "boolean") return null;
	if (typeof body["reason"] !== "string" || installAt === undefined) return null;
	const state: AutoState = { eligible: body["eligible"], reason: body["reason"], installAt, hold: body["hold"] };
	if (typeof body["installId"] === "string" && body["installId"] !== "") state.installId = body["installId"];
	return state;
}

export function parseEvidence(body: unknown): Evidence | null {
	if (!isPlain(body)) return null;
	const wouldFire = countOrNull(body["wouldFire"]);
	const windowDays = countValue(body["windowDays"]);
	if (wouldFire === undefined || windowDays === undefined || typeof body["low"] !== "boolean") return null;
	return { wouldFire, windowDays, low: body["low"] };
}

function parseCounts(body: unknown): ValueCounts | null {
	if (!isPlain(body)) return null;
	const blocked = countOrNull(body["blocked"]);
	const asked = countOrNull(body["asked"]);
	if (blocked === undefined || asked === undefined) return null;
	return { blocked, asked };
}

export function parseInboxValue(body: unknown): InboxValue | null {
	if (!isPlain(body) || typeof body["asOf"] !== "string") return null;
	const h24 = parseCounts(body["h24"]);
	const d7 = parseCounts(body["d7"]);
	const autoInstalled7d = countOrNull(body["autoInstalled7d"]);
	const awaitingReview = countValue(body["awaitingReview"]);
	const lowEvidence = countValue(body["lowEvidence"]);
	if (h24 === null || d7 === null || autoInstalled7d === undefined || awaitingReview === undefined || lowEvidence === undefined) {
		return null;
	}
	return { asOf: body["asOf"], h24, d7, autoInstalled7d, awaitingReview, lowEvidence };
}

export function clockText(iso: string | null | undefined): string | null {
	if (typeof iso !== "string") return null;
	const at = new Date(iso);
	if (Number.isNaN(at.getTime())) return null;
	return `${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`;
}

const NETWORK_TEXT = "The request did not complete. Check the connection and try again.";
const UNREADABLE_TEXT = "The answer was not readable.";

function failureText(status: number): string {
	if (status === 401 || status === 403) return "You cannot change this. Check your sign-in and your role.";
	return `The request did not complete (HTTP ${status}).`;
}

async function readJson(res: Response): Promise<unknown> {
	return res.json().catch(() => null);
}

async function send(url: string, init: RequestInit): Promise<{ status: number; body: unknown } | null> {
	let res: Response;
	try {
		res = await fetch(url, init);
	} catch {
		return null;
	}
	return { status: res.status, body: await readJson(res) };
}

function settingsResult(sent: { status: number; body: unknown } | null): AutoFetch {
	if (sent === null) return { ok: false, message: NETWORK_TEXT };
	if (sent.status < 200 || sent.status > 299) return { ok: false, message: failureText(sent.status) };
	const settings = parseAutoSettings(sent.body);
	return settings === null ? { ok: false, message: UNREADABLE_TEXT } : { ok: true, settings };
}

export async function fetchAutoSettings(): Promise<AutoFetch> {
	return settingsResult(await send(AUTO_URL, { headers: { Accept: "application/json" } }));
}

export async function saveAutoEnabled(enabled: boolean): Promise<AutoFetch> {
	const refusal = callRefusal("PUT", AUTO_URL);
	if (refusal !== null) return { ok: false, message: refusal };
	return settingsResult(
		await send(AUTO_URL, {
			method: "PUT",
			headers: { Accept: "application/json", "Content-Type": "application/json", ...csrfHeaders() },
			body: JSON.stringify({ enabled }),
		}),
	);
}

export async function setHold(id: string, hold: boolean): Promise<HoldFetch> {
	const url = `/api/rules/inbox/${encodeURIComponent(id)}/hold`;
	const refusal = callRefusal("POST", url);
	if (refusal !== null) return { ok: false, message: refusal };
	const sent = await send(url, {
		method: "POST",
		headers: { Accept: "application/json", "Content-Type": "application/json", ...csrfHeaders() },
		body: JSON.stringify({ hold }),
	});
	if (sent === null) return { ok: false, message: NETWORK_TEXT };
	if (sent.status < 200 || sent.status > 299) return { ok: false, message: failureText(sent.status) };
	const body = sent.body;
	if (!isPlain(body) || typeof body["id"] !== "string" || typeof body["hold"] !== "boolean") {
		return { ok: false, message: UNREADABLE_TEXT };
	}
	return { ok: true, id: body["id"], hold: body["hold"] };
}

export async function fetchValue(): Promise<ValueFetch> {
	const sent = await send(VALUE_URL, { headers: { Accept: "application/json" } });
	if (sent === null) return { ok: false, message: NETWORK_TEXT };
	if (sent.status < 200 || sent.status > 299) return { ok: false, message: failureText(sent.status), status: sent.status };
	const value = parseInboxValue(sent.body);
	return value === null ? { ok: false, message: UNREADABLE_TEXT } : { ok: true, value };
}
