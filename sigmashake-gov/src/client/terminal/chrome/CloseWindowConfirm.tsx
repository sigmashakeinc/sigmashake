import type { CSSProperties, KeyboardEvent as ReactKeyboardEvent, ReactNode } from "react";
import { allLeaves, findLeaf, isPreviewLeaf, type MuxState } from "../paneTree";
import { isUnownedSessionLeaf } from "../previewSessions";
import type { SessionState } from "../sessionState";
import { liveWorkLines, type LiveWorkInput, type LiveWorkTarget } from "./closeLiveWork";
import {
  removableCount,
  removeCheckboxLabel,
  worktreeNote,
  type LinkedWorktree,
  type WindowSessions,
} from "./closeWorktrees";
import { NO_GATE_PANES, type GatePanes } from "./gateModel";
import { windowDisplayNumber, type SidebarGroup } from "./sessionSidebarModel";

export type PaneCloseRoute =
  | { kind: "confirm-window"; windowId: string }
  | { kind: "close-pane" }
  | { kind: "close-preview" }
  | { kind: "last-pane" }
  | { kind: "none" };

export function routePaneClose(
  mux: MuxState | null | undefined,
  leafId: string,
): PaneCloseRoute {
  if (!mux) return { kind: "none" };
  const owner = mux.windows.find((win) => findLeaf(win.root, leafId) !== null);
  if (!owner) return { kind: "none" };
  if (allLeaves(owner.root).length > 1) {
    const leaf = findLeaf(owner.root, leafId);
    return leaf !== null && isPreviewLeaf(leaf) ? { kind: "close-preview" } : { kind: "close-pane" };
  }
  if (mux.windows.length <= 1) return { kind: "last-pane" };
  return { kind: "confirm-window", windowId: owner.id };
}

export function planWindowClose(
  mux: MuxState | null | undefined,
  windowId: string,
): "confirm" | "ignore" {
  if (!mux) return "ignore";
  if (mux.windows.length <= 1) return "ignore";
  return mux.windows.some((win) => win.id === windowId) ? "confirm" : "ignore";
}

export function closesWithoutDialog(mux: MuxState | null | undefined, windowId: string): boolean {
  const win = mux?.windows.find((w) => w.id === windowId);
  if (!win) return false;
  return allLeaves(win.root).every((leaf) => isUnownedSessionLeaf(leaf));
}

export function resolveConfirmedClose(
  mux: MuxState | null | undefined,
  windowId: string,
): "close" | "stale" | "last-window" {
  if (!mux || !mux.windows.some((win) => win.id === windowId)) return "stale";
  if (mux.windows.length <= 1) return "last-window";
  return "close";
}

export function planPaneEnd(
  mux: MuxState | null | undefined,
  leafId: string,
): { sessionId: string; end: boolean } | null {
  const leaf = mux?.windows.map((win) => findLeaf(win.root, leafId)).find((found) => found != null);
  if (!leaf || !mux) return null;
  const shownElsewhere = mux.windows.some((win) =>
    allLeaves(win.root).some((other) => other.id !== leafId && other.sessionId === leaf.sessionId),
  );
  return { sessionId: leaf.sessionId, end: !isUnownedSessionLeaf(leaf) && !shownElsewhere };
}

export const BATCH_CLOSE_LIMIT = 4;

export type CloseOutcome =
  | { ok: true; ended?: number; kept?: number }
  | { ok: false; error: string; unended?: number; skipped?: true };

export interface BatchCloseResult {
  total: number;
  closed: string[];
  failed: Array<{ id: string; error: string; unended?: number; skipped?: true }>;
  ended: number;
  kept: number;
}

export const LAST_WINDOW_ERROR = "The last window cannot close.";

export const WORKSPACE_CHANGED_ERROR = "The workspace changed.";

export function planBatchClose(
  mux: MuxState | null | undefined,
  ids: readonly string[],
): { closable: string[]; blocked: string[] } {
  if (!mux) return { closable: [], blocked: [] };
  const alive = new Set(mux.windows.map((win) => win.id));
  const wanted = [...new Set(ids)].filter((id) => alive.has(id));
  if (wanted.length < mux.windows.length) return { closable: wanted, blocked: [] };
  return { closable: wanted.slice(0, -1), blocked: wanted.slice(-1) };
}

type FailedWindow = BatchCloseResult["failed"][number];
type BatchTally = Pick<BatchCloseResult, "closed" | "failed" | "ended" | "kept">;

function failedWindow(id: string, outcome: Extract<CloseOutcome, { ok: false }>): FailedWindow {
  return {
    id,
    error: outcome.error,
    ...(outcome.unended !== undefined ? { unended: outcome.unended } : {}),
    ...(outcome.skipped ? { skipped: true as const } : {}),
  };
}

function record(tally: BatchTally, id: string, outcome: CloseOutcome): void {
  if (!outcome.ok) {
    tally.failed.push(failedWindow(id, outcome));
    return;
  }
  tally.closed.push(id);
  tally.ended += outcome.ended ?? 0;
  tally.kept += outcome.kept ?? 0;
}

async function closeInto(
  tally: BatchTally,
  id: string,
  closeOne: (id: string) => Promise<CloseOutcome>,
): Promise<void> {
  try {
    record(tally, id, await closeOne(id));
  } catch (error) {
    tally.failed.push({ id, error: error instanceof Error ? error.message : "Close failed." });
  }
}

export async function closeWindowsBatch(
  ids: readonly string[],
  closeOne: (id: string) => Promise<CloseOutcome>,
  limit: number = BATCH_CLOSE_LIMIT,
): Promise<BatchTally> {
  const tally: BatchTally = { closed: [], failed: [], ended: 0, kept: 0 };
  let next = 0;
  const worker = async (): Promise<void> => {
    while (next < ids.length) {
      const id = ids[next] as string;
      next += 1;
      await closeInto(tally, id, closeOne);
    }
  };
  await Promise.all(Array.from({ length: Math.max(1, Math.min(limit, ids.length)) }, worker));
  return tally;
}

export async function runBatchClose(
  mux: MuxState | null | undefined,
  ids: readonly string[],
  closeOne: (id: string) => Promise<CloseOutcome>,
): Promise<BatchCloseResult> {
  const plan = planBatchClose(mux, ids);
  const run = await closeWindowsBatch(plan.closable, closeOne);
  const blocked = plan.blocked.map((id) => ({ id, error: LAST_WINDOW_ERROR }));
  return {
    total: plan.closable.length + plan.blocked.length,
    closed: run.closed,
    failed: [...run.failed, ...blocked],
    ended: run.ended,
    kept: run.kept,
  };
}

export interface SessionPlan {
  end: string[];
  keep: string[];
}

export function planSessionEnds(
  mux: MuxState | null | undefined,
  closable: readonly string[],
): Map<string, SessionPlan> {
  const windows = mux?.windows ?? [];
  const closing = new Set(closable);
  const shownOutside = new Set(
    windows.filter((win) => !closing.has(win.id)).flatMap((win) => sessionIdsOf(win)),
  );
  const claimed = new Set<string>();
  const out = new Map<string, SessionPlan>();
  for (const win of windows.filter((w) => closing.has(w.id))) {
    out.set(win.id, planWindowSessions(sessionIdsOf(win), shownOutside, claimed));
  }
  return out;
}

const sessionIdsOf = (win: MuxState["windows"][number]): string[] =>
  allLeaves(win.root).filter((leaf) => !isUnownedSessionLeaf(leaf)).map((leaf) => leaf.sessionId);

export function shownSessions(
  mux: MuxState | null | undefined,
  closable: readonly string[],
): Map<string, WindowSessions> {
  const closing = new Set(closable);
  const shown = new Map<string, WindowSessions>();
  for (const win of (mux?.windows ?? []).filter((w) => closing.has(w.id))) {
    shown.set(win.id, { end: [], keep: sessionIdsOf(win) });
  }
  return shown;
}

function planWindowSessions(
  sessionIds: readonly string[],
  shownOutside: ReadonlySet<string>,
  claimed: Set<string>,
): SessionPlan {
  const plan: SessionPlan = { end: [], keep: [] };
  for (const sid of sessionIds.filter((id) => !claimed.has(id))) {
    claimed.add(sid);
    (shownOutside.has(sid) ? plan.keep : plan.end).push(sid);
  }
  return plan;
}

export type EndSessionAnswer = { ok: true; kept: boolean } | { ok: false; error: string };

function limiter(limit: number): <T>(task: () => Promise<T>) => Promise<T> {
  let active = 0;
  const waiting: Array<() => void> = [];
  return async (task) => {
    if (active < limit) active += 1;
    else await new Promise<void>((resolve) => waiting.push(resolve));
    try {
      return await task();
    } finally {
      const next = waiting.shift();
      if (next) next();
      else active -= 1;
    }
  };
}

function failureText(reason: unknown): string {
  return reason instanceof Error ? reason.message : "Close failed.";
}

async function endSessionsOf(
  plan: SessionPlan,
  endSession: (sessionId: string) => Promise<EndSessionAnswer>,
): Promise<CloseOutcome> {
  const settled = await Promise.allSettled(plan.end.map(async (sid) => endSession(sid)));
  let ended = 0;
  let kept = plan.keep.length;
  const failures: string[] = [];
  for (const result of settled) {
    if (result.status === "rejected") failures.push(failureText(result.reason));
    else if (!result.value.ok) failures.push(result.value.error);
    else if (result.value.kept) kept += 1;
    else ended += 1;
  }
  if (failures.length === 0) return { ok: true, ended, kept };
  const error = [...new Set(failures)].join(" ");
  console.error(error);
  return { ok: false, error, unended: failures.length };
}

export function makeSessionEnder(deps: {
  sessions: ReadonlyMap<string, SessionPlan>;
  endSession?: ((sessionId: string) => Promise<EndSessionAnswer>) | undefined;
}): (windowId: string) => Promise<CloseOutcome> {
  const { sessions, endSession } = deps;
  const gate = limiter(BATCH_CLOSE_LIMIT);
  return async (windowId) => {
    if (!endSession) return { ok: true, ended: 0, kept: 0 };
    return endSessionsOf(sessions.get(windowId) ?? { end: [], keep: [] }, (sid) => gate(() => endSession(sid)));
  };
}

export function makeBatchCloser(deps: {
  closeWindow: (windowId: string) => void;
  sessions: ReadonlyMap<string, SessionPlan>;
  endSession?: ((sessionId: string) => Promise<EndSessionAnswer>) | undefined;
  workspaceChanged?: (() => boolean) | undefined;
}): (windowId: string) => Promise<CloseOutcome> {
  const { closeWindow, sessions, endSession, workspaceChanged } = deps;
  const endSessions = makeSessionEnder({ sessions, endSession });
  return async (windowId) => {
    const skipped = { ok: false, error: WORKSPACE_CHANGED_ERROR, skipped: true } as const;
    if (workspaceChanged?.()) return skipped;
    closeWindow(windowId);
    return endSessions(windowId);
  };
}

function keptSentence(kept: number): string {
  return kept === 1
    ? "1 session stays open because another workspace shows it."
    : `${kept} sessions stay open because another workspace shows them.`;
}

export function batchCloseNotice(result: BatchCloseResult): string | null {
  const kept = result.kept > 0 ? keptSentence(result.kept) : null;
  if (result.failed.length === 0) return kept;
  const skipped = result.failed.filter((f) => f.skipped).length;
  const errors = [...new Set(result.failed.filter((f) => !f.skipped).map((f) => f.error))];
  const running = result.failed.filter((f) => f.unended !== undefined).length;
  const runningClause = running === 0 ? "" : `; ${running} ${running === 1 ? "is" : "are"} still running`;
  const parts = [`Closed ${result.closed.length} of ${result.total} windows${runningClause}.`, ...errors];
  if (skipped > 0) {
    parts.push(`The workspace changed; ${skipped} window${skipped === 1 ? " was" : "s were"} not closed.`);
  }
  if (kept !== null) parts.push(kept);
  return parts.join(" ");
}

export function closeWindowTitle(windowNumber: number | null, name: string): string {
  const label = windowNumber === null ? name : `${windowNumber} · ${name}`;
  return `Close window ${label}?`;
}

export function closeWindowBody(paneCount: number): string {
  return paneCount === 1
    ? "Its 1 session and its conversation are deleted. You cannot restore them."
    : `Its ${paneCount} sessions and their conversations are deleted. You cannot restore them.`;
}

export function closePaneTitle(label: string): string {
  return `Close pane ${label}?`;
}

export function closePaneBody(shared: boolean): string {
  return shared
    ? "Another pane shows its session. The session stays open."
    : "Its session and its conversation are deleted. You cannot restore them.";
}

export const BUSY_CONFIRM_LABEL = "Stop work and delete";

export const BUSY_WARNING = "This work stops when you confirm:";

const BATCH_NAME_LIMIT = 5;

const windowCountLabel = (count: number): string => `${count} window${count === 1 ? "" : "s"}`;

const previewCountLabel = (count: number): string => `${count} preview window${count === 1 ? "" : "s"}`;

export function closeWindowsLabel(count: number, previews = 0): string {
  const base = `Close ${windowCountLabel(count)}`;
  return previews > 0 ? `${base} and ${previewCountLabel(previews)}` : base;
}

export function closeWindowsTitle(count: number, previews = 0): string {
  return `${closeWindowsLabel(count, previews)}?`;
}

export function closeWindowsBody(): string {
  return "Their sessions and their conversations are deleted. You cannot restore them. A session that another workspace shows stays open.";
}

export function batchNameLines(labels: readonly string[]): { shown: string[]; more: number } {
  return {
    shown: labels.slice(0, BATCH_NAME_LIMIT),
    more: Math.max(0, labels.length - BATCH_NAME_LIMIT),
  };
}

export const CLOSE_CONFIRM_TITLE_ID = "term-close-confirm-title";
export const CLOSE_CONFIRM_DESC_ID = "term-close-confirm-desc";

export interface WorktreeSection {
  rows: readonly LinkedWorktree[];
  checked: boolean;
  onToggle: (checked: boolean) => void;
}

export interface CloseWindowConfirmProps {
  windowNumber: number | null;
  name: string;
  paneCount: number;
  liveWork?: readonly string[];
  worktrees?: WorktreeSection | null;
  onConfirm: () => void;
  onCancel: () => void;
}

export function focusOnMount(node: HTMLButtonElement | null): void {
  node?.focus();
}

const backdropStyle: CSSProperties = {
  inset: 0,
  display: "flex",
  alignItems: "center",
  justifyContent: "center",
};

const cardStyle: CSSProperties = {
  padding: "20px 24px",
  width: 340,
  maxWidth: "calc(100% - 32px)",
  display: "flex",
  flexDirection: "column",
  gap: 12,
};

const buttonStyle: CSSProperties = {
  background: "var(--color-fill-3)",
  border: "1px solid var(--color-line-1)",
  borderRadius: 6,
  cursor: "pointer",
  fontSize: 12,
  padding: "5px 14px",
  color: "var(--color-fg-1)",
};

const dangerButtonStyle: CSSProperties = {
  ...buttonStyle,
  background: "var(--ds-color-danger)",
  color: "var(--ds-button-danger-fg)",
  borderColor: "var(--ds-color-danger)",
};

function trapTab(event: ReactKeyboardEvent<HTMLDivElement>): void {
  const controls = Array.from(event.currentTarget.querySelectorAll<HTMLElement>("button, input"));
  const first = controls[0];
  const last = controls[controls.length - 1];
  if (!first || !last) return;
  const onEdge = event.shiftKey
    ? event.target === first || event.target === event.currentTarget
    : event.target === last;
  if (!onEdge) return;
  event.preventDefault();
  (event.shiftKey ? last : first).focus();
}

interface ConfirmShellProps {
  title: string;
  body: ReactNode;
  extra?: ReactNode;
  confirmLabel: string;
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

function WorktreeList({ section }: { section: WorktreeSection }) {
  const { rows, checked, onToggle } = section;
  const removing = removableCount(rows);
  return (
    <div role="group" aria-label="Worktrees" style={{ fontSize: 12, color: "var(--color-fg-1)" }}>
      {removing > 0 && (
        <label style={{ display: "flex", alignItems: "center", gap: 6, marginBottom: 6 }}>
          <input
            type="checkbox"
            checked={checked}
            onChange={(event) => onToggle(event.currentTarget.checked)}
          />
          {removeCheckboxLabel(removing)}
        </label>
      )}
      <ul style={{ margin: 0, paddingLeft: 18 }}>
        {rows.map((row) => (
          <li key={row.path}>
            {`${row.name} · ${row.branch}`}
            <div style={{ color: "var(--color-fg-2)" }}>{worktreeNote(row)}</div>
          </li>
        ))}
      </ul>
    </div>
  );
}

function LiveWorkList({ lines }: { lines: readonly string[] }) {
  const { shown, more } = batchNameLines(lines);
  return (
    <div role="group" aria-label="Live work" style={{ margin: "0 0 8px", color: "var(--color-fg-1)" }}>
      <div>{BUSY_WARNING}</div>
      <ul style={{ margin: "4px 0 0", paddingLeft: 18 }}>
        {shown.map((line, index) => (
          <li key={`${index}-${line}`}>{line}</li>
        ))}
      </ul>
      {more > 0 && <div>{`and ${more} more`}</div>}
    </div>
  );
}

function ConfirmShell({ title, body, extra = null, confirmLabel, busy = false, onConfirm, onCancel }: ConfirmShellProps) {
  return (
    <div
      className="ghostmux-modal-backdrop ghostmux-close-confirm"
      style={backdropStyle}
      onClick={(event) => {
        if (event.target === event.currentTarget) onCancel();
      }}
    >
      <div
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={CLOSE_CONFIRM_TITLE_ID}
        aria-describedby={CLOSE_CONFIRM_DESC_ID}
        tabIndex={-1}
        className="ghostmux-modal"
        style={cardStyle}
        onKeyDown={(event) => {
          event.stopPropagation();
          if (event.key === "Escape") {
            event.preventDefault();
            onCancel();
            return;
          }
          if (event.key === "Tab") trapTab(event);
        }}
      >
        <div
          id={CLOSE_CONFIRM_TITLE_ID}
          style={{ fontSize: 14, fontWeight: 600, color: "var(--color-fg-0)" }}
        >
          {title}
        </div>
        <div
          id={CLOSE_CONFIRM_DESC_ID}
          style={{ fontSize: 12, color: "var(--color-fg-2)" }}
        >
          {body}
        </div>
        {extra}
        <div style={{ display: "flex", gap: 8, justifyContent: "flex-end" }}>
          <button type="button" ref={busy ? focusOnMount : undefined} onClick={onCancel} style={buttonStyle}>
            Cancel
          </button>
          <button
            type="button"
            ref={busy ? undefined : focusOnMount}
            onClick={onConfirm}
            style={dangerButtonStyle}
          >
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}

function bodyWithWork(copy: ReactNode, liveWork: readonly string[]): ReactNode {
  return liveWork.length === 0 ? (
    copy
  ) : (
    <>
      <LiveWorkList lines={liveWork} />
      {copy}
    </>
  );
}

function worktreeExtra(worktrees: WorktreeSection | null | undefined): ReactNode {
  return (
    <div aria-live="polite">
      {worktrees && worktrees.rows.length > 0 ? <WorktreeList section={worktrees} /> : null}
    </div>
  );
}

function confirmLabelOf(liveWork: readonly string[], idle: string): string {
  return liveWork.length > 0 ? BUSY_CONFIRM_LABEL : idle;
}

export function CloseWindowConfirm({
  windowNumber,
  name,
  paneCount,
  liveWork = [],
  worktrees = null,
  onConfirm,
  onCancel,
}: CloseWindowConfirmProps) {
  return ConfirmShell({
    title: closeWindowTitle(windowNumber, name),
    body: bodyWithWork(closeWindowBody(paneCount), liveWork),
    extra: worktreeExtra(worktrees),
    confirmLabel: confirmLabelOf(liveWork, "Delete window"),
    busy: liveWork.length > 0,
    onConfirm,
    onCancel,
  });
}

export interface ClosePaneConfirmProps {
  label: string;
  shared: boolean;
  liveWork?: readonly string[];
  onConfirm: () => void;
  onCancel: () => void;
}

export function ClosePaneConfirm({ label, shared, liveWork = [], onConfirm, onCancel }: ClosePaneConfirmProps) {
  const work = shared ? [] : liveWork;
  return ConfirmShell({
    title: closePaneTitle(label),
    body: bodyWithWork(closePaneBody(shared), work),
    confirmLabel: work.length > 0 ? BUSY_CONFIRM_LABEL : shared ? "Close pane" : "Delete pane",
    busy: work.length > 0,
    onConfirm,
    onCancel,
  });
}

export interface CloseWindowsConfirmProps {
  labels: readonly string[];
  previewCount?: number;
  liveWork?: readonly string[];
  worktrees?: WorktreeSection | null;
  onConfirm: () => void;
  onCancel: () => void;
}

export function CloseWindowsConfirm({
  labels,
  previewCount = 0,
  liveWork = [],
  worktrees = null,
  onConfirm,
  onCancel,
}: CloseWindowsConfirmProps) {
  const { shown, more } = batchNameLines(labels);
  return ConfirmShell({
    title: closeWindowsTitle(labels.length, previewCount),
    body: (
        <>
          {liveWork.length > 0 && <LiveWorkList lines={liveWork} />}
          <ul style={{ margin: "0 0 8px", paddingLeft: 18 }}>
            {shown.map((label, index) => (
              <li key={`${index}-${label}`}>{label}</li>
            ))}
          </ul>
          {more > 0 && <div style={{ marginBottom: 8 }}>{`and ${more} more`}</div>}
          {closeWindowsBody()}
        </>
    ),
    extra: worktreeExtra(worktrees),
    confirmLabel: confirmLabelOf(liveWork, closeWindowsLabel(labels.length, previewCount)),
    busy: liveWork.length > 0,
    onConfirm,
    onCancel,
  });
}

export interface CloseWindowConfirmHostProps {
  mux: MuxState;
  windowId: string | null;
  paneLeafId?: string | null;
  batchWindowIds?: ReadonlyArray<string> | null;
  groups: ReadonlyArray<SidebarGroup>;
  sessionStates?: Readonly<Record<string, SessionState | undefined>>;
  gatePanes?: GatePanes;
  worktrees?: WorktreeSection | null;
  onConfirm: () => void;
  onCancel: () => void;
}

type MuxWindow = MuxState["windows"][number];

function windowTargets(
  mux: MuxState,
  windows: readonly MuxWindow[],
  labelOf: (win: MuxWindow) => string,
): LiveWorkTarget[] {
  const plans = planSessionEnds(mux, windows.map((win) => win.id));
  return windows.flatMap((win) => {
    const end = plans.get(win.id)?.end ?? [];
    const label = labelOf(win);
    return end.map((sessionId, index) => ({
      label: end.length > 1 ? `${label}, pane ${index + 1}` : label,
      sessionId,
    }));
  });
}

function paneDialog(
  props: CloseWindowConfirmHostProps,
  leafId: string,
  labelOf: (win: MuxWindow) => string,
  work: LiveWorkInput,
) {
  const { mux, groups, onConfirm, onCancel } = props;
  const plan = planPaneEnd(mux, leafId);
  const owner = mux.windows.find((win) => findLeaf(win.root, leafId) !== null);
  if (!plan || !owner) return null;
  const paneTitle = groups
    .flatMap((group) => group.rows)
    .flatMap((row) => row.panes)
    .find((pane) => pane.leafId === leafId)?.title;
  const label = paneTitle ?? labelOf(owner);
  return (
    <ClosePaneConfirm
      label={label}
      shared={!plan.end}
      liveWork={liveWorkLines([{ label, sessionId: plan.sessionId }], work)}
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}

export function CloseWindowConfirmHost(props: CloseWindowConfirmHostProps) {
  const { mux, windowId, paneLeafId, batchWindowIds, groups, onConfirm, onCancel } = props;
  const work: LiveWorkInput = {
    sessionStates: props.sessionStates ?? {},
    gatePanes: props.gatePanes ?? NO_GATE_PANES,
  };
  const rowLabels = new Map(
    groups.flatMap((group) => group.rows).map((row) => [row.windowId, row.label] as const),
  );
  const labelOf = (id: string, name: string): string => rowLabels.get(id) ?? name;
  const numberedLabel = (w: MuxWindow): string => {
    const number = windowDisplayNumber(groups, w.id);
    const label = labelOf(w.id, w.name);
    return number === null ? label : `${number} · ${label}`;
  };
  if (batchWindowIds && batchWindowIds.length > 0) {
    const closable = planBatchClose(mux, batchWindowIds)
      .closable.map((id) => mux.windows.find((w) => w.id === id))
      .filter((w): w is MuxWindow => w !== undefined);
    const targets = closable.filter((w) => !closesWithoutDialog(mux, w.id));
    if (targets.length === 0) return null;
    return (
      <CloseWindowsConfirm
        labels={targets.map(numberedLabel)}
        previewCount={closable.length - targets.length}
        liveWork={liveWorkLines(windowTargets(mux, targets, numberedLabel), work)}
        worktrees={props.worktrees}
        onConfirm={onConfirm}
        onCancel={onCancel}
      />
    );
  }
  if (paneLeafId != null) return paneDialog(props, paneLeafId, (w) => labelOf(w.id, w.name), work);
  const target = windowId === null ? undefined : mux.windows.find((w) => w.id === windowId);
  if (!target) return null;
  return (
    <CloseWindowConfirm
      windowNumber={windowDisplayNumber(groups, target.id)}
      name={labelOf(target.id, target.name)}
      paneCount={allLeaves(target.root).filter((leaf) => !isUnownedSessionLeaf(leaf)).length}
      liveWork={liveWorkLines(windowTargets(mux, [target], (w) => labelOf(w.id, w.name)), work)}
      worktrees={props.worktrees ?? null}
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}
