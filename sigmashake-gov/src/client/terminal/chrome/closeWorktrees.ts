import {
  dirName,
  stateLabel,
  usedByText,
  type WorktreeRemoval,
  type WorktreeRow,
  type WorktreeSession,
  type WorktreesApi,
  type WorktreesOutcome,
  type WorktreesView,
} from "../hostStatus/worktrees";

export interface LinkedBase {
  repo: string;
  path: string;
  head: string;
  name: string;
  branch: string;
  archiveFirst: boolean;
}

export type LinkedWorktree = LinkedBase & ({ kind: "remove" } | { kind: "keep"; reason: string });

const FIRST_BLOCKS = ["primary", "prunable", "locked"] as const;
const LAST_BLOCKS = ["in_use", "live_run"] as const;
const PRIMARY_KEPT_REASON = "primary checkout";
export const ARCHIVE_NOTE = "work not landed is archived first";

function keepReason(row: WorktreeRow, others: readonly WorktreeSession[]): string | null {
  const states = row.keptReason === PRIMARY_KEPT_REASON ? [...row.states, "primary"] : row.states;
  const first = FIRST_BLOCKS.find((state) => states.includes(state));
  if (first !== undefined) return stateLabel(first);
  if (others.length > 0) return usedByText(others);
  const last = LAST_BLOCKS.find((state) => states.includes(state));
  return last === undefined ? null : stateLabel(last);
}

function classify(repo: string, row: WorktreeRow, own: ReadonlySet<string>): LinkedWorktree {
  const base: LinkedBase = {
    repo,
    path: row.path,
    head: row.head,
    name: dirName(row.path),
    branch: row.branch === "" ? "no branch" : row.branch,
    archiveFirst: row.archiveFirst,
  };
  const reason = keepReason(
    row,
    row.sessions.filter((session) => !own.has(session.id)),
  );
  return reason === null ? { ...base, kind: "remove" } : { ...base, kind: "keep", reason };
}

export function linkedWorktrees(
  view: WorktreesView | null | undefined,
  ending: readonly string[],
  kept: readonly string[] = [],
): LinkedWorktree[] {
  if (!view || ending.length + kept.length === 0) return [];
  const own = new Set(ending);
  const shown = new Set([...ending, ...kept]);
  const linked: LinkedWorktree[] = [];
  for (const repo of view.repos) {
    for (const row of repo.rows) {
      if (row.sessions.some((session) => shown.has(session.id))) {
        linked.push(classify(repo.repo, row, own));
      }
    }
  }
  return linked;
}

const treeKey = (tree: Pick<LinkedBase, "repo" | "path" | "head">): string => `${tree.repo}\u0000${tree.path}\u0000${tree.head}`;

export interface SessionSplit {
  ending: readonly string[];
  kept: readonly string[];
}

const uniqueIds = (lists: ReadonlyArray<readonly string[]>): string[] => [...new Set(lists.flat())];

export function mergeSplits(splits: readonly SessionSplit[]): SessionSplit {
  return {
    ending: uniqueIds(splits.map((split) => split.ending)),
    kept: uniqueIds(splits.map((split) => split.kept)),
  };
}

export interface WindowSessions {
  end: readonly string[];
  keep: readonly string[];
}

export function unclosedSessions(
  plans: ReadonlyMap<string, WindowSessions>,
  closed: readonly string[],
): string[] {
  const done = new Set(closed);
  const left = [...plans].filter(([windowId]) => !done.has(windowId));
  return uniqueIds(left.flatMap(([, plan]) => [plan.end, plan.keep]));
}

export function confirmedRemovals(
  drawn: readonly LinkedWorktree[],
  view: WorktreesView | null | undefined,
  splits: readonly SessionSplit[],
): LinkedWorktree[] {
  if (splits.length === 0) return [];
  let rows = drawn.filter((row) => row.kind === "remove");
  for (const split of splits) {
    const fresh = new Set(
      linkedWorktrees(view, split.ending, split.kept)
        .filter((row) => row.kind === "remove")
        .map(treeKey),
    );
    rows = rows.filter((row) => fresh.has(treeKey(row)));
  }
  return rows;
}

export function withoutKeptSessions(
  view: WorktreesView | null | undefined,
  rows: readonly LinkedWorktree[],
  keptSessions: readonly string[],
): LinkedWorktree[] {
  if (keptSessions.length === 0) return [...rows];
  const kept = new Set(keptSessions);
  const held = new Set<string>();
  const known = new Set<string>();
  for (const repo of view?.repos ?? []) {
    for (const row of repo.rows) {
      const key = treeKey({ repo: repo.repo, path: row.path, head: row.head });
      known.add(key);
      if (row.sessions.some((session) => kept.has(session.id))) held.add(key);
    }
  }
  return rows.filter((row) => known.has(treeKey(row)) && !held.has(treeKey(row)));
}

export function removableCount(rows: readonly LinkedWorktree[]): number {
  return rows.filter((row) => row.kind === "remove").length;
}

export function removeCheckboxLabel(count: number): string {
  return `Also delete ${count} worktree${count === 1 ? "" : "s"}`;
}

export function worktreeNote(row: LinkedWorktree): string {
  if (row.kind === "keep") return `kept: ${row.reason}`;
  return row.archiveFirst ? ARCHIVE_NOTE : "";
}

export type RemovalResult =
  | { kind: "removed"; name: string }
  | { kind: "kept"; name: string; reason: string }
  | { kind: "failed"; name: string; message: string };

const KEPT_CODES: readonly string[] = ["worktree_kept", "worktrees_busy"];

export function removalResult(name: string, outcome: WorktreesOutcome<WorktreeRemoval>): RemovalResult {
  if (!outcome.ok) {
    return KEPT_CODES.includes(outcome.code)
      ? { kind: "kept", name, reason: outcome.message }
      : { kind: "failed", name, message: outcome.message };
  }
  if (outcome.value.removed) return { kind: "removed", name };
  return {
    kind: "kept",
    name,
    reason: outcome.value.detail === "" ? "not removed" : outcome.value.detail,
  };
}

async function removeOne(
  tree: LinkedBase,
  remove: WorktreesApi["remove"],
): Promise<RemovalResult> {
  try {
    return removalResult(tree.name, await remove(tree.repo, tree.path, tree.head));
  } catch (error) {
    return {
      kind: "failed",
      name: tree.name,
      message: error instanceof Error ? error.message : "Delete failed.",
    };
  }
}

export async function removeLinked(
  rows: readonly LinkedWorktree[],
  remove: WorktreesApi["remove"],
  proceed: () => boolean = () => true,
): Promise<RemovalResult[]> {
  const results: RemovalResult[] = [];
  for (const tree of rows.filter((row) => row.kind === "remove")) {
    if (!proceed()) break;
    results.push(await removeOne(tree, remove));
  }
  return results;
}

export function removalNotice(results: readonly RemovalResult[]): string | null {
  if (results.length === 0) return null;
  const removed = results.filter((r) => r.kind === "removed").length;
  const parts: string[] = [];
  if (removed > 0) parts.push(`Deleted ${removed} worktree${removed === 1 ? "" : "s"}.`);
  for (const result of results) {
    if (result.kind === "kept") parts.push(`Kept ${result.name}: ${result.reason}`);
    else if (result.kind === "failed") parts.push(`Could not delete ${result.name}: ${result.message}`);
  }
  return parts.join(" ");
}

export interface DrawnRows {
  windowId: string;
  view: WorktreesView | null;
  rows: readonly LinkedWorktree[];
}

export interface LoadedView {
  windowId: string;
  view: WorktreesView | null;
}

export interface ReadSnapshot {
  windowId: string;
  view: WorktreesView | null | undefined;
}

export type ConfirmPath =
  | { kind: "plain" }
  | { kind: "removal"; drawn: DrawnRows }
  | { kind: "wait" };

function drawnMatches(
  drawn: DrawnRows | null,
  windowId: string,
  view: WorktreesView | null | undefined,
): drawn is DrawnRows {
  return view !== undefined && drawn !== null && drawn.windowId === windowId && drawn.view === view;
}

export function confirmPath(read: ReadSnapshot | null, drawn: DrawnRows | null, windowId: string): ConfirmPath {
  if (read === null || read.windowId !== windowId) return { kind: "plain" };
  return drawnMatches(drawn, windowId, read.view) ? { kind: "removal", drawn } : { kind: "wait" };
}

export function doomedRows(
  checked: boolean,
  drawn: DrawnRows,
  splits: readonly SessionSplit[],
): LinkedWorktree[] {
  return checked ? confirmedRemovals(drawn.rows, drawn.view, splits) : [];
}

export function removableOf(view: WorktreesView | null | undefined, split: SessionSplit): LinkedWorktree[] {
  return linkedWorktrees(view, split.ending, split.kept).filter((row) => row.kind === "remove");
}

export function closesOnArrival(settled: WorktreesView | null | undefined, split: SessionSplit): boolean {
  return removableOf(settled, split).length === 0;
}

export function linkedFor(
  loaded: LoadedView | null,
  windowId: string | null,
  split: SessionSplit | null,
): LinkedWorktree[] {
  if (loaded === null || loaded.windowId !== windowId || split === null) return [];
  return linkedWorktrees(loaded.view, split.ending, split.kept);
}

export function drawnViewOf(
  loaded: LoadedView | null,
  windowId: string | null,
): WorktreesView | null | undefined {
  return loaded !== null && loaded.windowId === windowId ? loaded.view : undefined;
}

export function drawnRowsOf(
  windowId: string | null,
  view: WorktreesView | null | undefined,
  rows: readonly LinkedWorktree[],
): DrawnRows | null {
  return windowId !== null && view !== undefined ? { windowId, view, rows } : null;
}
