import { noteWrite, sharedGetResponse } from "../lib/shared-get";

export type TransportReason =
  | "timeout"
  | "abort"
  | "offline"
  | "unknown";

export type CapLimit = "workspace" | "hub" | "memory";

function isCapLimit(value: unknown): value is CapLimit {
  return value === "workspace" || value === "hub" || value === "memory";
}

function finiteNumber(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

export type ApiResult<T> =
  | { kind: "success"; data: T; status: number }
  | { kind: "transport"; data: null; status: null; reason: TransportReason }
  | {
      kind: "http";
      data: null;
      status: number;
      code?: string;
      hint?: string;
      message?: string;
      limit?: CapLimit;
      live?: number;
      max?: number;
      freeGiB?: number;
      workspaceId?: string;
    }
  | { kind: "protocol"; data: null; status: number };

export function isJsonMediaType(contentType: string | null): boolean {
  if (!contentType) return false;
  const mediaType = contentType.split(";")[0]?.trim().toLowerCase();
  if (!mediaType) return false;
  return mediaType === "application/json" || mediaType.endsWith("+json");
}

function nonEmptyStringField<K extends string>(
  key: K,
  value: unknown,
): { [P in K]?: string } {
  return typeof value === "string" && value.length > 0
    ? ({ [key]: value } as { [P in K]?: string })
    : {};
}

type CapFields = {
  limit?: CapLimit;
  live?: number;
  max?: number;
  freeGiB?: number;
  workspaceId?: string;
};

function capFields(body: Record<string, unknown>): CapFields {
  const fields: CapFields = {};
  const limit = body["limit"];
  if (isCapLimit(limit)) fields.limit = limit;
  const live = finiteNumber(body["live"]);
  if (live !== undefined) fields.live = live;
  const max = finiteNumber(body["max"]);
  if (max !== undefined) fields.max = max;
  const freeGiB = finiteNumber(body["freeGiB"]);
  if (freeGiB !== undefined) fields.freeGiB = freeGiB;
  return { ...fields, ...nonEmptyStringField("workspaceId", body["workspaceId"]) };
}

async function extractErrorFields(
  resp: Response,
): Promise<{ code?: string; hint?: string; message?: string } & CapFields> {
  if (!isJsonMediaType(resp.headers.get("content-type"))) return {};
  try {
    const parsed: unknown = await resp.json();
    if (typeof parsed !== "object" || parsed === null) return {};
    const body = parsed as Record<string, unknown>;
    return {
      ...nonEmptyStringField("code", body["code"]),
      ...nonEmptyStringField("hint", body["hint"]),
      ...nonEmptyStringField("message", body["error"]),
      ...capFields(body),
    };
  } catch {
    return {};
  }
}

export async function decodeApiResponse<T>(
  resp: Response,
  isValid: (value: unknown) => value is T,
): Promise<ApiResult<T>> {
  if (!resp.ok) {
    const fields = await extractErrorFields(resp);
    return { kind: "http", data: null, status: resp.status, ...fields };
  }
  if (!isJsonMediaType(resp.headers.get("content-type"))) {
    return { kind: "protocol", data: null, status: resp.status };
  }
  let parsed: unknown;
  try {
    parsed = await resp.json();
  } catch {
    return { kind: "protocol", data: null, status: resp.status };
  }
  if (!isValid(parsed)) return { kind: "protocol", data: null, status: resp.status };
  return { kind: "success", data: parsed, status: resp.status };
}

function isAbortError(err: unknown): boolean {
  return (
    typeof err === "object" &&
    err !== null &&
    (err as { name?: unknown }).name === "AbortError"
  );
}

function classifyTransportReason(
  err: unknown,
  didTimeout?: () => boolean,
): TransportReason {
  if (didTimeout?.()) return "timeout";
  if (isAbortError(err)) return "abort";
  if (typeof navigator !== "undefined" && navigator.onLine === false) {
    return "offline";
  }
  return "unknown";
}

const SHARED_GET_OPTIONS = new Set(["method", "headers", "signal", "credentials"]);

function isShareableGet(
  input: RequestInfo | URL,
  init: RequestInit,
  share: boolean,
): input is string {
  if (!share) return false;
  if (typeof input !== "string") return false;
  if (init.method !== undefined && init.method.toUpperCase() !== "GET") return false;
  for (const [name, value] of Object.entries(init)) {
    if (value !== undefined && !SHARED_GET_OPTIONS.has(name)) return false;
  }
  return true;
}

export async function fetchApiResult<T>(
  input: RequestInfo | URL,
  init: RequestInit,
  isValid: (value: unknown) => value is T,
  didTimeout?: () => boolean,
  share = false,
): Promise<ApiResult<T>> {
  let resp: Response;
  try {
    resp = isShareableGet(input, init, share)
      ? await sharedGetResponse(
          input,
          "join",
          {
            ...(init.credentials !== undefined ? { credentials: init.credentials } : {}),
            ...(init.headers !== undefined ? { headers: init.headers } : {}),
          },
          init.signal ?? undefined,
        )
      : await fetch(input, init);
  } catch (err) {
    return {
      kind: "transport",
      data: null,
      status: null,
      reason: classifyTransportReason(err, didTimeout),
    };
  }
  noteWrite(init.method ?? (input instanceof Request ? input.method : undefined), resp.ok);
  return decodeApiResponse(resp, isValid);
}
