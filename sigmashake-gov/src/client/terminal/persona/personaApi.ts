import { csrfHeaders } from "../../lib/csrf";
import { fetchApiResult, type ApiResult } from "../apiResult";
import { DECLINE_REASON } from "../emergency";
import { isRecord } from "../hostStatus/parseUtil";
import {
  parseAttention,
  parseBrain,
  type AttentionView,
  type BrainView,
  type PersonaApprove,
} from "./personaModel";

export const ATTENTION_URL = "/api/terminal/attention";
export const BRAIN_STATUS_URL = "/api/terminal/brain/status";
export const BRAIN_OBJECTIVE_URL = "/api/terminal/brain/objective";

export type BrainAction = "pause" | "resume" | "tick";
export type Decision = "allow" | "block";

function sessionUrl(id: string, tail: string): string {
  return `/api/terminal/sessions/${encodeURIComponent(id)}/${tail}`;
}

function isAnyJson(_value: unknown): _value is unknown {
  return true;
}

async function request<T>(
  url: string,
  init: RequestInit,
  parse: (raw: unknown) => T | null,
): Promise<ApiResult<T>> {
  const result = await fetchApiResult<unknown>(url, init, isAnyJson);
  if (result.kind !== "success") return result;
  const parsed = parse(result.data);
  if (parsed === null) return { kind: "protocol", data: null, status: result.status };
  return { kind: "success", data: parsed, status: result.status };
}

function getInit(signal: AbortSignal): RequestInit {
  return { headers: { ...csrfHeaders() }, signal };
}

function postInit(body: unknown, signal: AbortSignal): RequestInit {
  return {
    method: "POST",
    headers: { "Content-Type": "application/json", ...csrfHeaders() },
    body: JSON.stringify(body),
    signal,
  };
}

function putInit(body: unknown, signal: AbortSignal): RequestInit {
  return { ...postInit(body, signal), method: "PUT" };
}

function asRecord(raw: unknown): Record<string, unknown> | null {
  return isRecord(raw) ? raw : null;
}

export function getRaw(url: string, signal: AbortSignal): Promise<ApiResult<unknown>> {
  return fetchApiResult<unknown>(url, getInit(signal), isAnyJson);
}

export function fetchAttention(signal: AbortSignal): Promise<ApiResult<AttentionView>> {
  return request(ATTENTION_URL, getInit(signal), parseAttention);
}

export function fetchBrain(signal: AbortSignal): Promise<ApiResult<BrainView>> {
  return request(BRAIN_STATUS_URL, getInit(signal), parseBrain);
}

export interface BrainStatusView extends BrainView {
  objectiveSet: boolean;
}

export function parseBrainStatus(raw: unknown): BrainStatusView | null {
  const base = parseBrain(raw);
  if (base === null) return null;
  return { ...base, objectiveSet: isRecord(raw) && raw["objectiveSet"] === true };
}

export function fetchBrainStatus(signal: AbortSignal): Promise<ApiResult<BrainStatusView>> {
  return request(BRAIN_STATUS_URL, getInit(signal), parseBrainStatus);
}

export interface BrainObjective {
  objective: string | null;
  updatedAt: string | null;
}

function isStringOrNull(v: unknown): v is string | null {
  return v === null || typeof v === "string";
}

export function parseBrainObjective(raw: unknown): BrainObjective | null {
  if (!isRecord(raw)) return null;
  const objective = raw["objective"];
  const updatedAt = raw["updatedAt"];
  if (!isStringOrNull(objective) || !isStringOrNull(updatedAt)) return null;
  return { objective, updatedAt };
}

export function getBrainObjective(signal: AbortSignal): Promise<ApiResult<BrainObjective>> {
  return request(BRAIN_OBJECTIVE_URL, getInit(signal), parseBrainObjective);
}

export function setBrainObjective(text: string, signal: AbortSignal): Promise<ApiResult<BrainObjective>> {
  return request(BRAIN_OBJECTIVE_URL, putInit({ objective: text }, signal), parseBrainObjective);
}

export const OBJECTIVE_MAX_BYTES = 2048;

export function objectiveByteLength(text: string): number {
  return new TextEncoder().encode(text).length;
}

export function objectiveFailureText(r: ApiResult<unknown>): string {
  if (r.kind === "http") {
    if (r.message === "brain_bad_response") {
      return "Brain sent a reply this page cannot use. The objective was not saved.";
    }
    if (r.message === "brain_unreachable" || r.status === 502) {
      return "Brain is not reachable. The objective was not saved.";
    }
    if (r.status === 413) return `That objective is too long. The limit is ${OBJECTIVE_MAX_BYTES} bytes.`;
    if (r.status === 400) {
      return r.message === undefined ? "The objective was refused." : `The objective was refused: ${r.message}`;
    }
  }
  return failureText(r, "Saving the objective");
}

export function decideAsk(
  sessionId: string,
  attentionKey: string,
  decision: Decision,
  signal: AbortSignal,
): Promise<ApiResult<Record<string, unknown>>> {
  return request(sessionUrl(sessionId, "attention/decide"), postInit({ attentionKey, decision }, signal), asRecord);
}

export function answerHeldDialog(
  sessionId: string,
  approve: PersonaApprove,
  decision: Decision,
  signal: AbortSignal,
): Promise<ApiResult<Record<string, unknown>>> {
  const base = { stateKey: approve.stateKey, dialogId: approve.dialogId };
  const body =
    decision === "allow"
      ? { ...base, action: "choose", option: approve.option }
      : { ...base, action: "decline", reason: DECLINE_REASON };
  return request(sessionUrl(sessionId, "accept/answer"), postInit(body, signal), asRecord);
}

export interface AskReply {
  reply: string;
}

function parseAskReply(raw: unknown): AskReply | null {
  if (!isRecord(raw)) return null;
  return { reply: typeof raw["reply"] === "string" ? raw["reply"] : "" };
}

export function askSession(sessionId: string, text: string, signal: AbortSignal): Promise<ApiResult<AskReply>> {
  return request(sessionUrl(sessionId, "ask"), postInit({ text }, signal), parseAskReply);
}

export interface BrainControlReply {
  ok: boolean;
  status: string;
}

function statusText(v: unknown): string {
  if (typeof v === "string") return v;
  return typeof v === "number" && Number.isFinite(v) ? String(v) : "";
}

export function parseBrainControl(raw: unknown): BrainControlReply | null {
  if (!isRecord(raw) || typeof raw["ok"] !== "boolean") return null;
  return { ok: raw["ok"], status: statusText(raw["status"]) };
}

export function brainControl(action: BrainAction, signal: AbortSignal): Promise<ApiResult<BrainControlReply>> {
  return request(`/api/terminal/brain/${action}`, postInit({}, signal), parseBrainControl);
}

export function failureText(r: ApiResult<unknown>, what: string): string {
  switch (r.kind) {
    case "transport":
      return r.reason === "abort" ? `${what} stopped.` : `${what} failed: could not reach the daemon.`;
    case "protocol":
      return `${what} failed: the daemon sent a reply that this page cannot read.`;
    case "http":
      return `${what} failed (${r.status}${r.code === undefined ? "" : `, ${r.code}`}).`;
    default:
      return `${what} worked.`;
  }
}

export function askFailureText(r: ApiResult<unknown>): string {
  if (r.kind === "http") {
    if (r.status === 422) return "That session has no Claude running. Nothing was sent.";
    if (r.status === 409 && r.code === "SSG-TERM-0015") {
      return "The input box of that session is not empty. Clear it, then ask again.";
    }
    if (r.status === 409) return "That session is busy with another ask. Try again soon.";
    if (r.status === 400) return "That text cannot be sent. It is empty or starts with ! / # & or @.";
  }
  return failureText(r, "The ask");
}
