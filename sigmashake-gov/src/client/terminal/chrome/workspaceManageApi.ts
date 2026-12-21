import { csrfHeaders } from "../../lib/csrf";
import { decodeApiResponse, fetchApiResult, isJsonMediaType, type ApiResult } from "../apiResult";
import {
  countField,
  type DeleteOptions,
  type DeleteReply,
  type NamedWorkspacePut,
  type RenameSource,
} from "./workspaceManage";
import { after } from "../../lib/timers";

const REQUEST_TIMEOUT_MS = 8_000;

export const CLOSE_REQUEST_TIMEOUT_MS = 60_000;

export function deleteTimeoutMs(options: DeleteOptions): number {
  return options.close === true ? CLOSE_REQUEST_TIMEOUT_MS : REQUEST_TIMEOUT_MS;
}

function url(id: string): string {
  return `/api/terminal/workspaces/${encodeURIComponent(id)}`;
}

function timeoutSignal(ms: number = REQUEST_TIMEOUT_MS): { signal: AbortSignal; cancel: () => void; didTimeout: () => boolean } {
  const controller = new AbortController();
  let timedOut = false;
  const cancel = after(ms, () => {
    timedOut = true;
    controller.abort();
  });
  return { signal: controller.signal, cancel, didTimeout: () => timedOut };
}

interface SourceWire {
  layout?: unknown;
  sessions: Array<{ id: string }>;
}

function isSourceWire(value: unknown): value is SourceWire {
  if (typeof value !== "object" || value === null) return false;
  const sessions = (value as Record<string, unknown>)["sessions"];
  return (
    Array.isArray(sessions) &&
    sessions.every(
      (s) => typeof s === "object" && s !== null && typeof (s as Record<string, unknown>)["id"] === "string",
    )
  );
}

function isObject(value: unknown): value is object {
  return typeof value === "object" && value !== null;
}

export async function fetchRenameSource(id: string): Promise<ApiResult<RenameSource>> {
  const t = timeoutSignal();
  try {
    const result = await fetchApiResult(
      url(id),
      { headers: { ...csrfHeaders() }, signal: t.signal },
      isSourceWire,
      t.didTimeout,
    );
    if (result.kind !== "success") return result;
    const layout = result.data.layout;
    return {
      kind: "success",
      status: result.status,
      data: {
        sessionIds: result.data.sessions.map((s) => s.id),
        ...(layout !== undefined && layout !== null ? { layout } : {}),
      },
    };
  } finally {
    t.cancel();
  }
}

export async function putWorkspaceNamed(id: string, body: NamedWorkspacePut): Promise<boolean> {
  const t = timeoutSignal();
  try {
    const resp = await fetch(url(id), {
      method: "PUT",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify(body),
      signal: t.signal,
    });
    return resp.ok;
  } catch {
    return false;
  } finally {
    t.cancel();
  }
}

async function errorClosed(resp: Response): Promise<number> {
  if (resp.ok || !isJsonMediaType(resp.headers.get("content-type"))) return 0;
  try {
    return countField(await resp.clone().json(), "closed");
  } catch {
    return 0;
  }
}

export async function deleteWorkspaceRequest(id: string, options: DeleteOptions = {}): Promise<DeleteReply> {
  const t = timeoutSignal(deleteTimeoutMs(options));
  try {
    let resp: Response;
    try {
      resp = await fetch(options.close === true ? `${url(id)}?close=1` : url(id), {
        method: "DELETE",
        headers: { ...csrfHeaders() },
        signal: t.signal,
      });
    } catch {
      return { kind: "transport", data: null, status: null, timedOut: t.didTimeout() };
    }
    const closed = await errorClosed(resp);
    const result = await decodeApiResponse(resp, isObject);
    return result.kind === "http" && closed > 0 ? { ...result, closed } : result;
  } finally {
    t.cancel();
  }
}
