import {after} from "../lib/timers";
import {csrfHeaders} from "../lib/csrf";
import {noteWrite, sharedGetResponse} from "../lib/shared-get";

export type TerminalPrefKey =
  | "wizard_done"
  | "wizard_dismissed"
  | "tour_done"
  | "tour_dismiss_reason"
  | "checklist_dismissed"
  | "task_create_done"
  | "task_type_done"
  | "task_help_done"
  | "task_metrics_done"
  | "legacy_wizard_migrated"
  | "bar_layout"
  | "completion_sound";

export type TerminalPrefs = Partial<Record<TerminalPrefKey, unknown>> &
  Record<string, unknown>;

export interface TerminalPrefsDocument {
  rev: number;
  prefs: Record<string, unknown>;
}

const PREFS_CACHE_KEY = "ghostmux_terminal_prefs_cache_v1";
const PREFS_TIMEOUT_MS = 4_000;

function isPrefsDocument(value: unknown): value is TerminalPrefsDocument {
  if (typeof value !== "object" || value === null) return false;
  const doc = value as Record<string, unknown>;
  return (
    typeof doc["rev"] === "number" &&
    Number.isFinite(doc["rev"]) &&
    typeof doc["prefs"] === "object" &&
    doc["prefs"] !== null &&
    !Array.isArray(doc["prefs"])
  );
}

function cachePrefs(doc: TerminalPrefsDocument): void {
  try {
    if (typeof localStorage !== "undefined") {
      localStorage.setItem(PREFS_CACHE_KEY, JSON.stringify(doc));
    }
  } catch {
  }
}

async function requestPrefs(
  init?: RequestInit,
): Promise<TerminalPrefsDocument | null> {
  const controller = new AbortController();
  const cancelTimeout = after(PREFS_TIMEOUT_MS, () => controller.abort());
  try {
    const response = init === undefined
      ? await sharedGetResponse(
        "/api/terminal/prefs",
        "join",
        {headers: {"Accept": "application/json", ...csrfHeaders()}},
        controller.signal,
      )
      : await fetch("/api/terminal/prefs", {
        ...init,
        headers: {
          "Accept": "application/json",
          ...(init.body === undefined
            ? {}
            : {"Content-Type": "application/json"}),
          ...csrfHeaders(),
        },
        signal: controller.signal,
      });
    noteWrite(init?.method, response.ok);
    if (!response.ok) return null;
    const value = await response.json() as unknown;
    if (!isPrefsDocument(value)) return null;
    cachePrefs(value);
    return value;
  } catch {
    return null;
  } finally {
    cancelTimeout();
  }
}

export function loadPrefs(): Promise<TerminalPrefsDocument | null> {
  return requestPrefs();
}

export function putPrefs(
  partial: Record<string, unknown>,
): Promise<TerminalPrefsDocument | null> {
  return requestPrefs({
    method: "PUT",
    body: JSON.stringify(partial),
  });
}
