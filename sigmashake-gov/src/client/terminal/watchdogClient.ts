import { csrfHeaders } from "../lib/csrf";
import { fetchApiResult, type ApiResult } from "./apiResult";

const WATCHDOG_URL = "/api/terminal/watchdog";

export const WATCHDOG_POLL_MS = 5_000;

export interface WatchdogPane {
  sessionId: string;
  title: string;
  agent: string;
  verdict: string;
  reason: string;
  since: string;
  lastAction: string;
  lastActionAt: string;
  actions: number;
  needsOperator: boolean;
  answered?: boolean;
}

export interface WatchdogReport {
  ok: boolean;
  sweptAt: string;
  periodSec: number;
  counts: Record<string, number>;
  panes: WatchdogPane[];
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function str(raw: Record<string, unknown>, key: string): string {
  const v = raw[key];
  return typeof v === "string" ? v : "";
}

function parsePane(raw: unknown): WatchdogPane | null {
  if (!isRecord(raw)) return null;
  const sessionId = str(raw, "sessionId");
  if (sessionId.length === 0) return null;
  const actions = raw["actions"];
  return {
    sessionId,
    title: str(raw, "title"),
    agent: str(raw, "agent"),
    verdict: str(raw, "verdict"),
    reason: str(raw, "reason"),
    since: str(raw, "since"),
    lastAction: str(raw, "lastAction"),
    lastActionAt: str(raw, "lastActionAt"),
    actions: typeof actions === "number" && Number.isFinite(actions) ? actions : 0,
    needsOperator: raw["needsOperator"] === true,
    answered: raw["answered"] === true,
  };
}

function parseCounts(rawCounts: unknown): Record<string, number> {
  const counts: Record<string, number> = {};
  if (!isRecord(rawCounts)) return counts;
  for (const [k, v] of Object.entries(rawCounts)) {
    if (typeof v === "number" && Number.isFinite(v)) counts[k] = v;
  }
  return counts;
}

export function parseWatchdogReport(raw: unknown): WatchdogReport | null {
  if (!isRecord(raw)) return null;
  if (!Array.isArray(raw["panes"])) return null;
  const panes: WatchdogPane[] = [];
  for (const item of raw["panes"]) {
    const pane = parsePane(item);
    if (pane !== null) panes.push(pane);
  }
  const periodSec = raw["periodSec"];
  return {
    ok: raw["ok"] !== false,
    sweptAt: str(raw, "sweptAt"),
    periodSec: typeof periodSec === "number" && Number.isFinite(periodSec) ? periodSec : 0,
    counts: parseCounts(raw["counts"]),
    panes,
  };
}

export async function fetchWatchdog(signal?: AbortSignal): Promise<ApiResult<WatchdogReport>> {
  const result = await fetchApiResult<unknown>(
    WATCHDOG_URL,
    { headers: { ...csrfHeaders() }, signal: signal ?? null },
    (_value: unknown): _value is unknown => true,
  );
  if (result.kind !== "success") return result;
  const parsed = parseWatchdogReport(result.data);
  if (parsed === null) return { kind: "protocol", data: null, status: result.status };
  return { kind: "success", data: parsed, status: result.status };
}

const VERDICT_TEXT: Readonly<Record<string, string>> = {
  "limit-stuck": "Stuck on usage limit",
  "waiting-for-reset": "Waiting for the limit to reset",
  "error-stalled": "Stalled on an error",
  exited: "Claude exited",
  "dormant-should-be-live": "Session is asleep",
  "waiting-for-operator": "Waiting for you",
  "trust-dialog": "Trust dialog",
  "needs-operator": "Needs you",
  "idle-long": "Idle for a long time",
};

export function verdictText(verdict: string): string {
  return VERDICT_TEXT[verdict] ?? (verdict.length > 0 ? verdict : "Unknown");
}

export function paneNeedsAttention(pane: WatchdogPane): boolean {
  return pane.needsOperator && pane.answered !== true;
}

export function sortedPanes(panes: readonly WatchdogPane[]): WatchdogPane[] {
  const hot = panes.filter(paneNeedsAttention);
  const rest = panes.filter((p) => !paneNeedsAttention(p));
  return [...hot, ...rest];
}

export function attentionCount(report: WatchdogReport | null): number {
  return report === null ? 0 : report.panes.filter(paneNeedsAttention).length;
}

export function formatSince(iso: string, now: number): string {
  if (iso === "") return "never";
  const t = Date.parse(iso);
  if (!Number.isFinite(t)) return "never";
  const sec = Math.max(0, Math.floor((now - t) / 1000));
  if (sec < 60) return "just now";
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m ago`;
  const hours = Math.floor(min / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}
