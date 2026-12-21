import {useMemo, useSyncExternalStore} from "react";
import type {SessionState} from "../sessionState";
import {
  type BoardSnapshot,
  type RunEntry,
  newestRunBySession,
  visibleRuns,
} from "../factoryBoard/boardModel";
import {sharedBoardStore, type BoardStore} from "../factoryBoard/boardStore";
import {shellExitCodeOf, shellExitVersion, subscribeShellExit} from "./shellExitCodes";

export interface WindowDoneState {
  readonly sessionState: SessionState | undefined;
  readonly isClaude: boolean;
  readonly needsResponse: boolean;
  readonly runDone: boolean;
  readonly exitCode: number | undefined;
}

export type WindowDoneTone = "done" | "none";

export function windowDoneTone(s: WindowDoneState): WindowDoneTone {
  if (s.needsResponse) return "none";
  if (s.sessionState === "dead") return s.exitCode === 0 ? "done" : "none";
  if (s.sessionState === "working") return "none";
  const claudeFinished = s.sessionState === "awaiting" && s.isClaude;
  return claudeFinished || s.runDone ? "done" : "none";
}

export function isDoneRun(run: RunEntry | undefined): boolean {
  return run !== undefined && run.state === "done" && run.verdict === "pass";
}

export function windowRunOf(
  snapshot: BoardSnapshot,
  sessionIds: readonly string[],
  nowMs: number,
): RunEntry | undefined {
  if (snapshot.progress.kind !== "ok" || sessionIds.length === 0) return undefined;
  const newest = newestRunBySession(visibleRuns(snapshot.progress.value, nowMs), new Set(sessionIds));
  return [...newest.values()].sort((a, b) => b.updatedAt - a.updatedAt)[0];
}

export interface WindowDoneRow {
  readonly windowId: string;
  readonly state: SessionState;
  readonly isClaude: boolean;
  readonly mentionCount: number;
  readonly sessionIds?: readonly string[] | undefined;
}

export function windowDoneMarks(
  rows: readonly WindowDoneRow[],
  snapshot: BoardSnapshot,
  nowMs: number,
): Record<string, boolean> {
  const marks: Record<string, boolean> = {};
  for (const row of rows) {
    const ids = row.sessionIds ?? [];
    const tone = windowDoneTone({
      sessionState: row.state,
      isClaude: row.isClaude,
      needsResponse: row.mentionCount > 0,
      runDone: isDoneRun(windowRunOf(snapshot, ids, nowMs)),
      exitCode: shellExitCodeOf(ids),
    });
    marks[row.windowId] = tone === "done";
  }
  return marks;
}

export function useWindowDoneMarks(
  rows: readonly WindowDoneRow[],
  store: BoardStore = sharedBoardStore(),
): Record<string, boolean> {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
  const exitVersion = useSyncExternalStore(subscribeShellExit, shellExitVersion, shellExitVersion);
  return useMemo(
    () => windowDoneMarks(rows, snapshot, Date.now()),
    [rows, snapshot, exitVersion],
  );
}
