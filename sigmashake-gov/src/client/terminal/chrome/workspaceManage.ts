import { windowCountText, type WorkspaceSummary } from "./workspaceRailModel";

export const WORKSPACE_NAME_MAX = 64;

export type NameCheck =
  | { ok: true; name: string }
  | { ok: false; reason: "empty" | "too-long" };

export function checkWorkspaceName(raw: string): NameCheck {
  const name = raw.trim();
  if (name === "") return { ok: false, reason: "empty" };
  if (Array.from(name).length > WORKSPACE_NAME_MAX) return { ok: false, reason: "too-long" };
  return { ok: true, name };
}

export function nameProblemText(reason: "empty" | "too-long"): string {
  return reason === "empty"
    ? "Enter a name for the workspace."
    : `Use ${WORKSPACE_NAME_MAX} characters or fewer.`;
}

export function deleteConfirmText(name: string, windows: number): string {
  const question = `Delete workspace "${name}"?`;
  if (windows <= 0) return question;
  const closes = `Its ${windows} ${windows === 1 ? "window closes" : "windows close"}.`;
  const sessions = windows === 1 ? "that window" : "those windows";
  return `${question} ${closes} The sessions of ${sessions} and their Claude conversations are deleted and cannot be restored.`;
}

export function countField(data: unknown, key: string): number {
  if (typeof data !== "object" || data === null) return 0;
  const value = (data as Record<string, unknown>)[key];
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? Math.floor(value) : 0;
}

export function deletedText(name: string, closed: number, kept: number): string {
  const closedPart = closed > 0 ? ` Closed ${windowCountText(closed)}.` : "";
  const keptPart = kept > 0 ? ` ${windowCountText(kept)} ${kept === 1 ? "stays" : "stay"} open in other workspaces.` : "";
  return `Deleted "${name}".${closedPart}${keptPart}`;
}

export interface Reply<T> {
  kind: string;
  data: T | null;
  status: number | null;
}

export interface RenameSource {
  layout?: unknown;
  sessionIds: string[];
}

export interface NamedWorkspacePut {
  name: string;
  layout?: unknown;
  sessionIds: string[];
}

export function workspaceSaveBody(
  layout: unknown,
  sessionIds: readonly string[],
  name?: string,
): { name?: string; layout: unknown; sessionIds: readonly string[] } {
  return name === undefined ? { layout, sessionIds } : { name, layout, sessionIds };
}

export interface RenameDeps {
  fetchSource: (id: string) => Promise<Reply<RenameSource>>;
  putNamed: (id: string, body: NamedWorkspacePut) => Promise<boolean>;
  saveActive: (id: string, name: string) => Promise<boolean>;
  restoreActive: () => Promise<void>;
}

export type RenameOutcome =
  | { kind: "renamed"; name: string }
  | { kind: "unchanged" }
  | { kind: "invalid"; message: string }
  | { kind: "failed"; message: string };

export function renameBody(name: string, source: RenameSource): NamedWorkspacePut {
  return {
    name,
    sessionIds: source.sessionIds,
    ...(source.layout !== undefined ? { layout: source.layout } : {}),
  };
}

export async function renameWorkspace(
  deps: RenameDeps,
  ws: WorkspaceSummary,
  activeId: string | null,
  raw: string,
): Promise<RenameOutcome> {
  const checked = checkWorkspaceName(raw);
  if (!checked.ok) return { kind: "invalid", message: nameProblemText(checked.reason) };
  const name = checked.name;
  if (name === ws.name) return { kind: "unchanged" };
  const failed: RenameOutcome = {
    kind: "failed",
    message: `Couldn't rename "${ws.name}" — try again.`,
  };

  if (ws.id === activeId) {
    return (await deps.saveActive(ws.id, name)) ? { kind: "renamed", name } : failed;
  }

  const source = await deps.fetchSource(ws.id);
  if (source.kind !== "success" || source.data === null) return failed;
  if (!(await deps.putNamed(ws.id, renameBody(name, source.data)))) return failed;
  await deps.restoreActive();
  return { kind: "renamed", name };
}

export type DeleteReply = Reply<unknown> & {
  closed?: number;
  timedOut?: boolean;
};

export interface DeleteOptions {
  close?: boolean;
}

export interface DeleteDeps {
  remove: (id: string, options?: DeleteOptions) => Promise<DeleteReply>;
}

export type DeleteOutcome =
  | { kind: "deleted"; closed: number; kept: number }
  | { kind: "gone"; message: string }
  | { kind: "refused"; message: string; refresh?: boolean };

function conflictOutcome(ws: WorkspaceSummary): DeleteOutcome {
  return { kind: "refused", message: `"${ws.name}" still has windows. Try again.` };
}

function closedThenFailed(ws: WorkspaceSummary, closed: number): DeleteOutcome | null {
  if (closed <= 0) return null;
  const were = closed === 1 ? "was" : "were";
  return {
    kind: "refused",
    message: `Couldn't delete "${ws.name}" — ${windowCountText(closed)} ${were} closed. Try again.`,
    refresh: true,
  };
}

const NO_ACCESS_STATUSES: ReadonlySet<number | null> = new Set([401, 403]);

function httpDeleteOutcome(ws: WorkspaceSummary, result: DeleteReply): DeleteOutcome | null {
  if (result.status === 404) return { kind: "gone", message: `"${ws.name}" was already deleted.` };
  if (result.status === 409) return conflictOutcome(ws);
  if (NO_ACCESS_STATUSES.has(result.status)) {
    return {
      kind: "refused",
      message: `Couldn't delete "${ws.name}" — your account can't manage workspaces here.`,
    };
  }
  return closedThenFailed(ws, result.closed ?? 0);
}

function replyOutcome(ws: WorkspaceSummary, result: DeleteReply, close: boolean): DeleteOutcome | null {
  if (result.kind === "success") {
    return { kind: "deleted", closed: countField(result.data, "closed"), kept: countField(result.data, "kept") };
  }
  if (result.kind === "transport" && close && result.timedOut === true) {
    return { kind: "refused", message: `Still deleting "${ws.name}". Refresh to check.`, refresh: true };
  }
  return result.kind === "http" ? httpDeleteOutcome(ws, result) : null;
}

export async function deleteWorkspace(
  deps: DeleteDeps,
  ws: WorkspaceSummary,
  options: DeleteOptions = {},
): Promise<DeleteOutcome> {
  const close = options.close === true;
  const result = await deps.remove(ws.id, close ? { close: true } : undefined);
  return replyOutcome(ws, result, close) ?? { kind: "refused", message: `Couldn't delete "${ws.name}" — try again.` };
}

export interface OwnDeleteMarks {
  isActive: (id: string) => boolean;
  mark: (id: string) => void;
  clear: (id: string) => void;
  unsettled?: (id: string) => void;
}

export function markOwnDelete(
  deps: DeleteDeps,
  marks: OwnDeleteMarks,
  notices: OwnDeleteNotices = NO_OWN_DELETE_NOTICES,
): DeleteDeps {
  return {
    remove: async (id, options) => {
      const own = marks.isActive(id);
      if (own) marks.mark(id);
      notices.add(id);
      try {
        const reply = await deps.remove(id, options);
        if (reply.kind === "http") {
          notices.remove(id);
          if (own) marks.clear(id);
        } else if (own && reply.kind !== "success") marks.unsettled?.(id);
        return reply;
      } catch (error) {
        notices.remove(id);
        if (own) marks.clear(id);
        throw error;
      }
    },
  };
}

export const OWN_DELETE_NOTICE_MS = 10 * 60_000;

export interface OwnDeleteNotices {
  add: (id: string) => void;
  remove: (id: string) => void;
  has: (id: string) => boolean;
}

const NO_OWN_DELETE_NOTICES: OwnDeleteNotices = { add: () => {}, remove: () => {}, has: () => false };

export function makeOwnDeleteNotices(now: () => number = Date.now, ttlMs: number = OWN_DELETE_NOTICE_MS): OwnDeleteNotices {
  const expires = new Map<string, number>();
  const has = (id: string): boolean => {
    const until = expires.get(id);
    if (until === undefined) return false;
    if (now() < until) return true;
    expires.delete(id);
    return false;
  };
  return {
    add: (id) => {
      for (const known of [...expires.keys()]) has(known);
      expires.set(id, now() + ttlMs);
    },
    remove: (id) => {
      expires.delete(id);
    },
    has,
  };
}

export function isActiveWorkspaceDeleted(
  deletedRef: { readonly current: string | null },
  activeRef: { readonly current: string | null },
): boolean {
  return deletedRef.current !== null && deletedRef.current === activeRef.current;
}

export interface SettlingOwnDeleteMarks extends OwnDeleteMarks {
  settle: (list: readonly { id: string }[]) => void;
}

export function makeOwnDeleteMarks(
  deletedRef: { current: string | null },
  isActive: (id: string) => boolean,
): SettlingOwnDeleteMarks {
  let own: string | null = null;
  let unknown: string | null = null;
  const clear = (id: string): void => {
    if (own === id && deletedRef.current === id) deletedRef.current = null;
    own = null;
    if (unknown === id) unknown = null;
  };
  return {
    isActive,
    mark: (id) => {
      if (deletedRef.current === id) return;
      deletedRef.current = id;
      own = id;
    },
    clear,
    unsettled: (id) => {
      if (own === id) unknown = id;
    },
    settle: (list) => {
      if (unknown === null || list.length === 0) return;
      if (list.some((ws) => ws.id === unknown)) clear(unknown);
      else unknown = null;
    },
  };
}

export const DEFAULT_WORKSPACE_NAME = "default";

export const LEAVE_CREATE_FAILED_TEXT = `Couldn't create the "${DEFAULT_WORKSPACE_NAME}" workspace — try again.`;

function updatedTime(iso: string | undefined): number {
  const time = Date.parse(iso ?? "");
  return Number.isNaN(time) ? Number.NEGATIVE_INFINITY : time;
}

export function remainingNewestFirst<W extends { id: string; updated?: string }>(
  list: readonly W[],
  deletedId: string,
): W[] {
  return list
    .filter((ws) => ws.id !== deletedId)
    .sort((a, b) => {
      const ta = updatedTime(a.updated);
      const tb = updatedTime(b.updated);
      return ta === tb ? 0 : tb > ta ? 1 : -1;
    });
}

export interface LeaveDeps {
  stopSave?: (deletedId: string) => void;
  switchTo: (id: string) => Promise<string | null>;
  create: (name: string) => Promise<boolean>;
}

export async function leaveDeletedActive(
  deps: LeaveDeps,
  list: readonly { id: string; updated: string }[],
  deletedId: string,
): Promise<string | null> {
  deps.stopSave?.(deletedId);
  let refusal: string | null = null;
  for (const ws of remainingNewestFirst(list, deletedId)) {
    const message = await deps.switchTo(ws.id);
    if (message === null) return null;
    refusal = message;
  }
  if (await deps.create(DEFAULT_WORKSPACE_NAME)) return refusal;
  return refusal === null ? LEAVE_CREATE_FAILED_TEXT : `${refusal} ${LEAVE_CREATE_FAILED_TEXT}`;
}
