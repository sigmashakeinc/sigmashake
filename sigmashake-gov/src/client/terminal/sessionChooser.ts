import {
  compareEmergencyFirst,
  emergencySinceOf,
  oldestEmergencySince,
} from "./emergencyModel";
import type { ProjectBoardClaim, ProjectGateJob } from "./projectIndicator";

export type MoveDir = "up" | "down" | "top" | "bottom";

export interface KillConfirmIdle {
  readonly phase: "idle";
}

export interface KillConfirmPending {
  readonly phase: "pending";
  readonly targetId: string;
}

export interface KillConfirmBatchPending {
  readonly phase: "batch-pending";
  readonly targetIds: readonly string[];
}

export type KillConfirmState =
  | KillConfirmIdle
  | KillConfirmPending
  | KillConfirmBatchPending;

export const KILL_CONFIRM_IDLE: KillConfirmIdle = { phase: "idle" };

export type KillConfirmAction =
  | { readonly type: "none" }
  | { readonly type: "confirmed"; readonly id: string }
  | { readonly type: "confirmed-batch"; readonly ids: readonly string[] }
  | { readonly type: "cancelled" };

export function emptyStateMessage(
  totalCount: number,
  filteredCount: number,
): string | null {
  if (filteredCount > 0) return null;
  return totalCount === 0 ? "No sessions" : "No sessions match the filter";
}

export function moveSelection(
  list: readonly { id: string }[],
  currentId: string | null,
  dir: MoveDir,
): string | null {
  if (list.length === 0) return null;
  if (dir === "top") return idAt(list, 0);
  if (dir === "bottom") return idAt(list, list.length - 1);

  const idx =
    currentId !== null ? list.findIndex((s) => s.id === currentId) : -1;
  return idAt(list, wrapStep(dir, idx, list.length));
}

function idAt(list: readonly { id: string }[], index: number): string | null {
  return list[index]?.id ?? null;
}

function wrapStep(dir: "up" | "down", idx: number, length: number): number {
  if (dir === "up") {
    return idx <= 0 ? length - 1 : idx - 1;
  }
  return idx < 0 || idx >= length - 1 ? 0 : idx + 1;
}

export function selectionAfterKill(
  listAfterKill: readonly { id: string }[],
  killedIdx: number,
): string | null {
  const atSame = listAfterKill[killedIdx];
  if (atSame !== undefined) return atSame.id;
  const preceding = killedIdx > 0 ? listAfterKill[killedIdx - 1] : undefined;
  if (preceding !== undefined) return preceding.id;
  return null;
}

export function killConfirmReducer(
  state: KillConfirmState,
  key: string,
  selectedId: string | null,
): { next: KillConfirmState; action: KillConfirmAction } {
  if (state.phase === "idle") {
    if (key === "x" && selectedId !== null) {
      return {
        next: { phase: "pending", targetId: selectedId },
        action: { type: "none" },
      };
    }
    return { next: state, action: { type: "none" } };
  }

  if (state.phase === "batch-pending") {
    if (key === "y") {
      return {
        next: KILL_CONFIRM_IDLE,
        action: { type: "confirmed-batch", ids: state.targetIds },
      };
    }
    return { next: KILL_CONFIRM_IDLE, action: { type: "cancelled" } };
  }

  if (key === "y") {
    return {
      next: KILL_CONFIRM_IDLE,
      action: { type: "confirmed", id: state.targetId },
    };
  }
  return { next: KILL_CONFIRM_IDLE, action: { type: "cancelled" } };
}

export function freezeBatchTargets(
  selectedIds: ReadonlySet<string>,
  sessions: readonly { id: string }[],
): string[] {
  return sessions.filter((s) => selectedIds.has(s.id)).map((s) => s.id);
}

export function selectAllIds(visible: readonly { id: string }[]): Set<string> {
  return new Set(visible.map((s) => s.id));
}

export function clearSelection(): Set<string> {
  return new Set();
}

export function toggleSelected(
  selectedIds: ReadonlySet<string>,
  id: string,
): Set<string> {
  const next = new Set(selectedIds);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  return next;
}

export interface BatchKillOutcome {
  readonly id: string;
  readonly ok: boolean;
  readonly status: number | null;
  readonly error?: string;
}

export interface BatchKillPartition {
  readonly removedIds: string[];
  readonly skippedIds: string[];
  readonly failedIds: string[];
  readonly failures: { id: string; error: string }[];
}

export function partitionBatchResults(
  outcomes: readonly BatchKillOutcome[],
): BatchKillPartition {
  const removedIds: string[] = [];
  const skippedIds: string[] = [];
  const failedIds: string[] = [];
  const failures: { id: string; error: string }[] = [];

  for (const o of outcomes) {
    if (o.ok) {
      removedIds.push(o.id);
      continue;
    }
    if (o.status === 404) {
      skippedIds.push(o.id);
      continue;
    }
    failedIds.push(o.id);
    failures.push({ id: o.id, error: o.error ?? "Delete failed" });
  }

  return { removedIds, skippedIds, failedIds, failures };
}

export function nextSelectedIdAfterBatch(
  list: readonly { id: string }[],
  removedFromListIds: ReadonlySet<string>,
  currentId: string | null,
): string | null {
  const remaining = list.filter((s) => !removedFromListIds.has(s.id));
  if (currentId !== null && remaining.some((s) => s.id === currentId)) {
    return currentId;
  }
  if (currentId === null) return remaining[0]?.id ?? null;
  const idx = list.findIndex((s) => s.id === currentId);
  return selectionAfterKill(remaining, idx >= 0 ? idx : 0);
}

export function pruneSelection(
  selectedIds: ReadonlySet<string>,
  removedFromListIds: ReadonlySet<string>,
): Set<string> {
  const next = new Set(selectedIds);
  for (const id of removedFromListIds) next.delete(id);
  return next;
}

export const SESSION_DEEP_LINK_ID_PATTERN = /^[A-Za-z0-9_-]{1,64}$/;

export const SHARED_EXEC_SESSION_ID = "desktop-exec";

export interface DeepLinkSessionResult {
  readonly attach: boolean;
  readonly sessionId: string | null;
}

const NO_DEEP_LINK: DeepLinkSessionResult = { attach: false, sessionId: null };

export function resolveSessionDeepLink(
  rawParam: string | null | undefined,
  knownSessionIds: ReadonlySet<string>,
): DeepLinkSessionResult {
  if (!rawParam) return NO_DEEP_LINK;
  if (!SESSION_DEEP_LINK_ID_PATTERN.test(rawParam)) return NO_DEEP_LINK;
  if (rawParam === SHARED_EXEC_SESSION_ID || knownSessionIds.has(rawParam)) {
    return { attach: true, sessionId: rawParam };
  }
  return NO_DEEP_LINK;
}

export function sessionActivityTimestamp(s: {
  updated?: string;
  created: string;
}): string {
  return s.updated || s.created;
}

export function sortSessionsByLastActivity<
  T extends { id?: string; updated?: string; created: string },
>(
  sessions: readonly T[],
  emergencySince?: Readonly<Record<string, number>>,
): T[] {
  const sinceOf = (s: T): number | undefined =>
    s.id === undefined ? undefined : emergencySinceOf(emergencySince, s.id);
  return [...sessions].sort((a, b) => {
    const e = compareEmergencyFirst(sinceOf(a), sinceOf(b));
    if (e !== 0) return e;
    const ta = Date.parse(sessionActivityTimestamp(a));
    const tb = Date.parse(sessionActivityTimestamp(b));
    const na = Number.isFinite(ta) ? ta : 0;
    const nb = Number.isFinite(tb) ? tb : 0;
    return nb - na;
  });
}

export type SessionAttachDecision =
  | { readonly kind: "hydrate-workspace"; readonly workspaceId: string }
  | { readonly kind: "new-window"; readonly sessionId: string };

export function resolveSessionAttach(
  sessionId: string,
  workspaceId: string | null | undefined,
): SessionAttachDecision {
  if (workspaceId) {
    return { kind: "hydrate-workspace", workspaceId };
  }
  return { kind: "new-window", sessionId };
}

export type AttachWindowDecision = "already-hosted" | "open-new-window";

export function resolveAttachWindow(
  sessionId: string,
  hostedIds: ReadonlySet<string>,
): AttachWindowDecision {
  return hostedIds.has(sessionId) ? "already-hosted" : "open-new-window";
}

export type ChooseTreeKind = "window" | "pane" | "session";

export type ChoosePaneStatus = "needs-input" | "busy" | "idle";

export type TextRange = readonly [number, number];

export interface ChooseTreePane {
  id: string;
  sessionId: string;
  title: string;
  sessionTitle: string;
  cwd: string;
  agent: string;
  status: ChoosePaneStatus;
  governed: boolean;
  focused: boolean;
}

export interface ChooseTreeWindow {
  id: string;
  name: string;
  index: number;
  current: boolean;
  activeSessionId: string;
  panes: readonly ChooseTreePane[];
  emergencySince?: number;
}

export interface ChooseTreeDetached {
  sessionId: string;
  title: string;
  cwd: string;
  agent: string;
  status: ChoosePaneStatus;
  governed: boolean;
  emergencySince?: number;
}

export interface ChooseTreeModel {
  windows: readonly ChooseTreeWindow[];
  detached: readonly ChooseTreeDetached[];
}

export interface ChooseTreeNode {
  id: string;
  kind: ChooseTreeKind;
  sessionId: string;
  windowId?: string;
  paneId?: string;
  label: string;
  depth: number;
  expandable: boolean;
  expanded: boolean;
  parentId: string | null;
  index: number;
  current: boolean;
  agent: string;
  cwd: string;
  status: ChoosePaneStatus;
  governed: boolean;
  labelRanges: readonly TextRange[];
  cwdRanges: readonly TextRange[];
  groupStart: boolean;
}

export type ChooseTreeHorizontalDir =
  | "left"
  | "right"
  | "expand"
  | "collapse";

export const DETACHED_GROUP_LABEL = "Detached sessions";

export function chooseTreeWindowRowId(windowId: string): string {
  return `w:${windowId}`;
}

export function chooseTreePaneRowId(windowId: string, paneId: string): string {
  return `p:${windowId}:${paneId}`;
}

export function parseChooseTreeRowId(id: string): {
  kind: ChooseTreeKind;
  sessionId?: string;
  windowId?: string;
  paneId?: string;
} {
  if (id.startsWith("w:") && id.length > 2) {
    return { kind: "window", windowId: id.slice(2) };
  }
  if (id.startsWith("p:")) {
    const rest = id.slice(2);
    const sep = rest.indexOf(":");
    if (sep > 0 && sep < rest.length - 1) {
      return {
        kind: "pane",
        windowId: rest.slice(0, sep),
        paneId: rest.slice(sep + 1),
      };
    }
  }
  return { kind: "session", sessionId: id };
}

export function paneStatus(
  reason: "needs-response" | "finished" | "none",
  state: "working" | "awaiting" | "dead" | "idle" | undefined,
): ChoosePaneStatus {
  if (reason === "needs-response") return "needs-input";
  if (state === "working") return "busy";
  return "idle";
}

const STATUS_RANK: Record<ChoosePaneStatus, number> = {
  "needs-input": 2,
  busy: 1,
  idle: 0,
};

export function mostUrgentStatus(
  statuses: readonly ChoosePaneStatus[],
): ChoosePaneStatus {
  let best: ChoosePaneStatus = "idle";
  for (const s of statuses) {
    if (STATUS_RANK[s] > STATUS_RANK[best]) best = s;
  }
  return best;
}

export function statusLabel(status: ChoosePaneStatus): string {
  return status === "needs-input" ? "needs input" : status;
}

export function shortCwd(cwd: string): string {
  if (cwd === "") return "";
  const home = /^\/(?:home|Users)\/[^/]+(?=\/|$)/.exec(cwd);
  const normal = home ? `~${cwd.slice(home[0].length)}` : cwd;
  const parts = normal.split("/").filter((p) => p !== "");
  if (parts.length <= 3) return normal === "/" ? "/" : normal;
  return `…/${parts.slice(-2).join("/")}`;
}

export interface ChooseTreeMuxWindow {
  id: string;
  name: string;
  focusedLeafId: string;
  panes: readonly { id: string; title: string; sessionId: string }[];
}

export interface ChooseTreeSessionLike {
  id: string;
  title?: string;
  cwd?: string;
  agent?: string;
  liveAgent?: string;
  governed?: boolean;
}

function emergencyField(since: number | undefined): { emergencySince?: number } {
  return since === undefined ? {} : { emergencySince: since };
}

function byEmergencyFirst(
  a: { emergencySince?: number },
  b: { emergencySince?: number },
): number {
  return compareEmergencyFirst(a.emergencySince, b.emergencySince);
}

function buildDetachedSessions(
  sessions: readonly ChooseTreeSessionLike[],
  statusOf: (id: string) => ChoosePaneStatus,
  emergencySinceBySessionId: Readonly<Record<string, number>>,
): ChooseTreeDetached[] {
  return sessions.map(
    (s): ChooseTreeDetached => ({
      sessionId: s.id,
      title: s.title || s.id,
      cwd: s.cwd ?? "",
      agent: s.agent || s.liveAgent || "",
      status: statusOf(s.id),
      governed: s.governed ?? true,
      ...emergencyField(emergencySinceOf(emergencySinceBySessionId, s.id)),
    }),
  );
}

function paneSessionFields(
  s: ChooseTreeSessionLike | undefined,
): Pick<ChooseTreePane, "cwd" | "agent" | "governed"> {
  return {
    cwd: s?.cwd ?? "",
    agent: s?.agent || s?.liveAgent || "",
    governed: s?.governed ?? true,
  };
}

function buildTreePane(
  p: ChooseTreeMuxWindow["panes"][number],
  focusedLeafId: ChooseTreeMuxWindow["focusedLeafId"],
  s: ChooseTreeSessionLike | undefined,
  status: ChoosePaneStatus,
): ChooseTreePane {
  const sessionTitle = s?.title || p.sessionId;
  return {
    id: p.id,
    sessionId: p.sessionId,
    title: p.title || sessionTitle,
    sessionTitle,
    ...paneSessionFields(s),
    status,
    focused: p.id === focusedLeafId,
  };
}

export function buildChooseTreeModel(
  sessions: readonly ChooseTreeSessionLike[],
  windows: readonly ChooseTreeMuxWindow[],
  activeWindowId: string | null,
  statusBySessionId: Readonly<Record<string, ChoosePaneStatus>> = {},
  emergencySinceBySessionId: Readonly<Record<string, number>> = {},
): ChooseTreeModel {
  const byId = new Map(sessions.map((s) => [s.id, s]));
  const statusOf = (id: string): ChoosePaneStatus =>
    statusBySessionId[id] ?? "idle";
  const hosted = new Set<string>();

  const outWindows = windows.map((win, i): ChooseTreeWindow => {
    const panes = win.panes.map((p): ChooseTreePane => {
      hosted.add(p.sessionId);
      return buildTreePane(p, win.focusedLeafId, byId.get(p.sessionId), statusOf(p.sessionId));
    });
    const focused = panes.find((p) => p.focused) ?? panes[0];
    const since = oldestEmergencySince(
      emergencySinceBySessionId,
      panes.map((p) => p.sessionId),
    );
    return {
      id: win.id,
      name: win.name,
      index: i + 1,
      current: win.id === activeWindowId,
      activeSessionId: focused?.sessionId ?? "",
      panes,
      ...emergencyField(since),
    };
  });

  const detached = buildDetachedSessions(
    sessions.filter((s) => !hosted.has(s.id)),
    statusOf,
    emergencySinceBySessionId,
  );

  outWindows.sort(byEmergencyFirst);
  detached.sort(byEmergencyFirst);

  return { windows: outWindows, detached };
}

export interface FuzzyMatch {
  score: number;
  ranges: readonly TextRange[];
}

function foldChar(c: string): string {
  return c.toLowerCase();
}

function isWordBoundary(text: string, i: number): boolean {
  if (i === 0) return true;
  const prev = text.charAt(i - 1);
  const cur = text.charAt(i);
  if (!/[A-Za-z0-9]/.test(prev)) return true;
  return prev === prev.toLowerCase() && cur !== cur.toLowerCase();
}

function matchesAt(text: string, q: string, at: number): boolean {
  if (at + q.length > text.length) return false;
  for (let k = 0; k < q.length; k++) {
    if (foldChar(text.charAt(at + k)) !== foldChar(q.charAt(k))) return false;
  }
  return true;
}

export function compactQuery(query: string): string {
  return query.replace(/\s+/g, "");
}

export function fuzzyMatch(query: string, text: string): FuzzyMatch | null {
  const q = compactQuery(query);
  if (q === "") return { score: 0, ranges: [] };
  if (q.length > text.length) return null;

  if (matchesAt(text, q, 0)) {
    return {
      score: 3000 - Math.min(text.length - q.length, 400),
      ranges: [[0, q.length]],
    };
  }
  const boundary = findBoundaryRun(text, q);
  if (boundary !== null) {
    return {
      score: 2000 - Math.min(boundary, 400),
      ranges: [[boundary, boundary + q.length]],
    };
  }
  return subsequenceMatch(q, text);
}

function findBoundaryRun(text: string, q: string): number | null {
  for (let i = 1; i + q.length <= text.length; i++) {
    if (isWordBoundary(text, i) && matchesAt(text, q, i)) return i;
  }
  return null;
}

function findSubsequenceHits(q: string, text: string): number[] | null {
  const hits: number[] = [];
  let from = 0;
  for (let k = 0; k < q.length; k++) {
    const want = foldChar(q.charAt(k));
    let found = -1;
    for (let j = from; j < text.length; j++) {
      if (foldChar(text.charAt(j)) === want) {
        found = j;
        break;
      }
    }
    if (found < 0) return null;
    hits.push(found);
    from = found + 1;
  }
  return hits;
}

function subsequenceMatch(q: string, text: string): FuzzyMatch | null {
  const hits = findSubsequenceHits(q, text);
  if (hits === null) return null;
  const first = hits[0] ?? 0;
  const last = hits[hits.length - 1] ?? first;
  const gaps = last - first + 1 - q.length;
  const ranges: Array<[number, number]> = [];
  for (const h of hits) {
    const tail = ranges[ranges.length - 1];
    if (tail !== undefined && tail[1] === h) tail[1] = h + 1;
    else ranges.push([h, h + 1]);
  }
  return { score: 1000 - Math.min(gaps * 5 + first, 800), ranges };
}

export function highlightRanges(query: string, text: string): readonly TextRange[] {
  return fuzzyMatch(query, text)?.ranges ?? [];
}

export interface HighlightSegment {
  readonly text: string;
  readonly hit: boolean;
}

export function highlightSegments(
  text: string,
  ranges: readonly TextRange[],
): HighlightSegment[] {
  const out: HighlightSegment[] = [];
  let at = 0;
  for (const [start, end] of ranges) {
    const s = Math.max(at, Math.min(start, text.length));
    const e = Math.max(s, Math.min(end, text.length));
    if (s > at) out.push({ text: text.slice(at, s), hit: false });
    if (e > s) out.push({ text: text.slice(s, e), hit: true });
    at = e;
  }
  if (at < text.length) out.push({ text: text.slice(at), hit: false });
  return out;
}

export interface MatchedPane {
  readonly pane: ChooseTreePane;
  readonly labelRanges: readonly TextRange[];
  readonly cwdRanges: readonly TextRange[];
  readonly score: number;
}

export interface MatchedWindow {
  readonly window: ChooseTreeWindow;
  readonly nameRanges: readonly TextRange[];
  readonly panes: readonly MatchedPane[];
  readonly score: number;
}

export interface MatchedDetached {
  readonly session: ChooseTreeDetached;
  readonly labelRanges: readonly TextRange[];
  readonly cwdRanges: readonly TextRange[];
  readonly score: number;
}

export interface FilteredChooseTree {
  readonly windows: readonly MatchedWindow[];
  readonly detached: readonly MatchedDetached[];
}

export function windowDisplayName(win: ChooseTreeWindow): string {
  return win.name || `window ${win.index}`;
}

const INDIRECT_PENALTY = 250;

function matchPane(query: string, pane: ChooseTreePane): MatchedPane | null {
  const label = fuzzyMatch(query, pane.title);
  const session = pane.sessionTitle !== pane.title ? fuzzyMatch(query, pane.sessionTitle) : null;
  const cwd = fuzzyMatch(query, pane.cwd);
  const scores = [
    label?.score,
    session?.score,
    cwd === null ? undefined : cwd.score - INDIRECT_PENALTY,
  ].filter((n): n is number => n !== undefined);
  if (scores.length === 0) return null;
  return {
    pane,
    labelRanges: label?.ranges ?? [],
    cwdRanges: highlightRanges(query, shortCwd(pane.cwd)),
    score: Math.max(...scores),
  };
}

function filterDetached(
  sessions: readonly ChooseTreeDetached[],
  query: string,
): MatchedDetached[] {
  const detached: MatchedDetached[] = [];
  for (const session of sessions) {
    const label = fuzzyMatch(query, session.title);
    const cwd = fuzzyMatch(query, session.cwd);
    const scores = [
      label?.score,
      cwd === null ? undefined : cwd.score - INDIRECT_PENALTY,
    ].filter((n): n is number => n !== undefined);
    if (scores.length === 0) continue;
    detached.push({
      session,
      labelRanges: label?.ranges ?? [],
      cwdRanges: highlightRanges(query, shortCwd(session.cwd)),
      score: Math.max(...scores),
    });
  }
  detached.sort(
    (a, b) =>
      compareEmergencyFirst(a.session.emergencySince, b.session.emergencySince) ||
      b.score - a.score,
  );
  return detached;
}

export function filterChooseTree(
  model: ChooseTreeModel,
  query: string,
): FilteredChooseTree {
  if (compactQuery(query) === "") {
    return {
      windows: model.windows.map((window) => ({
        window,
        nameRanges: [],
        panes: window.panes.map((pane) => ({
          pane,
          labelRanges: [],
          cwdRanges: [],
          score: 0,
        })),
        score: 0,
      })),
      detached: model.detached.map((session) => ({
        session,
        labelRanges: [],
        cwdRanges: [],
        score: 0,
      })),
    };
  }

  const windows: MatchedWindow[] = [];
  for (const window of model.windows) {
    const name = fuzzyMatch(query, windowDisplayName(window));
    const panes = window.panes
      .map((p) => matchPane(query, p))
      .filter((p): p is MatchedPane => p !== null);
    if (name === null && panes.length === 0) continue;
    const paneBest = Math.max(...panes.map((p) => p.score - INDIRECT_PENALTY));
    windows.push({
      window,
      nameRanges: name?.ranges ?? [],
      panes,
      score: Math.max(name?.score ?? -Infinity, panes.length > 0 ? paneBest : -Infinity),
    });
  }
  windows.sort(
    (a, b) =>
      compareEmergencyFirst(a.window.emergencySince, b.window.emergencySince) ||
      b.score - a.score,
  );

  return { windows, detached: filterDetached(model.detached, query) };
}

export function expandAllWindows(model: ChooseTreeModel): Set<string> {
  const ids = new Set<string>();
  for (const win of model.windows) {
    if (win.panes.length > 0) ids.add(chooseTreeWindowRowId(win.id));
  }
  return ids;
}

export function flattenChooseTree(
  model: ChooseTreeModel,
  expanded: ReadonlySet<string>,
  query = "",
): ChooseTreeNode[] {
  const filtering = compactQuery(query) !== "";
  const view = filterChooseTree(model, query);
  const out: ChooseTreeNode[] = [];

  for (const mw of view.windows) {
    const win = mw.window;
    const rowId = chooseTreeWindowRowId(win.id);
    const expandable = mw.panes.length > 0;
    const isExpanded = expandable && (filtering || expanded.has(rowId));
    out.push({
      id: rowId,
      kind: "window",
      sessionId: win.activeSessionId,
      windowId: win.id,
      label: windowDisplayName(win),
      depth: 0,
      expandable,
      expanded: isExpanded,
      parentId: null,
      index: win.index,
      current: win.current,
      agent: "",
      cwd: "",
      status: mostUrgentStatus(win.panes.map((p) => p.status)),
      governed: true,
      labelRanges: mw.nameRanges,
      cwdRanges: [],
      groupStart: false,
    });
    if (!isExpanded) continue;
    for (const mp of mw.panes) {
      out.push({
        id: chooseTreePaneRowId(win.id, mp.pane.id),
        kind: "pane",
        sessionId: mp.pane.sessionId,
        windowId: win.id,
        paneId: mp.pane.id,
        label: mp.pane.title,
        depth: 1,
        expandable: false,
        expanded: false,
        parentId: rowId,
        index: 0,
        current: false,
        agent: mp.pane.agent,
        cwd: shortCwd(mp.pane.cwd),
        status: mp.pane.status,
        governed: mp.pane.governed,
        labelRanges: mp.labelRanges,
        cwdRanges: mp.cwdRanges,
        groupStart: false,
      });
    }
  }

  view.detached.forEach((md, i) => {
    out.push({
      id: md.session.sessionId,
      kind: "session",
      sessionId: md.session.sessionId,
      label: md.session.title,
      depth: 0,
      expandable: false,
      expanded: false,
      parentId: null,
      index: 0,
      current: false,
      agent: md.session.agent,
      cwd: shortCwd(md.session.cwd),
      status: md.session.status,
      governed: md.session.governed,
      labelRanges: md.labelRanges,
      cwdRanges: md.cwdRanges,
      groupStart: i === 0,
    });
  });
  return out;
}

export function flattenFindWindows(
  model: ChooseTreeModel,
  query: string,
): ChooseTreeNode[] {
  const hits: Array<{
    node: ChooseTreeNode;
    score: number;
    emergencySince: number | undefined;
  }> = [];
  for (const win of model.windows) {
    const label = windowDisplayName(win);
    const match = fuzzyMatch(query, label);
    if (match === null) continue;
    hits.push({
      score: match.score,
      emergencySince: win.emergencySince,
      node: {
        id: chooseTreeWindowRowId(win.id),
        kind: "window",
        sessionId: win.activeSessionId,
        windowId: win.id,
        label,
        depth: 0,
        expandable: false,
        expanded: false,
        parentId: null,
        index: win.index,
        current: win.current,
        agent: "",
        cwd: "",
        status: mostUrgentStatus(win.panes.map((p) => p.status)),
        governed: true,
        labelRanges: match.ranges,
        cwdRanges: [],
        groupStart: false,
      },
    });
  }
  hits.sort(
    (a, b) =>
      compareEmergencyFirst(a.emergencySince, b.emergencySince) || b.score - a.score,
  );
  return hits.map((h) => h.node);
}

export function toggleExpanded(
  expanded: ReadonlySet<string>,
  id: string,
): Set<string> {
  const next = new Set(expanded);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  return next;
}

export function expandIds(
  expanded: ReadonlySet<string>,
  id: string,
): Set<string> {
  const next = new Set(expanded);
  next.add(id);
  return next;
}

export function collapseIds(
  expanded: ReadonlySet<string>,
  id: string,
): Set<string> {
  const next = new Set(expanded);
  next.delete(id);
  return next;
}

type HorizontalResult = { selectedId: string | null; expanded: Set<string> };

function horizontalExpand(
  visible: readonly ChooseTreeNode[],
  node: ChooseTreeNode,
  expanded: ReadonlySet<string>,
  dir: ChooseTreeHorizontalDir,
): HorizontalResult {
  const selectedId = node.id;
  if (node.expandable && !expanded.has(node.id)) {
    return { selectedId, expanded: expandIds(expanded, node.id) };
  }
  if (dir === "right" && node.expandable && expanded.has(node.id)) {
    const child = visible.find((n) => n.parentId === node.id);
    if (child) {
      return { selectedId: child.id, expanded: new Set(expanded) };
    }
  }
  return { selectedId, expanded: new Set(expanded) };
}

function horizontalCollapse(
  node: ChooseTreeNode,
  expanded: ReadonlySet<string>,
  dir: ChooseTreeHorizontalDir,
): HorizontalResult {
  const selectedId = node.id;
  if (expanded.has(node.id)) {
    return { selectedId, expanded: collapseIds(expanded, node.id) };
  }
  if (dir === "left" && node.parentId !== null) {
    return { selectedId: node.parentId, expanded: new Set(expanded) };
  }
  return { selectedId, expanded: new Set(expanded) };
}

export function chooseTreeHorizontal(
  visible: readonly ChooseTreeNode[],
  selectedId: string | null,
  expanded: ReadonlySet<string>,
  dir: ChooseTreeHorizontalDir,
): { selectedId: string | null; expanded: Set<string> } {
  const node =
    selectedId !== null
      ? visible.find((n) => n.id === selectedId)
      : undefined;
  if (!node || selectedId === null) {
    return { selectedId, expanded: new Set(expanded) };
  }

  if (dir === "expand" || dir === "right") {
    return horizontalExpand(visible, node, expanded, dir);
  }

  return horizontalCollapse(node, expanded, dir);
}

export function canCloseTreeWindow(muxWindowCount: number): boolean {
  return muxWindowCount > 1;
}

export function chooseTreeKillTarget(node: ChooseTreeNode): {
  kind: ChooseTreeKind;
  sessionId: string;
  windowId?: string;
  paneId?: string;
} {
  if (node.kind === "session") {
    return { kind: "session", sessionId: node.sessionId };
  }
  if (node.kind === "window") {
    return {
      kind: "window",
      sessionId: node.sessionId,
      ...(node.windowId !== undefined ? { windowId: node.windowId } : {}),
    };
  }
  return {
    kind: "pane",
    sessionId: node.sessionId,
    ...(node.windowId !== undefined ? { windowId: node.windowId } : {}),
    ...(node.paneId !== undefined ? { paneId: node.paneId } : {}),
  };
}

export function chooseTreePreviewSessionId(
  rowId: string,
  model: ChooseTreeModel,
): string | null {
  const row = parseChooseTreeRowId(rowId);
  if (row.kind === "session") return row.sessionId ?? null;
  const win = model.windows.find((w) => w.id === row.windowId);
  if (!win) return null;
  if (row.kind === "pane") {
    return win.panes.find((p) => p.id === row.paneId)?.sessionId ?? null;
  }
  return win.activeSessionId || win.panes[0]?.sessionId || null;
}

export type ChooseTreeActivation =
  | {
      readonly kind: "select";
      readonly windowId: string;
      readonly paneId: string | null;
    }
  | { readonly kind: "attach"; readonly sessionId: string };

export function resolveChooseTreeActivation(
  node: ChooseTreeNode,
): ChooseTreeActivation {
  if (node.kind === "window" && node.windowId !== undefined) {
    return { kind: "select", windowId: node.windowId, paneId: null };
  }
  if (
    node.kind === "pane" &&
    node.windowId !== undefined &&
    node.paneId !== undefined
  ) {
    return { kind: "select", windowId: node.windowId, paneId: node.paneId };
  }
  return { kind: "attach", sessionId: node.sessionId };
}

export function chooseTreeInitialState(
  model: ChooseTreeModel,
): { expanded: Set<string>; selectedId: string | null } {
  const expanded = expandAllWindows(model);
  const current = model.windows.find((w) => w.current);
  const selectedId =
    current !== undefined
      ? chooseTreeWindowRowId(current.id)
      : (flattenChooseTree(model, expanded)[0]?.id ?? null);
  return { expanded, selectedId };
}

export function noMatchMessage(query: string): string {
  return `No windows match '${query}'`;
}

export function searchKeyResult(
  query: string,
  key: string,
  mods: { ctrl?: boolean; alt?: boolean; meta?: boolean } = {},
): { handled: boolean; query: string } {
  if (mods.ctrl === true || mods.alt === true || mods.meta === true) {
    return { handled: false, query };
  }
  if (key === "Backspace") {
    return { handled: true, query: query.slice(0, -1) };
  }
  if (key.length === 1) {
    return { handled: true, query: query + key };
  }
  return { handled: false, query };
}

export function escapeAction(query: string): "clear-query" | "close" {
  return query === "" ? "close" : "clear-query";
}

const CHOOSER_PREVIEW_SELECTOR = ".ghostmux-chooser-preview";

export function chooserFocusShouldReturn(
  target: unknown,
  card: unknown,
): boolean {
  if (typeof target !== "object" || target === null) return false;
  if (target === card) return true;
  const closest = (target as { closest?: (selector: string) => unknown })
    .closest;
  return (
    typeof closest === "function" &&
    closest.call(target, CHOOSER_PREVIEW_SELECTOR) !== null
  );
}

export const PREVIEW_RETARGET_DEBOUNCE_MS = 150;

export function previewScale(
  box: { readonly width: number; readonly height: number },
  natural: { readonly width: number; readonly height: number },
): number | null {
  const ok = (n: number): boolean => Number.isFinite(n) && n > 0;
  if (!ok(box.width) || !ok(box.height) || !ok(natural.width) || !ok(natural.height)) {
    return null;
  }
  return Math.min(1, box.width / natural.width, box.height / natural.height);
}

export interface PreviewPlacement {
  readonly scale: number;
  readonly x: number;
  readonly y: number;
}

export function previewPlacement(
  box: { readonly width: number; readonly height: number },
  natural: { readonly width: number; readonly height: number },
): PreviewPlacement | null {
  const scale = previewScale(box, natural);
  if (scale === null) return null;
  return {
    scale,
    x: (box.width - natural.width * scale) / 2,
    y: (box.height - natural.height * scale) / 2,
  };
}

export function previewUsesLiveAttach(
  sessionId: string,
  sessions: readonly { id: string; dormant?: boolean }[],
): boolean {
  return sessions.find((s) => s.id === sessionId)?.dormant !== true;
}

export interface RetargetDebouncer {
  target(id: string | null): void;
  cancel(): void;
}

export function createRetargetDebouncer(opts: {
  delayMs: number;
  onCommit: (id: string | null) => void;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (handle: unknown) => void;
}): RetargetDebouncer {
  let committed: string | null | undefined;
  let pending: string | null | undefined;
  let handle: unknown = null;

  const clear = (): void => {
    if (handle !== null) opts.clearTimer(handle);
    handle = null;
    pending = undefined;
  };

  return {
    target(id) {
      if (id === pending) return;
      if (pending === undefined && id === committed) return;
      clear();
      if (id === committed) return;
      if (id === null) {
        committed = null;
        opts.onCommit(null);
        return;
      }
      pending = id;
      handle = opts.setTimer(() => {
        handle = null;
        pending = undefined;
        committed = id;
        opts.onCommit(id);
      }, opts.delayMs);
    },
    cancel: clear,
  };
}

export interface ChooserGateEvent {
  target: unknown;
  preventDefault(): void;
  stopPropagation(): void;
}

export const CHOOSER_DIALOG_SELECTOR = '[data-ghostmux-chooser="true"]';

function isInsideChooser(target: unknown): boolean {
  if (typeof target !== "object" || target === null) return false;
  const closest = (target as { closest?: (selector: string) => unknown }).closest;
  return typeof closest === "function" && closest.call(target, CHOOSER_DIALOG_SELECTOR) !== null;
}

export function chooserKeyGate(evt: ChooserGateEvent): void {
  if (isInsideChooser(evt.target)) return;
  evt.preventDefault();
  evt.stopPropagation();
}

export type BridgeState = "active" | "ended";

export interface BridgeSessionRow {
  readonly id: string;
  readonly title?: string;
  readonly dormant?: boolean;
  readonly recovering?: boolean;
  readonly ownerWorkspaceId?: string;
  readonly bridge?: { readonly state?: string };
}

export type BridgeScopeFn = (row: BridgeSessionRow) => boolean;

export interface BridgeScope {
  readonly id: string | null;
  readonly dir: string;
  readonly known: boolean;
}

export const UNKNOWN_BRIDGE_SCOPE: BridgeScope = { id: null, dir: "", known: false };

export function resolveBridgeScope(scope: BridgeScope, activeWorkspaceId: string | null): BridgeScope {
  if (scope.id === activeWorkspaceId) return scope;
  return { id: activeWorkspaceId, dir: "", known: false };
}

export function bridgeRowInScope(row: BridgeSessionRow, scope: BridgeScope): boolean {
  const owner = row.ownerWorkspaceId ?? "";
  if (owner !== "") return owner === scope.id;
  return scope.known && scope.dir === "";
}

export interface BridgeWindowPlan {
  readonly open: string[];
  readonly close: string[];
}

function bridgeStateOf(row: BridgeSessionRow): BridgeState | undefined {
  const state = row.bridge?.state;
  return state === "active" || state === "ended" ? state : undefined;
}

export type BridgeAutoState = "placed" | "closed" | "manual";

export type BridgeAutoMap = ReadonlyMap<string, BridgeAutoState>;

const BRIDGE_AUTO_RANK: Record<BridgeAutoState, number> = { placed: 1, closed: 2, manual: 3 };

function isBridgeAutoState(value: unknown): value is BridgeAutoState {
  return value === "placed" || value === "closed" || value === "manual";
}

function maxBridgeAutoState(
  a: BridgeAutoState | undefined,
  b: BridgeAutoState | undefined,
): BridgeAutoState | undefined {
  if (a === undefined) return b;
  if (b === undefined) return a;
  return BRIDGE_AUTO_RANK[a] >= BRIDGE_AUTO_RANK[b] ? a : b;
}

export function mergeBridgeAuto(...maps: readonly BridgeAutoMap[]): Map<string, BridgeAutoState> {
  const out = new Map<string, BridgeAutoState>();
  for (const map of maps) {
    for (const [id, state] of map) {
      const next = maxBridgeAutoState(out.get(id), state);
      if (next !== undefined) out.set(id, next);
    }
  }
  return out;
}

export function planBridgeWindows(
  rows: readonly BridgeSessionRow[],
  hostedIds: ReadonlySet<string>,
  auto: BridgeAutoMap,
  prevBridgeState: ReadonlyMap<string, BridgeState>,
  listLoaded = true,
  inScope: BridgeScopeFn = () => true,
): BridgeWindowPlan {
  const open = newOnceList();
  const close = newOnceList();
  const ctx: BridgePlanContext = { hostedIds, auto, prevBridgeState, inScope };
  for (const row of rows) planBridgeRow(row, ctx, open, close);
  if (listLoaded) planVanishedBridgeIds(rows, ctx, close);
  return { open: open.ids, close: close.ids };
}

interface BridgePlanContext {
  readonly hostedIds: ReadonlySet<string>;
  readonly auto: BridgeAutoMap;
  readonly prevBridgeState: ReadonlyMap<string, BridgeState>;
  readonly inScope: BridgeScopeFn;
}

interface OnceList {
  readonly seen: Set<string>;
  readonly ids: string[];
}

function newOnceList(): OnceList {
  return { seen: new Set<string>(), ids: [] };
}

function addOnce(list: OnceList, id: string): void {
  if (list.seen.has(id)) return;
  list.seen.add(id);
  list.ids.push(id);
}

function canOpenBridgeRow(
  row: BridgeSessionRow,
  hosted: boolean,
  mark: BridgeAutoState | undefined,
  inScope: BridgeScopeFn,
): boolean {
  return row.dormant !== true && !hosted && mark === undefined && inScope(row);
}

function canCloseEndedBridgeRow(
  hosted: boolean,
  mark: BridgeAutoState | undefined,
  prevState: BridgeState | undefined,
): boolean {
  return hosted && (mark === "placed" || mark === "closed") && prevState === "active";
}

function canCloseVanishedBridgeId(hosted: boolean, mark: BridgeAutoState | undefined): boolean {
  return hosted && (mark === "placed" || mark === "closed");
}

function planBridgeRow(row: BridgeSessionRow, ctx: BridgePlanContext, open: OnceList, close: OnceList): void {
  const state = bridgeStateOf(row);
  if (state === undefined) return;
  const hosted = ctx.hostedIds.has(row.id);
  const mark = ctx.auto.get(row.id);
  if (state === "active") {
    if (canOpenBridgeRow(row, hosted, mark, ctx.inScope)) addOnce(open, row.id);
    return;
  }
  if (row.dormant === true || row.recovering === true) return;
  if (canCloseEndedBridgeRow(hosted, mark, ctx.prevBridgeState.get(row.id))) addOnce(close, row.id);
}

function planVanishedBridgeIds(
  rows: readonly BridgeSessionRow[],
  ctx: BridgePlanContext,
  close: OnceList,
): void {
  const rowIds = new Set(rows.map((row) => row.id));
  for (const [id, mark] of ctx.auto) {
    if (rowIds.has(id)) continue;
    if (canCloseVanishedBridgeId(ctx.hostedIds.has(id), mark)) addOnce(close, id);
  }
}

export function bridgeRemovedIds(
  close: readonly string[],
  hostedBefore: ReadonlySet<string>,
  hostedAfter: ReadonlySet<string>,
): string[] {
  return close.filter((id) => hostedBefore.has(id) && !hostedAfter.has(id));
}

export function applyBridgePlan(
  auto: BridgeAutoMap,
  plan: BridgeWindowPlan,
  removedIds: readonly string[],
): Map<string, BridgeAutoState> {
  const next = new Map(auto);
  for (const id of plan.open) next.set(id, maxBridgeAutoState(next.get(id), "placed") ?? "placed");
  for (const id of removedIds) next.set(id, maxBridgeAutoState(next.get(id), "closed") ?? "closed");
  return next;
}

export function markBridgeManual(
  auto: BridgeAutoMap,
  id: string,
  row: BridgeSessionRow | undefined,
): Map<string, BridgeAutoState> {
  const next = new Map(auto);
  const mark = auto.get(id);
  const ended = row !== undefined && bridgeStateOf(row) === "ended";
  if (ended || mark === "placed" || mark === "closed") {
    next.set(id, maxBridgeAutoState(mark, "manual") ?? "manual");
  }
  return next;
}

export function markBridgeUserClosed(
  auto: BridgeAutoMap,
  ids: Iterable<string>,
): Map<string, BridgeAutoState> {
  const next = new Map(auto);
  for (const id of ids) next.set(id, "manual");
  return next;
}

export function bridgeStateMap(
  rows: readonly BridgeSessionRow[],
): Map<string, BridgeState> {
  const out = new Map<string, BridgeState>();
  for (const row of rows) {
    const state = bridgeStateOf(row);
    if (state !== undefined) out.set(row.id, state);
  }
  return out;
}

export function nextBridgePrevState(
  rows: readonly BridgeSessionRow[],
  prev: ReadonlyMap<string, BridgeState>,
  plan: BridgeWindowPlan,
  removedIds: readonly string[],
): Map<string, BridgeState> {
  const out = bridgeStateMap(rows);
  const removed = new Set(removedIds);
  for (const id of plan.close) {
    if (!removed.has(id) && prev.get(id) === "active") out.set(id, "active");
  }
  return out;
}

export function pruneBridgeAuto(
  auto: BridgeAutoMap,
  rows: readonly { readonly id: string }[],
  keep: ReadonlySet<string> = new Set(),
): Map<string, BridgeAutoState> {
  const live = new Set(rows.map((row) => row.id));
  return new Map([...auto].filter(([id]) => live.has(id) || keep.has(id)));
}

export const BRIDGE_LAYOUT_KEY = "bridgeAuto";

export function readBridgeAuto(layout: unknown): Map<string, BridgeAutoState> {
  if (typeof layout !== "object" || layout === null) return new Map();
  return readStoredBridgeAuto(layout as Record<string, unknown>);
}

function readStoredBridgeAuto(blob: Record<string, unknown>): Map<string, BridgeAutoState> {
  const out = new Map<string, BridgeAutoState>();
  const stored = blob[BRIDGE_LAYOUT_KEY];
  if (typeof stored !== "object" || stored === null || Array.isArray(stored)) return out;
  for (const [id, state] of Object.entries(stored)) {
    if (isBridgeAutoState(state)) out.set(id, state);
  }
  return out;
}

export function withBridgeAuto(layout: object, auto: BridgeAutoMap): object {
  if (auto.size === 0) return layout;
  const record: Record<string, BridgeAutoState> = {};
  for (const [id, state] of [...auto].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) {
    record[id] = state;
  }
  return { ...layout, [BRIDGE_LAYOUT_KEY]: record };
}

export interface SessionsProjectionRow {
  readonly id: string;
  readonly dormant?: boolean;
  readonly bridge?: { readonly state?: string };
  readonly restorable?: boolean;
  readonly restorableReason?: string;
  readonly claudeExited?: { readonly at?: number; readonly reason?: string };
  readonly project?: string;
  readonly projectSource?: string;
  readonly claude_turn_done_seq?: number;
}

export function sessionsProjectionHash(
  rows: readonly SessionsProjectionRow[],
  activity: ProjectActivity = NO_PROJECT_ACTIVITY,
): string {
  const entries = rows.map((row) =>
    [
      row.id,
      row.dormant === true ? "1" : "0",
      row.bridge?.state ?? "",
      row.restorable === true ? "1" : "0",
      row.restorableReason ?? "",
      String(row.claudeExited?.at ?? ""),
      row.claudeExited?.reason ?? "",
      ...projectKeyParts(row),
      ...turnDoneKeyParts(row),
    ].join("\u001f"),
  );
  entries.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
  return withActivityKey(entries.join("\u001e"), activity);
}

function turnDoneKeyParts(row: SessionsProjectionRow): string[] {
  return row.claude_turn_done_seq === undefined ? [] : ["turn:" + String(row.claude_turn_done_seq)];
}

function projectKeyParts(row: SessionsProjectionRow): string[] {
  return [row.project ?? "", row.projectSource ?? ""];
}

function withActivityKey(key: string, activity: ProjectActivity): string {
  if (activity.jobs.length === 0 && activity.claims.length === 0) return key;
  return `${key}\u001d${projectActivityKey(activity)}`;
}

export interface ProjectActivity {
  readonly jobs: readonly ProjectGateJob[];
  readonly claims: readonly ProjectBoardClaim[];
}

export const NO_PROJECT_ACTIVITY: ProjectActivity = { jobs: [], claims: [] };

const isPlainRecord = (v: unknown): v is Record<string, unknown> =>
  typeof v === "object" && v !== null && !Array.isArray(v);

const textOr = (v: unknown): string => (typeof v === "string" ? v : "");

function parseProjectJob(x: unknown): ProjectGateJob | null {
  if (!isPlainRecord(x) || typeof x["role"] !== "string") return null;
  const project = textOr(x["project"]);
  return {
    gate: textOr(x["gate"]),
    role: x["role"],
    label: textOr(x["label"]),
    term: textOr(x["term"]),
    ...(project === "" ? {} : { project }),
  };
}

function parseProjectClaim(x: unknown): ProjectBoardClaim | null {
  if (!isPlainRecord(x)) return null;
  const workId = textOr(x["workId"]);
  const project = textOr(x["project"]);
  if (workId === "" || project === "") return null;
  return {
    workId,
    project,
    ...(typeof x["host"] === "string" ? { host: x["host"] } : {}),
    ...(typeof x["agent"] === "string" ? { agent: x["agent"] } : {}),
    ...(typeof x["message"] === "string" ? { message: x["message"] } : {}),
  };
}

function parseEntries<T>(list: unknown, parseOne: (x: unknown) => T | null): T[] {
  if (!Array.isArray(list)) return [];
  return list.flatMap((x) => {
    const entry = parseOne(x);
    return entry === null ? [] : [entry];
  });
}

export function parseProjectActivity(value: unknown): ProjectActivity {
  if (!isPlainRecord(value)) return NO_PROJECT_ACTIVITY;
  const jobs = parseEntries(value["jobs"], parseProjectJob);
  const claims = value["claimsStale"] === true ? [] : parseEntries(value["claims"], parseProjectClaim);
  return jobs.length === 0 && claims.length === 0 ? NO_PROJECT_ACTIVITY : { jobs, claims };
}

function projectActivityKey(activity: ProjectActivity): string {
  const jobs = activity.jobs.map((j) => ["j", j.gate, j.role, j.label, j.term, j.project ?? ""].join("\u001f"));
  const claims = activity.claims.map((c) =>
    ["c", c.workId, c.project, c.host ?? "", c.agent ?? "", c.message ?? ""].join("\u001f"),
  );
  return [...jobs, ...claims].sort().join("\u001e");
}

export const PROJECT_ACTIVITY_GRACE_MS = 15_000;

export function keepProjectActivity(
  lastGoodAt: number | null,
  now: number,
  current: ProjectActivity,
): ProjectActivity {
  if (lastGoodAt === null) return NO_PROJECT_ACTIVITY;
  const age = now - lastGoodAt;
  return age >= 0 && age <= PROJECT_ACTIVITY_GRACE_MS ? current : NO_PROJECT_ACTIVITY;
}

export interface ProjectActivityState {
  readonly activity: ProjectActivity;
  readonly goodAt: number | null;
  readonly seq: number;
}

export type ProjectActivityEvent =
  | { readonly kind: "good"; readonly activity: ProjectActivity; readonly now: number; readonly seq: number }
  | { readonly kind: "failed"; readonly now: number; readonly seq: number };

export function reduceProjectActivity(
  state: ProjectActivityState,
  event: ProjectActivityEvent,
): ProjectActivityState {
  if (event.seq <= state.seq) return state;
  if (event.kind === "good") {
    const same = sameProjectActivity(state.activity, event.activity);
    return { activity: same ? state.activity : event.activity, goodAt: event.now, seq: event.seq };
  }
  const activity = keepProjectActivity(state.goodAt, event.now, state.activity);
  return { activity, goodAt: state.goodAt, seq: event.seq };
}

export function sameProjectActivity(a: ProjectActivity, b: ProjectActivity): boolean {
  return a === b || projectActivityKey(a) === projectActivityKey(b);
}

export function shouldApplyPolledSessions(input: {
  readonly rev: number | null;
  readonly appliedRev: number | null;
  readonly epoch?: string | null;
  readonly appliedEpoch?: string | null;
  readonly projection?: string;
  readonly appliedProjection?: string | null;
  readonly requestIdAtStart: number;
  readonly requestIdNow: number;
}): boolean {
  const epochChanged = (input.epoch ?? null) !== (input.appliedEpoch ?? null);
  const revChanged = input.rev !== null && input.rev !== input.appliedRev;
  const projectionChanged =
    input.projection !== undefined && input.projection !== (input.appliedProjection ?? null);
  if (!epochChanged && !revChanged && !projectionChanged) return false;
  return input.requestIdAtStart === input.requestIdNow;
}

export function shouldClearSessionListLoading(input: {
  readonly requestId: number;
  readonly requestIdNow: number;
  readonly latestRefreshId: number;
}): boolean {
  return input.requestId === input.requestIdNow || input.requestId === input.latestRefreshId;
}

export const BRIDGE_MAP_WORKSPACE_CAP = 64;

export const BRIDGE_MAP_READ_CONCURRENCY = 4;

export async function forEachLimited<T>(
  items: readonly T[],
  limit: number,
  fn: (item: T) => Promise<void>,
): Promise<void> {
  let next = 0;
  const lanes = Math.max(1, Math.min(Math.floor(limit), items.length));
  const worker = async (): Promise<void> => {
    while (next < items.length) {
      const item = items[next++] as T;
      await fn(item);
    }
  };
  await Promise.all(Array.from({ length: lanes }, worker));
}

export function parseSessionsBody<T>(
  value: unknown,
  isRow: (row: unknown) => row is T,
): { rows: T[]; rev: number | null; epoch: string | null } | null {
  if (Array.isArray(value)) {
    return value.every(isRow) ? { rows: value as T[], rev: null, epoch: null } : null;
  }
  if (typeof value !== "object" || value === null) return null;
  const body = value as { sessions?: unknown; sessionsRev?: unknown; epoch?: unknown };
  if (!Array.isArray(body.sessions) || !body.sessions.every(isRow)) return null;
  const rev = typeof body.sessionsRev === "number" ? body.sessionsRev : null;
  const epoch = typeof body.epoch === "string" ? body.epoch : null;
  return { rows: body.sessions as T[], rev, epoch };
}
