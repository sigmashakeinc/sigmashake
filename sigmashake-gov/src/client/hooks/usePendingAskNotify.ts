import { useCallback, useEffect, useSyncExternalStore } from "react";

export const STORAGE_KEY = "ssg:pending-ask-notify:enabled";

const POLL_MS = 5_000;
const NOTIFICATION_TITLE = "Prompt needs your response";

interface HealthResponse {
  pending?: number;
  [key: string]: unknown;
}

interface PendingRow {
  id: string;
  tool?: string;
  project?: string;
  cwd?: string;
  ts?: number;
  [key: string]: unknown;
}

const COUNT_TAG_PREFIX = "pending-ask-count-";

const liveNotifications = new Map<string, Notification>();

function closeLiveExcept(
  keep: ReadonlySet<string>,
  onlyPrefix?: string,
): void {
  for (const [tag, n] of liveNotifications) {
    if (keep.has(tag)) continue;
    if (onlyPrefix !== undefined && !tag.startsWith(onlyPrefix)) continue;
    liveNotifications.delete(tag);
    try {
      n.close();
    } catch {
    }
  }
}

function hasNotificationApi(): boolean {
  return typeof Notification !== "undefined";
}

function isPermissionGranted(): boolean {
  if (!hasNotificationApi()) return false;
  return Notification.permission === "granted";
}

export function readEnabled(): boolean {
  if (typeof localStorage === "undefined") return true;
  try {
    return localStorage.getItem(STORAGE_KEY) !== "0";
  } catch {
    return true;
  }
}

export function writeEnabled(value: boolean): void {
  if (typeof localStorage === "undefined") return;
  try {
    if (value) {
      localStorage.removeItem(STORAGE_KEY);
    } else {
      localStorage.setItem(STORAGE_KEY, "0");
    }
  } catch {
  }
}

export function fireCountOnlyNotification(n: number): void {
  if (!hasNotificationApi() || !isPermissionGranted()) return;
  try {
    const tag = `${COUNT_TAG_PREFIX}${n}`;
    closeLiveExcept(new Set([tag]), COUNT_TAG_PREFIX);
    liveNotifications.set(
      tag,
      new Notification(NOTIFICATION_TITLE, {
        body: `${n} pending prompt${n === 1 ? "" : "s"} need${n === 1 ? "s" : ""} a response in the dashboard.`,
        tag,
      }),
    );
  } catch (err) {
    console.warn("[ssg:pending-ask-notify] count-only notification error:", err);
  }
}

function collectRowIds(rows: PendingRow[]): Set<string> {
  const ids = new Set<string>();
  for (const row of rows) {
    if (row.id) ids.add(row.id);
  }
  return ids;
}

function pruneNotifiedIds(
  notifiedIds: Set<string>,
  currentIds: Set<string>,
  nextIds: Set<string>,
): Set<string> {
  const pruned = new Set<string>();
  for (const id of notifiedIds) {
    if (currentIds.has(id) && nextIds.has(id)) {
      pruned.add(id);
    }
  }
  return pruned;
}

function notifyRow(row: PendingRow, id: string): void {
  try {
    const project = row.project ?? row.cwd ?? "";
    liveNotifications.set(
      id,
      new Notification(NOTIFICATION_TITLE, {
        body: `${row.tool ?? "tool call"}${project ? ` in ${project}` : ""} needs your response.`,
        tag: id,
      }),
    );
  } catch (err) {
    console.warn("[ssg:pending-ask-notify] notification error:", err);
  }
}

export function processRows(
  rows: PendingRow[],
  notifiedIds: Set<string>,
  currentIds: Set<string>,
): Set<string> {
  if (!hasNotificationApi() || !isPermissionGranted()) return notifiedIds;

  const nextIds = collectRowIds(rows);

  closeLiveExcept(nextIds);

  const pruned = pruneNotifiedIds(notifiedIds, currentIds, nextIds);

  for (const row of rows) {
    if (!row.id) continue;
    if (pruned.has(row.id)) continue;
    notifyRow(row, row.id);
    pruned.add(row.id);
  }

  return pruned;
}

async function readPendingCount(): Promise<number | null> {
  try {
    const res = await fetch("/api/health", { credentials: "same-origin" });
    if (!res.ok) return null;
    const health = (await res.json()) as HealthResponse;
    return typeof health.pending === "number" ? health.pending : 0;
  } catch (err) {
    console.warn("[ssg:pending-ask-notify] /api/health error:", err);
    return null;
  }
}

function isPendingRow(item: unknown): item is PendingRow {
  return (
    item !== null &&
    typeof item === "object" &&
    "id" in item &&
    typeof (item as Record<string, unknown>).id === "string"
  );
}

async function fetchPendingRows(): Promise<{
  rows: PendingRow[];
  fetchOk: boolean;
}> {
  try {
    const res = await fetch("/api/json/pending", { credentials: "same-origin" });
    if (res.status === 401 || !res.ok) return { rows: [], fetchOk: false };
    const body: unknown = await res.json();
    if (!Array.isArray(body)) return { rows: [], fetchOk: false };
    return { rows: body.filter(isPendingRow), fetchOk: true };
  } catch (err) {
    console.warn("[ssg:pending-ask-notify] /api/json/pending error:", err);
    return { rows: [], fetchOk: false };
  }
}

export async function executePoll(
  enabled: boolean,
  notifiedIds: Set<string>,
  currentIds: Set<string>,
): Promise<{
  result: "skip" | "noop" | "per-id" | "count-only";
  nextNotifiedIds: Set<string>;
  nextCurrentIds: Set<string>;
}> {
  const skip = {
    result: "skip" as const,
    nextNotifiedIds: notifiedIds,
    nextCurrentIds: currentIds,
  };
  if (!hasNotificationApi() || !enabled || !isPermissionGranted()) return skip;

  const pendingCount = await readPendingCount();
  if (pendingCount === null) return skip;

  if (pendingCount <= 0) {
    closeLiveExcept(new Set());
    return { result: "noop", nextNotifiedIds: new Set(), nextCurrentIds: new Set() };
  }

  const { rows, fetchOk } = await fetchPendingRows();

  if (!fetchOk || rows.length === 0) {
    fireCountOnlyNotification(pendingCount);
    return { result: "count-only", nextNotifiedIds: notifiedIds, nextCurrentIds: currentIds };
  }

  const nextNotifiedIds = processRows(rows, notifiedIds, currentIds);
  const nextCurrentIds = collectRowIds(rows);

  return { result: "per-id", nextNotifiedIds, nextCurrentIds };
}

interface NotifyStoreState {
  enabled: boolean;
  permission: NotificationPermission | null;
}

function initialNotifyStoreState(): NotifyStoreState {
  return {
    enabled: readEnabled(),
    permission: hasNotificationApi() ? Notification.permission : null,
  };
}

let notifyStoreState: NotifyStoreState = initialNotifyStoreState();
const notifyStoreListeners = new Set<() => void>();

function setNotifyStoreState(patch: Partial<NotifyStoreState>): void {
  notifyStoreState = { ...notifyStoreState, ...patch };
  for (const fn of notifyStoreListeners) fn();
}

function subscribeNotifyStore(fn: () => void): () => void {
  notifyStoreListeners.add(fn);
  return () => {
    notifyStoreListeners.delete(fn);
  };
}

function getNotifyStoreSnapshot(): NotifyStoreState {
  return notifyStoreState;
}

let notifyNotifiedIds = new Set<string>();
let notifyCurrentIds = new Set<string>();
let notifyPollTimer: ReturnType<typeof setInterval> | null = null;
let notifyConsumerCount = 0;

async function runNotifyPoll(): Promise<void> {
  const { nextNotifiedIds, nextCurrentIds } = await executePoll(
    notifyStoreState.enabled,
    notifyNotifiedIds,
    notifyCurrentIds,
  );
  notifyNotifiedIds = nextNotifiedIds;
  notifyCurrentIds = nextCurrentIds;
}

function ensureNotifyPolling(): void {
  if (
    notifyConsumerCount <= 0 ||
    !hasNotificationApi() ||
    !notifyStoreState.enabled
  ) {
    stopNotifyPolling();
    return;
  }
  if (notifyPollTimer) return;
  void runNotifyPoll();
  notifyPollTimer = setInterval(() => void runNotifyPoll(), POLL_MS);
}

function stopNotifyPolling(): void {
  if (notifyPollTimer) {
    clearInterval(notifyPollTimer);
    notifyPollTimer = null;
  }
}

export function __testGetNotifyStoreState(): NotifyStoreState {
  return notifyStoreState;
}

export function __testSetNotifyStoreState(
  patch: Partial<NotifyStoreState>,
): void {
  setNotifyStoreState(patch);
}

export function __testReinitNotifyStore(): void {
  stopNotifyPolling();
  liveNotifications.clear();
  notifyNotifiedIds = new Set();
  notifyCurrentIds = new Set();
  notifyConsumerCount = 0;
  notifyStoreState = initialNotifyStoreState();
}

export interface UsePendingAskNotifyReturn {
  enabled: boolean;
  permission: NotificationPermission | null;
  toggle: () => Promise<void>;
}

async function ensureUnmutePermission(): Promise<boolean> {
  if (Notification.permission === "granted") return true;
  let perm: NotificationPermission;
  try {
    perm = await Notification.requestPermission();
  } catch (err) {
    console.warn("[ssg:pending-ask-notify] requestPermission error:", err);
    return false;
  }
  setNotifyStoreState({ permission: perm });
  return perm === "granted";
}

async function toggleNotifyEnabled(): Promise<void> {
  if (!hasNotificationApi()) return;

  const next = !notifyStoreState.enabled;

  if (next && !(await ensureUnmutePermission())) return;

  writeEnabled(next);
  setNotifyStoreState({ enabled: next });

  if (!next) {
    notifyNotifiedIds = new Set();
    notifyCurrentIds = new Set();
  }
}

export function usePendingAskNotify(): UsePendingAskNotifyReturn {
  const snapshot = useSyncExternalStore(
    subscribeNotifyStore,
    getNotifyStoreSnapshot,
  );

  useEffect(() => {
    notifyConsumerCount++;
    ensureNotifyPolling();
    return () => {
      notifyConsumerCount--;
      ensureNotifyPolling();
    };
  }, []);

  useEffect(() => {
    ensureNotifyPolling();
  }, [snapshot.enabled, snapshot.permission]);

  const toggle = useCallback(toggleNotifyEnabled, []);

  return { enabled: snapshot.enabled, permission: snapshot.permission, toggle };
}
