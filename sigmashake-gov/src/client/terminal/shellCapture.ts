import { after } from "../lib/timers";
import { csrfHeaders } from "../lib/csrf";
import {
  isAttachablePath,
  MAX_ATTACH_PATH_CHARS,
  MAX_DROP_BYTES,
  MSG_BAD_SAVED_PATH,
  uploadDrop,
  type UploadResult,
} from "./terminalDrop";

export { isAttachablePath, MAX_ATTACH_PATH_CHARS };

export const CAPTURE_FRAME_TIMEOUT_MS = 5000;

export const MSG_NO_LIVE_SESSION = "No live terminal session to receive the file";
export const MSG_FOCUS_UNKNOWN =
  "Click the terminal pane that should get the file, then try again";

const SESSION_ID_PATTERN = /^[A-Za-z0-9_-]{1,64}$/;

export function focusedSessionMessage(id: string | undefined): {
  source: "ssg-terminal";
  type: "focused-session";
  id: string;
} | null {
  if (id === undefined || !SESSION_ID_PATTERN.test(id)) return null;
  return { source: "ssg-terminal", type: "focused-session", id };
}
export const MSG_TERMINAL_NOT_READY = "Terminal is not ready yet; try again in a moment";
export const MSG_CAPTURE_CANCELLED = "Capture cancelled";

export function isDisplayCaptureSupported(
  nav: Pick<Navigator, "mediaDevices"> | undefined = typeof navigator === "undefined"
    ? undefined
    : navigator,
): boolean {
  return typeof nav?.mediaDevices?.getDisplayMedia === "function";
}

function waitForFrame(video: HTMLVideoElement): Promise<void> {
  return new Promise((resolve, reject) => {
    const cancelTimer = after(
      CAPTURE_FRAME_TIMEOUT_MS,
      () => reject(new Error("Capture timed out waiting for a video frame")),
    );
    const done = () => {
      cancelTimer();
      resolve();
    };
    if (typeof video.requestVideoFrameCallback === "function") {
      video.requestVideoFrameCallback(done);
    } else {
      requestAnimationFrame(done);
    }
  });
}

export async function captureDisplayFrame(): Promise<File> {
  const stream = await navigator.mediaDevices.getDisplayMedia({
    video: true,
    audio: false,
  });
  const video = document.createElement("video");
  try {
    video.muted = true;
    video.srcObject = stream;
    await video.play();
    await waitForFrame(video);
    const width = video.videoWidth;
    const height = video.videoHeight;
    if (width === 0 || height === 0) {
      throw new Error("Capture produced an empty frame");
    }
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext("2d");
    if (ctx === null) throw new Error("Canvas is not available");
    ctx.drawImage(video, 0, 0, width, height);
    const blob = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, "image/png"),
    );
    if (blob === null) throw new Error("Could not encode the capture as PNG");
    return new File([blob], "capture.png", { type: "image/png" });
  } finally {
    for (const track of stream.getTracks()) track.stop();
    video.srcObject = null;
  }
}

export function isCaptureCancelled(err: unknown): boolean {
  return (
    typeof err === "object" &&
    err !== null &&
    (err as { name?: unknown }).name === "NotAllowedError"
  );
}

export function checkAttachFile(file: { type: string; size: number }): string | null {
  if (file.size === 0) return "Empty file";
  if (file.size > MAX_DROP_BYTES) return "File is larger than 20 MB";
  return null;
}

export function liveSessionIds(body: unknown): string[] {
  const ids: string[] = [];
  if (!Array.isArray(body)) return ids;
  for (const entry of body) {
    if (typeof entry !== "object" || entry === null) continue;
    const rec = entry as Record<string, unknown>;
    if (typeof rec["id"] === "string" && rec["id"] !== "" && rec["dormant"] !== true) {
      ids.push(rec["id"]);
    }
  }
  return ids;
}

export function pickLiveSessionId(body: unknown): string | null {
  return liveSessionIds(body)[0] ?? null;
}

export function attachPathMessage(path: string): {
  source: "ssg-shell";
  type: "attach-path";
  path: string;
} {
  return { source: "ssg-shell", type: "attach-path", path };
}

export function focusSessionMessage(id: string): {
  source: "ssg-shell";
  type: "focus-session";
  id: string;
} | null {
  if (!SESSION_ID_PATTERN.test(id)) return null;
  return { source: "ssg-shell", type: "focus-session", id };
}

export function focusHoldMessage(held: boolean): {
  source: "ssg-shell";
  type: "focus-hold";
  held: boolean;
} {
  return { source: "ssg-shell", type: "focus-hold", held };
}

export type ShellUploadResult = UploadResult;

type SessionPick = { ok: true; sessionId: string } | { ok: false; message: string };

async function resolveUploadSession(
  fetchImpl: typeof fetch,
  focusedSessionId: string | null,
): Promise<SessionPick> {
  if (focusedSessionId !== null && SESSION_ID_PATTERN.test(focusedSessionId)) {
    return { ok: true, sessionId: focusedSessionId };
  }
  try {
    const res = await fetchImpl("/api/terminal/sessions", {
      headers: { ...csrfHeaders() },
    });
    if (!res.ok) {
      return { ok: false, message: `Could not list terminal sessions (HTTP ${res.status})` };
    }
    const live = liveSessionIds(await res.json());
    if (live.length > 1) return { ok: false, message: MSG_FOCUS_UNKNOWN };
    const only = live[0];
    return only === undefined
      ? { ok: false, message: MSG_NO_LIVE_SESSION }
      : { ok: true, sessionId: only };
  } catch (err) {
    const detail = err instanceof Error && err.message ? `: ${err.message}` : "";
    return { ok: false, message: `Could not list terminal sessions${detail}` };
  }
}

export async function uploadShellFile(
  file: File,
  fetchImpl: typeof fetch = fetch,
  focusedSessionId: string | null = null,
): Promise<ShellUploadResult> {
  const session = await resolveUploadSession(fetchImpl, focusedSessionId);
  if (!session.ok) return session;
  const uploaded = await uploadDrop(session.sessionId, file, fetchImpl);
  if (!uploaded.ok) return uploaded;
  if (!isAttachablePath(uploaded.paste ?? uploaded.path)) {
    return { ok: false, message: MSG_BAD_SAVED_PATH };
  }
  return uploaded;
}

export interface RuleSyncOutcome {
  ok: boolean;
  message: string;
}

function numberField(rec: Record<string, unknown>, key: string): number {
  const value = rec[key];
  return typeof value === "number" ? value : 0;
}

function syncedMessage(rec: Record<string, unknown>): string {
  const synced = numberField(rec, "synced");
  const pruned = numberField(rec, "pruned_count");
  const skipped = numberField(rec, "skipped");
  let message = `Synced ${synced} rule${synced === 1 ? "" : "s"}`;
  if (pruned > 0) message += `, pruned ${pruned}`;
  if (skipped > 0) message += `, skipped ${skipped} invalid`;
  return message;
}

export function describeRuleSync(httpOk: boolean, status: number, body: unknown): RuleSyncOutcome {
  const rec =
    typeof body === "object" && body !== null ? (body as Record<string, unknown>) : {};
  if (httpOk && rec["ok"] === true) {
    return { ok: true, message: syncedMessage(rec) };
  }
  const error = typeof rec["error"] === "string" && rec["error"] !== "" ? rec["error"] : null;
  return { ok: false, message: `Rule sync failed: ${error ?? `HTTP ${status}`}` };
}

export async function syncRulesToDb(fetchImpl: typeof fetch = fetch): Promise<RuleSyncOutcome> {
  try {
    const res = await fetchImpl("/api/rules/sync-to-db", {
      method: "POST",
      headers: csrfHeaders(),
    });
    let body: unknown = null;
    try {
      body = await res.json();
    } catch {
      body = null;
    }
    return describeRuleSync(res.ok, res.status, body);
  } catch (err) {
    return {
      ok: false,
      message: `Rule sync failed: ${err instanceof Error ? err.message : String(err)}`,
    };
  }
}
