export interface RestorableSessionLike {
  readonly id: string;
  readonly dormant?: boolean;
  readonly agent?: string;
  readonly restorable?: boolean;
}

export function restoreDismissKey(sessions: readonly RestorableSessionLike[]): string {
  return dismissKey(interruptedAgentSessions(sessions).map((s) => s.id));
}

export function interruptedAgentSessions<T extends RestorableSessionLike>(
  sessions: readonly T[],
): T[] {
  return sessions.filter(
    (s) =>
      s.restorable === true &&
      s.dormant === true &&
      typeof s.agent === "string" &&
      s.agent.length > 0,
  );
}

export function dismissKey(ids: readonly string[]): string {
  return [...ids].sort().join(",");
}

export interface RestoreFailure {
  readonly id: string;
  readonly error: string;
}

export interface RestoreSummary {
  readonly restoredCount: number;
  readonly failed: readonly RestoreFailure[];
}

export function summarizeRestore(result: unknown): RestoreSummary {
  if (typeof result !== "object" || result === null) {
    return { restoredCount: 0, failed: [] };
  }
  const r = result as Record<string, unknown>;

  const restored = Array.isArray(r["restored"])
    ? r["restored"].filter((x): x is string => typeof x === "string")
    : [];

  const failedRaw = Array.isArray(r["failed"]) ? r["failed"] : [];
  const failed: RestoreFailure[] = [];
  for (const entry of failedRaw) {
    const failure = restoreFailureOf(entry);
    if (failure !== null) failed.push(failure);
  }

  return { restoredCount: restored.length, failed };
}

function restoreFailureOf(entry: unknown): RestoreFailure | null {
  if (typeof entry !== "object" || entry === null) return null;
  const e = entry as Record<string, unknown>;
  if (typeof e["id"] !== "string" || e["id"].length === 0) return null;
  return {
    id: e["id"],
    error: typeof e["error"] === "string" && e["error"].length > 0
      ? e["error"]
      : "Restore failed",
  };
}

export function bannerCopy(n: number): string {
  return n === 1
    ? "1 agent session was interrupted by a shutdown"
    : `${n} agent sessions were interrupted by a shutdown`;
}

export type RestoreAllErrorKind = "transport" | "http" | "protocol";

export function restoreAllErrorMessage(kind: RestoreAllErrorKind): string {
  switch (kind) {
    case "transport":
      return "Could not reach the daemon to restore sessions — check your connection and try again.";
    case "http":
      return "The daemon rejected the restore-all request — try again.";
    case "protocol":
      return "The daemon returned an unexpected response — try again.";
  }
}

export type RestoreNoticeMode = "notice" | "banner" | "none";

export interface RestoreNoticeInput {
  readonly autoRestore: boolean | null;
  readonly sweeping: boolean | null;
  readonly dormantCount: number;
  readonly failedCount: number;
}

export const RESTORE_SWEEP_POLL_MS = 3_000;

export function restoreNoticeMode(input: RestoreNoticeInput): RestoreNoticeMode {
  if (input.dormantCount <= 0) return "none";
  if (input.failedCount > 0) return "banner";
  if (input.autoRestore === true && input.sweeping === true) return "notice";
  if (input.sweeping === null) return "none";
  return "banner";
}

export function restoreNoticeCopy(n: number): string {
  return n === 1 ? "Restoring 1 interrupted session" : `Restoring ${n} interrupted sessions`;
}

export function sweepFlagForKey(
  sweeping: boolean | null,
  readKey: string | null,
  currentKey: string,
): boolean | null {
  return readKey === currentKey ? sweeping : null;
}
