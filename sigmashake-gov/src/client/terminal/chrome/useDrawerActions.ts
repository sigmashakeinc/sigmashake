import { useState, type RefObject } from "react";
import type { NoticeTone } from "./NoticeChip";
import { announceWorkspaceChange } from "./workspaceBroadcast";
import {
  deleteWorkspace,
  deletedText,
  leaveDeletedActive,
  renameWorkspace,
  type DeleteDeps,
  type LeaveDeps,
  type RenameDeps,
} from "./workspaceManage";
import type { DrawerWorkspace } from "./WorkspaceDrawer";

export interface DrawerStatus {
  text: string;
  count: number;
}

export interface DrawerActionsInput {
  deps: RenameDeps & DeleteDeps;
  activeWorkspaceId: string | null;
  workspaces: readonly DrawerWorkspace[];
  leave: LeaveDeps;
  panelRef: RefObject<HTMLElement | null>;
  onRefresh: () => Promise<void>;
  onNotice: (message: string, tone?: NoticeTone) => void;
}

export interface DrawerActions {
  status: DrawerStatus;
  leaveProblem: string | null;
  deletedIds: ReadonlySet<string>;
  rename: (ws: DrawerWorkspace, raw: string) => Promise<string | null>;
  remove: (ws: DrawerWorkspace) => Promise<string | null>;
}

function useDrawerStatus(): { status: DrawerStatus; say: (text: string) => void } {
  const [status, setStatus] = useState<DrawerStatus>({ text: "", count: 0 });
  const say = (text: string) => setStatus((previous) => ({ text, count: previous.count + 1 }));
  return { status, say };
}

function tellDeleted(
  ws: DrawerWorkspace,
  out: { closed: number; kept: number },
  say: (text: string) => void,
  onNotice: (message: string, tone?: NoticeTone) => void,
): void {
  if (out.closed <= 0 && out.kept <= 0) {
    say(`Deleted ${ws.name}`);
    return;
  }
  const text = deletedText(ws.name, out.closed, out.kept);
  say(text);
  onNotice(text, "info");
}

async function refreshQuietly(onRefresh: () => Promise<void>): Promise<void> {
  try {
    await onRefresh();
  } catch {
  }
}

interface DeleteContext {
  activeWorkspaceId: string | null;
  workspaces: readonly DrawerWorkspace[];
  leave: LeaveDeps;
  say: (text: string) => void;
  onNotice: (message: string, tone?: NoticeTone) => void;
  setLeaveProblem: (problem: string | null) => void;
}

async function leaveAfterDelete(ctx: DeleteContext, ws: DrawerWorkspace): Promise<void> {
  const problem = await leaveDeletedActive(ctx.leave, ctx.workspaces, ws.id);
  if (problem === null) return;
  ctx.setLeaveProblem(problem);
  ctx.say(problem);
  ctx.onNotice(problem);
}

export function useDrawerActions({
  deps,
  activeWorkspaceId,
  workspaces,
  leave,
  panelRef,
  onRefresh,
  onNotice,
}: DrawerActionsInput): DrawerActions {
  const { status, say } = useDrawerStatus();
  const [leaveProblem, setLeaveProblem] = useState<string | null>(null);
  const [deletedIds, setDeletedIds] = useState<ReadonlySet<string>>(() => new Set());
  const refresh = () => refreshQuietly(onRefresh);
  const deleteContext: DeleteContext = { activeWorkspaceId, workspaces, leave, say, onNotice, setLeaveProblem };

  async function rename(ws: DrawerWorkspace, raw: string): Promise<string | null> {
    const out = await renameWorkspace(deps, ws, activeWorkspaceId, raw);
    if (out.kind === "renamed") {
      announceWorkspaceChange({ kind: "renamed", id: ws.id });
      say(`Renamed to ${out.name}`);
      await refresh();
      return null;
    }
    if (out.kind === "unchanged") return null;
    if (out.kind === "failed") onNotice(out.message);
    return out.message;
  }

  async function afterDeleted(ws: DrawerWorkspace, out: { closed: number; kept: number }): Promise<void> {
    announceWorkspaceChange({ kind: "deleted", id: ws.id });
    tellDeleted(ws, out, say, onNotice);
    setDeletedIds((previous) => new Set(previous).add(ws.id));
    if (ws.id === activeWorkspaceId) await leaveAfterDelete(deleteContext, ws);
    await refresh();
    panelRef.current?.focus();
  }

  async function remove(ws: DrawerWorkspace): Promise<string | null> {
    setLeaveProblem(null);
    const out = await deleteWorkspace(deps, ws, { close: true });
    if (out.kind === "deleted") {
      await afterDeleted(ws, out);
      return null;
    }
    onNotice(out.message);
    if (out.kind === "gone" || out.refresh === true) await refresh();
    return out.message;
  }

  return { status, leaveProblem, deletedIds, rename, remove };
}
