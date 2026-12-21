import type { MuxState } from "./paneTree";
import { allLeaves } from "./paneTree";

export const MAX_VISIBLE_TOASTS = 3;

export interface WaitingEpisode {
  sessionId: string;
  windowId: string;
  windowName: string;
  line: string;
  since: number;
  toastVisible: boolean;
}

export interface ToastQueue {
  readonly episodes: readonly WaitingEpisode[];
}

export const EMPTY_TOAST_QUEUE: ToastQueue = { episodes: [] };

export type ToastAction =
  | {
      type: "add";
      sessionId: string;
      windowId: string;
      windowName: string;
      line: string;
      now: number;
    }
  | { type: "focus"; sessionId: string }
  | { type: "expire"; sessionId: string }
  | { type: "expire-all" }
  | { type: "stop"; sessionId: string }
  | { type: "sync"; waiting: readonly string[] };

export function toastQueueReducer(state: ToastQueue, action: ToastAction): ToastQueue {
  switch (action.type) {
    case "add":
      return addEpisode(state, action);
    case "focus":
    case "expire":
      return hideToast(state, action.sessionId);
    case "expire-all":
      return hideAllToasts(state);
    case "stop":
      return stopEpisode(state, action.sessionId);
    case "sync":
      return syncEpisodes(state, action.waiting);
  }
}

function addEpisode(state: ToastQueue, action: Extract<ToastAction, { type: "add" }>): ToastQueue {
  if (state.episodes.some((e) => e.sessionId === action.sessionId)) return state;
  const episode: WaitingEpisode = {
    sessionId: action.sessionId,
    windowId: action.windowId,
    windowName: action.windowName,
    line: action.line,
    since: action.now,
    toastVisible: true,
  };
  return { episodes: [...state.episodes, episode] };
}

function hideToast(state: ToastQueue, sessionId: string): ToastQueue {
  const hit = state.episodes.find((e) => e.sessionId === sessionId);
  if (hit === undefined || !hit.toastVisible) return state;
  return {
    episodes: state.episodes.map((e) => (e.sessionId === sessionId ? { ...e, toastVisible: false } : e)),
  };
}

function hideAllToasts(state: ToastQueue): ToastQueue {
  if (!state.episodes.some((e) => e.toastVisible)) return state;
  return { episodes: state.episodes.map((e) => (e.toastVisible ? { ...e, toastVisible: false } : e)) };
}

function stopEpisode(state: ToastQueue, sessionId: string): ToastQueue {
  if (!state.episodes.some((e) => e.sessionId === sessionId)) return state;
  return { episodes: state.episodes.filter((e) => e.sessionId !== sessionId) };
}

function syncEpisodes(state: ToastQueue, waiting: readonly string[]): ToastQueue {
  const keep = new Set(waiting);
  const next = state.episodes.filter((e) => keep.has(e.sessionId));
  return next.length === state.episodes.length ? state : { episodes: next };
}

export function waitingOrder(state: ToastQueue): WaitingEpisode[] {
  return [...state.episodes].sort((a, b) => a.since - b.since);
}

export function episodeKey(e: Pick<WaitingEpisode, "sessionId" | "since">): string {
  return `${e.sessionId}:${e.since}`;
}

export function visibleToasts(state: ToastQueue): {
  shown: WaitingEpisode[];
  overflow: number;
  overflowKeys: string[];
} {
  const all = waitingOrder(state).filter((e) => e.toastVisible);
  const past = all.slice(MAX_VISIBLE_TOASTS);
  return {
    shown: all.slice(0, MAX_VISIBLE_TOASTS),
    overflow: past.length,
    overflowKeys: past.map(episodeKey),
  };
}

export function nextWaitingSessionId(
  state: ToastQueue,
  focusedSessionId: string | undefined,
): string | null {
  const order = waitingOrder(state);
  if (order.length === 0) return null;
  const at = order.findIndex((e) => e.sessionId === focusedSessionId);
  if (at === -1) return order[0]?.sessionId ?? null;
  return order[(at + 1) % order.length]?.sessionId ?? null;
}

export interface WaitingSession {
  sessionId: string;
  leafId: string;
  windowId: string;
  windowName: string;
}

export function collectWaiting(
  mux: MuxState | null | undefined,
  isWaiting: (sessionId: string) => boolean,
): WaitingSession[] {
  if (!mux) return [];
  const out: WaitingSession[] = [];
  for (const win of mux.windows) {
    for (const leaf of allLeaves(win.root)) {
      if (isWaiting(leaf.sessionId)) {
        out.push({ sessionId: leaf.sessionId, leafId: leaf.id, windowId: win.id, windowName: win.name });
      }
    }
  }
  return out;
}

export type NotifyPermission = "default" | "granted" | "denied" | "unsupported";

export type NotifyDecision = "skip" | "request" | "show";

export interface NotifyInput {
  permission: NotifyPermission;
  hidden: boolean;
  asked: boolean;
  notified: boolean;
  gesture: boolean;
}

export function decideNotification(input: NotifyInput): NotifyDecision {
  if (input.permission === "unsupported" || input.permission === "denied") return "skip";
  if (input.notified) return "skip";
  if (input.permission === "granted") return input.hidden ? "show" : "skip";
  return input.asked || !input.gesture ? "skip" : "request";
}

export function askedAfterAnswer(result: NotifyPermission): boolean {
  return result === "granted" || result === "denied";
}
