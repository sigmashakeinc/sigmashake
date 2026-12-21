import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { csrfHeaders } from "../lib/csrf";
import { previewRowsVersion, subscribePreviewRows } from "./previewSessions";

export const PREVIEWS_URL = "/api/terminal/previews";

export const PREVIEW_RESTART_URL = "/api/terminal/previews/restart";

export type PreviewState = "starting" | "running" | "exited" | "none";

export interface ProjectPreview {
  key: string;
  project: string;
  kind?: "geng";
  script: "live" | "dev" | null;
  sessionId: string | null;
  state: PreviewState;
  url: string | null;
  exitCode: number | null;
  reason?: string;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function stateOf(value: unknown): PreviewState | null {
  return value === "starting" || value === "running" || value === "exited" || value === "none" ? value : null;
}

function textOrNull(value: unknown): string | null {
  return typeof value === "string" && value !== "" ? value : null;
}

function scriptOf(value: unknown): "live" | "dev" | null {
  return value === "live" || value === "dev" ? value : null;
}

function kindOf(value: unknown): "geng" | null {
  return value === "geng" ? value : null;
}

function exitCodeOf(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function parsePreview(raw: unknown): ProjectPreview | null {
  if (!isRecord(raw)) return null;
  const key = textOrNull(raw["key"]);
  const state = stateOf(raw["state"]);
  if (key === null || state === null) return null;
  const reason = textOrNull(raw["reason"]);
  return {
    key,
    project: textOrNull(raw["project"]) ?? key,
    ...(kindOf(raw["kind"]) === null ? {} : { kind: "geng" as const }),
    script: scriptOf(raw["script"]),
    sessionId: textOrNull(raw["sessionId"]),
    state,
    url: textOrNull(raw["url"]),
    exitCode: exitCodeOf(raw["exitCode"]),
    ...(reason === null ? {} : { reason }),
  };
}

export function parsePreviews(body: unknown): ProjectPreview[] | null {
  if (!isRecord(body) || !Array.isArray(body["previews"])) return null;
  const out: ProjectPreview[] = [];
  for (const item of body["previews"]) {
    const preview = parsePreview(item);
    if (preview !== null) out.push(preview);
  }
  return out;
}

export function parsePreviewsHeld(body: unknown): boolean {
  return isRecord(body) && body["held"] === true;
}

export function previewForKey(previews: readonly ProjectPreview[], key: string): ProjectPreview | null {
  return previews.find((preview) => preview.key === key) ?? null;
}

export interface PreviewList {
  previews: ProjectPreview[];
  held: boolean;
}

export async function fetchPreviewList(signal?: AbortSignal): Promise<PreviewList | null> {
  try {
    const resp = await fetch(PREVIEWS_URL, { headers: { ...csrfHeaders() }, signal: signal ?? null });
    if (!resp.ok) return null;
    const body: unknown = await resp.json();
    const previews = parsePreviews(body);
    return previews === null ? null : { previews, held: parsePreviewsHeld(body) };
  } catch {
    return null;
  }
}

export async function fetchPreviews(signal?: AbortSignal): Promise<ProjectPreview[] | null> {
  return (await fetchPreviewList(signal))?.previews ?? null;
}

export interface RestartResult {
  ok: boolean;
  status: number;
}

export async function restartPreview(key: string): Promise<RestartResult> {
  try {
    const resp = await fetch(PREVIEW_RESTART_URL, {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({ key }),
    });
    return { ok: resp.ok, status: resp.status };
  } catch {
    return { ok: false, status: 0 };
  }
}

export function restartFailureText(status: number): string {
  if (status === 404) return "No preview for this project.";
  if (status === 409) return "The preview is already starting or running.";
  if (status === 0) return "The preview did not restart. The server did not answer.";
  return "The preview did not restart.";
}

export interface PreviewsModel {
  previews: ProjectPreview[] | null;
  held: boolean;
  failed: boolean;
  refresh: () => void;
}

export function usePreviews(active: boolean): PreviewsModel {
  const rows = useSyncExternalStore(subscribePreviewRows, previewRowsVersion, previewRowsVersion);
  const [manual, setManual] = useState(0);
  const [previews, setPreviews] = useState<ProjectPreview[] | null>(null);
  const [held, setHeld] = useState(false);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!active) return undefined;
    const controller = new AbortController();
    void fetchPreviewList(controller.signal).then((next) => {
      if (controller.signal.aborted) return;
      setFailed(next === null);
      if (next === null) return;
      setPreviews(next.previews);
      setHeld(next.held);
    });
    return () => controller.abort();
  }, [active, rows, manual]);
  const refresh = useCallback(() => setManual((n) => n + 1), []);
  return { previews, held, failed, refresh };
}
