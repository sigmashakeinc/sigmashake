import { createContext, useEffect, useMemo } from "react";
import { csrfHeaders } from "../lib/csrf";
import { fetchApiResult, type ApiResult } from "./apiResult";
import { claudeErrorMessage } from "./claudeAccountsClient";
import type { PaneApiBackendId } from "./paneApiBackend";
import { paneBackendInfoOf, type PaneBackendInfo } from "./paneBackend";
import { INFERENCE_CHANGED_EVENT, useInference, type InferenceState } from "./useInference";

export const PANE_API_TIMEOUT_MS = 5_000;

export const PANE_API_REFRESH_MS = 300_000;

export const PANE_API_SWITCH_TIMEOUT_MS = 90_000;

export const PANE_API_SWITCHED_NOTE = "Window restarted on the API";

export const PANE_API_TOOLTIP = "Use the API in this window: Anthropic (Claude) or Vertex AI (Gemini).";

export const PANE_API_NOTE = "Applies when this window restarts";

export const PANE_API_OVER_BUDGET_NOTICE =
  "API budget reached: new windows use the subscription.";

export interface PaneApiUsageReply {
  id: string;
  enabled: boolean;
  effective: boolean;
  applies_on_restart: boolean;
  reason: string;
  backend?: string;
  billing?: string;
  agent?: string;
  credential_id?: string;
  credential_label?: string;
  model?: string;
}

export interface PaneApiUsageOpts {
  readonly backend?: PaneApiBackendId | undefined;
  readonly credentialId?: string | undefined;
}

export class PaneApiUsageError extends Error {
  readonly code: string | undefined;

  constructor(message: string, code?: string) {
    super(message);
    this.name = "PaneApiUsageError";
    this.code = code;
  }
}

function isReply(value: unknown): value is PaneApiUsageReply {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["id"] === "string" &&
    typeof v["enabled"] === "boolean" &&
    typeof v["effective"] === "boolean" &&
    typeof v["applies_on_restart"] === "boolean" &&
    typeof v["reason"] === "string"
  );
}

function putBody(enabled: boolean, opts: PaneApiUsageOpts): string {
  if (!enabled) return JSON.stringify({ enabled });
  return JSON.stringify({
    enabled,
    ...(opts.backend === undefined ? {} : { backend: opts.backend }),
    ...(opts.credentialId === undefined || opts.credentialId === "" ? {} : { credential_id: opts.credentialId }),
  });
}

function putInit(enabled: boolean, opts: PaneApiUsageOpts): RequestInit {
  return {
    method: "PUT",
    headers: { "Content-Type": "application/json", ...csrfHeaders() },
    body: putBody(enabled, opts),
    signal: AbortSignal.timeout(enabled ? PANE_API_SWITCH_TIMEOUT_MS : PANE_API_TIMEOUT_MS),
  };
}

const SETTINGS_POINTER = "Terminal settings > Inference";

const ERROR_TEXT: ReadonlyMap<string, string> = new Map([
  ["global_off", `API use is turned off in ${SETTINGS_POINTER}.`],
  ["busy", "This window is busy switching. Try again in a moment."],
  ["not_claude", "Only a Claude window can restart as Gemini."],
  ["no_vertex", `No Vertex AI credential is ready for Gemini. Add one in ${SETTINGS_POINTER} and turn it on.`],
  ["vertex_not_ready", `The Vertex AI credential is not ready for Gemini. Check it in ${SETTINGS_POINTER}.`],
  ["gemini_missing", "The gemini command is not installed on this computer."],
  ["cancelled", "The switch was cancelled because API use was turned off."],
  ["respawn_failed", "The window could not start Gemini. It was restored as Claude."],
  [
    "credential_changed",
    "The credential to use changed while the confirm was open. Nothing was changed. Check the credential the confirm names now and confirm again.",
  ],
]);

function failureMessage(result: Exclude<ApiResult<PaneApiUsageReply>, { kind: "success" }>): string {
  if (result.kind === "http" && result.message !== undefined && result.message !== "") {
    return result.message;
  }
  if (result.kind === "http" && result.code !== undefined) {
    const text = ERROR_TEXT.get(result.code);
    if (text !== undefined) return text;
  }
  return claudeErrorMessage(result);
}

export async function setPaneApiUsage(
  sessionId: string,
  enabled: boolean,
  opts: PaneApiUsageOpts = {},
): Promise<PaneApiUsageReply> {
  const url = `/api/terminal/sessions/${encodeURIComponent(sessionId)}/api-usage`;
  const result = await fetchApiResult(url, putInit(enabled, opts), isReply);
  if (result.kind === "success") return result.data;
  throw new PaneApiUsageError(failureMessage(result), result.kind === "http" ? result.code : undefined);
}

const REASON_TEXT: Readonly<Record<string, string>> = {
  provider_not_hybrid: "The inference provider is not set to hybrid.",
  global_off: "API use is turned off in inference settings.",
  no_api_key: "No usable paid credential.",
  all_refused: "Every paid credential is refused or over budget.",
  budget: "The monthly API budget is reached.",
  no_backend: "No paid API backend is ready.",
  budget_blocked: "The monthly API budget is reached.",
  busy: "The window is busy switching.",
  config_changed: "The Claude account config changed. Nothing was written.",
  config_unreadable: "The Claude account config cannot be read.",
  key_declined: "Claude Code declined this API key. Use Continue on API to approve it.",
  credential_changed: "The credential to use changed. Nothing was changed. Try again.",
};

const VERTEX_NOTE_TEXT: ReadonlyMap<string, string> = new Map([
  ["vertex_started", "Window restarted as Gemini on Vertex AI"],
  ["vertex_already", "This window already runs Gemini on Vertex AI"],
  [
    "gemini_on_vertex",
    "API usage is off for this window, but Gemini runs only on Vertex AI. Close this window to stop Vertex AI use.",
  ],
]);

export function paneApiNoteText(
  reply: Pick<PaneApiUsageReply, "effective" | "reason"> & { applies_on_restart?: boolean },
): string {
  const vertexNote = VERTEX_NOTE_TEXT.get(reply.reason);
  if (vertexNote !== undefined) return vertexNote;
  if (reply.applies_on_restart === false) return PANE_API_SWITCHED_NOTE;
  if (reply.effective) return PANE_API_NOTE;
  const reason = REASON_TEXT[reply.reason] ?? "It is not in effect right now.";
  return `${PANE_API_NOTE}. ${reason}`;
}

export function paneApiSwitchVisible(inference: Pick<InferenceState, "provider"> | null): boolean {
  return inference !== null && inference.provider === "hybrid";
}

export function paneApiOverBudgetNotice(
  inference: Pick<InferenceState, "provider" | "overBudget"> | null,
  paneOn: boolean,
): string | null {
  if (inference === null || inference.provider !== "hybrid") return null;
  return inference.overBudget && paneOn ? PANE_API_OVER_BUDGET_NOTICE : null;
}

export function paneApiStatus(input: {
  pending: boolean;
  failure: string | null;
  budgetNotice: string | null;
}): { mark: string; full: string } | null {
  if (input.pending) return { mark: "Saving", full: "Saving." };
  if (input.failure !== null) return { mark: "Error", full: input.failure };
  if (input.budgetNotice !== null) return { mark: "Budget", full: input.budgetNotice };
  return null;
}

export function paneApiTitle(input: {
  on: boolean;
  note: string | null;
  failure: string | null;
  budgetNotice: string | null;
}): string {
  const parts = [
    `API usage — ${input.on ? "on" : "off"}. ${PANE_API_TOOLTIP}`,
    input.note,
    input.failure,
    input.budgetNotice,
  ];
  return parts.filter((part): part is string => part !== null).join(" ");
}

export interface PaneApiViewInput {
  api: PaneApiState | null;
  id: string;
  visible: boolean;
  override: boolean | null;
  note: string | null;
  failure: string | null;
  pending: boolean;
}

export interface PaneApiView {
  on: boolean;
  title: string;
  status: { mark: string; full: string } | null;
}

export function paneApiRowOn(api: PaneApiState | null, id: string): boolean {
  return id === "" ? false : (api?.apiUsageOf(id) ?? false);
}

export function paneApiView(input: PaneApiViewInput): PaneApiView | null {
  const inference = input.api?.inference ?? null;
  if (!input.visible || input.id === "" || !paneApiSwitchVisible(inference)) return null;
  const on = input.override ?? paneApiRowOn(input.api, input.id);
  const budgetNotice = paneApiOverBudgetNotice(inference, on);
  const { note, failure, pending } = input;
  return {
    on,
    title: paneApiTitle({ on, note, failure, budgetNotice }),
    status: paneApiStatus({ pending, failure, budgetNotice }),
  };
}

export interface PaneApiState {
  readonly inference: InferenceState | null;
  readonly apiUsageOf: (sessionId: string) => boolean;
  readonly backendOf?: ((sessionId: string) => PaneBackendInfo | null) | undefined;
  readonly limitedOf?: ((sessionId: string) => boolean) | undefined;
  readonly agentOf?: ((sessionId: string) => string | undefined) | undefined;
  readonly refreshSessions?: (() => void) | undefined;
}

export interface PaneApiRow {
  readonly id: string;
  readonly agent?: string | undefined;
  readonly apiUsage?: boolean | undefined;
  readonly inferenceBackend?: string | undefined;
  readonly inferenceModel?: string | undefined;
  readonly inferenceBilling?: string | undefined;
  readonly inferenceCredential?: string | undefined;
  readonly quotaKind?: string | undefined;
  readonly claudeFailover?: { readonly allExhausted?: boolean | undefined } | undefined;
}

export function paneLimitedRow(row: PaneApiRow): boolean {
  if (paneBackendInfoOf(row) === null || row.inferenceBilling === "proven") return false;
  return (row.quotaKind !== undefined && row.quotaKind !== "") || row.claudeFailover?.allExhausted === true;
}

export const PaneApiContext = createContext<PaneApiState | null>(null);

export function usePaneApiModel(rows: readonly PaneApiRow[]): PaneApiState {
  const { data } = useInference();
  return usePaneApiModelWith(rows, data);
}

export function usePaneApiModelWith(
  rows: readonly PaneApiRow[],
  data: InferenceState | null,
  refreshSessions?: () => void,
): PaneApiState {
  const provider = data?.provider ?? null;
  useEffect(() => {
    if (provider !== "hybrid" || typeof window === "undefined") return;
    const id = setInterval(() => {
      window.dispatchEvent(new Event(INFERENCE_CHANGED_EVENT));
    }, PANE_API_REFRESH_MS);
    return () => clearInterval(id);
  }, [provider]);
  const apiUsageOf = useMemo(() => {
    const on = new Set(rows.filter((row) => row.apiUsage === true).map((row) => row.id));
    return (sessionId: string): boolean => on.has(sessionId);
  }, [rows]);
  const backendOf = useMemo(() => {
    const byId = new Map<string, PaneBackendInfo>();
    for (const row of rows) {
      const info = paneBackendInfoOf(row);
      if (info !== null) byId.set(row.id, info);
    }
    return (sessionId: string): PaneBackendInfo | null => byId.get(sessionId) ?? null;
  }, [rows]);
  const limitedOf = useMemo(() => {
    const limited = new Set(rows.filter(paneLimitedRow).map((row) => row.id));
    return (sessionId: string): boolean => limited.has(sessionId);
  }, [rows]);
  const agentOf = useMemo(() => {
    const byId = new Map<string, string>();
    for (const row of rows) {
      if (row.agent !== undefined && row.agent !== "") byId.set(row.id, row.agent);
    }
    return (sessionId: string): string | undefined => byId.get(sessionId);
  }, [rows]);
  return useMemo(
    () => ({
      inference: data,
      apiUsageOf,
      backendOf,
      limitedOf,
      agentOf,
      ...(refreshSessions === undefined ? {} : { refreshSessions }),
    }),
    [data, apiUsageOf, backendOf, limitedOf, agentOf, refreshSessions],
  );
}
