import { csrfHeaders } from "../lib/csrf";
import { fetchApiResult, type ApiResult } from "./apiResult";
import { claudeErrorMessage } from "./claudeAccountsClient";
import { parsePaneBilling, type PaneBilling } from "./paneBackend";
import type { InferenceCredential, InferenceState } from "./useInference";

export const CONTINUE_ON_API_TIMEOUT_MS = 90_000;

export type ContinueOnApiBackend = "anthropic";

export interface ContinueOnApiTarget {
  readonly backend: ContinueOnApiBackend;
  readonly keyLast4: string;
  readonly credentialLabel?: string | undefined;
  readonly credentialId?: string | undefined;
}

export interface ContinueOnApiOffer extends ContinueOnApiTarget {
  readonly accountLabel: string;
}

export interface ContinueOnApiReply {
  backend: ContinueOnApiBackend;
  approvedDeclinedKey: boolean;
  billing: PaneBilling;
  reason: string;
}

export class ContinueOnApiError extends Error {
  readonly code: string | undefined;

  constructor(message: string, code?: string) {
    super(message);
    this.name = "ContinueOnApiError";
    this.code = code;
  }
}

type OfferInference = Pick<
  InferenceState,
  "provider" | "apiUsageEnabled" | "apiKeySet" | "apiKeyLast4" | "credentials"
>;

function usableCredential(list: readonly InferenceCredential[]): InferenceCredential | undefined {
  return list.find(
    (c) => c.kind === "anthropic" && c.enabled && c.health.state === "ok" && !c.budgetBlocks && !c.unsupportedAuth,
  );
}

function credentialTarget(c: InferenceCredential): ContinueOnApiTarget {
  return { backend: "anthropic", keyLast4: c.apiKeyLast4, credentialLabel: c.label, credentialId: c.id };
}

export function continueOnApiTarget(inference: OfferInference | null): ContinueOnApiTarget | null {
  if (inference === null) return null;
  if (inference.provider !== "hybrid" && inference.provider !== "api_key") return null;
  if (!inference.apiUsageEnabled) return null;
  if (inference.credentials !== undefined) {
    const pick = usableCredential(inference.credentials);
    return pick === undefined ? null : credentialTarget(pick);
  }
  return inference.apiKeySet ? { backend: "anthropic", keyLast4: inference.apiKeyLast4 } : null;
}

export function continueOnApiLabel(_backend: ContinueOnApiBackend): string {
  return "Continue on API (Anthropic)";
}

export function continueOnApiConfirmText(offer: ContinueOnApiOffer): string {
  const account = offer.accountLabel === "" ? "this Claude account" : `Claude account ${offer.accountLabel}`;
  const named = offer.credentialLabel !== undefined && offer.credentialLabel !== "";
  const ending = offer.keyLast4 === "" ? "" : ` (API key ending ${offer.keyLast4})`;
  const key = named
    ? `the credential "${offer.credentialLabel}"${ending}`
    : offer.keyLast4 === ""
      ? "your API key"
      : `the API key ending ${offer.keyLast4}`;
  return `Restart this window on the Anthropic API with ${key} and continue the conversation. If ${account} declined that key, it will be approved for that account. Usage is billed to the key.`;
}

const ERROR_TEXT: Readonly<Record<string, string>> = {
  no_backend: "No paid API backend is ready. Check Terminal settings > Inference.",
  budget_blocked: "The monthly API budget is reached.",
  busy: "This window is busy switching. Try again in a moment.",
  not_claude: "Only a Claude window can continue on the API.",
  config_changed: "The Claude account config changed while the key answer was prepared. Nothing was written. Try again.",
  config_unreadable: "The Claude account config cannot be read, so the key answer was not changed.",
  credential_changed:
    "The credential to use changed while the confirm was open. Nothing was written. Check the credential the confirm names now and confirm again.",
};

export function isCredentialChanged(err: unknown): boolean {
  return err instanceof ContinueOnApiError && err.code === "credential_changed";
}

export function continueOnApiErrorText(code: string | undefined, fallback: string): string {
  return (code !== undefined ? ERROR_TEXT[code] : undefined) ?? fallback;
}

function isReply(value: unknown): value is ContinueOnApiReply {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    v["backend"] === "anthropic" &&
    typeof v["approvedDeclinedKey"] === "boolean" &&
    parsePaneBilling(v["billing"]) !== undefined &&
    typeof v["reason"] === "string"
  );
}

function failure(result: Exclude<ApiResult<ContinueOnApiReply>, { kind: "success" }>): ContinueOnApiError {
  if (result.kind === "http") {
    const fallback = result.message !== undefined && result.message !== "" ? result.message : claudeErrorMessage(result);
    return new ContinueOnApiError(continueOnApiErrorText(result.code, fallback), result.code);
  }
  return new ContinueOnApiError(claudeErrorMessage(result));
}

export async function continueOnApi(sessionId: string, credentialId?: string): Promise<ContinueOnApiReply> {
  const url = `/api/terminal/sessions/${encodeURIComponent(sessionId)}/continue-on-api`;
  const init: RequestInit = {
    method: "POST",
    headers: { "Content-Type": "application/json", ...csrfHeaders() },
    signal: AbortSignal.timeout(CONTINUE_ON_API_TIMEOUT_MS),
    ...(credentialId === undefined || credentialId === ""
      ? {}
      : { body: JSON.stringify({ credential_id: credentialId }) }),
  };
  const result = await fetchApiResult(url, init, isReply);
  if (result.kind === "success") return result.data;
  throw failure(result);
}
