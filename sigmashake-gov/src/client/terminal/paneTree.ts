import { nanoid } from "./nanoid";

export interface PaneLeaf {
  type: "leaf";
  id: string;
  sessionId: string;
  title: string;
  zoomed: boolean;
  sessionMissing?: boolean;
  tabName?: string;
  preview?: { url: string; project?: string };
}

export interface PaneNode {
  type: "node";
  id: string;
  direction: "h" | "v";
  ratio: number;
  first: PaneTree;
  second: PaneTree;
}

export type PaneTree = PaneLeaf | PaneNode;

export type GateName = "build" | "test" | "push";
export type GatePrio = { build?: true; test?: true; push?: true };
const GATE_NAMES: readonly GateName[] = ["build", "test", "push"];

export function normalizeGatePrio(v: unknown): GatePrio | undefined {
  if (typeof v !== "object" || v === null) return undefined;
  const out: GatePrio = {};
  for (const g of GATE_NAMES) {
    if ((v as Record<string, unknown>)[g] === true) out[g] = true;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

export interface MuxWindow {
  id: string;
  name: string;
  root: PaneTree;
  focusedLeafId: string;
  gatePrio?: GatePrio;
}

export interface MuxState {
  windows: MuxWindow[];
  activeWindowId: string;
  lastWindowId?: string;
}

export function allLeaves(tree: PaneTree): PaneLeaf[] {
  if (tree.type === "leaf") return [tree];
  return [...allLeaves(tree.first), ...allLeaves(tree.second)];
}

export function findLeaf(tree: PaneTree, id: string): PaneLeaf | null {
  if (tree.type === "leaf") return tree.id === id ? tree : null;
  return findLeaf(tree.first, id) ?? findLeaf(tree.second, id);
}

function mapLeaf(
  tree: PaneTree,
  id: string,
  fn: (leaf: PaneLeaf) => PaneLeaf,
): PaneTree {
  if (tree.type === "leaf") {
    return tree.id === id ? fn(tree) : tree;
  }
  return {
    ...tree,
    first:  mapLeaf(tree.first,  id, fn),
    second: mapLeaf(tree.second, id, fn),
  };
}

function removeLeaf(tree: PaneTree, id: string): PaneTree | null {
  if (tree.type === "leaf") {
    return tree.id === id ? null : tree;
  }
  const newFirst  = removeLeaf(tree.first,  id);
  const newSecond = removeLeaf(tree.second, id);
  if (newFirst === null)  return newSecond;
  if (newSecond === null) return newFirst;
  return { ...tree, first: newFirst, second: newSecond };
}

function removeLeaves(tree: PaneTree, ids: ReadonlySet<string>): PaneTree | null {
  if (tree.type === "leaf") {
    return ids.has(tree.id) ? null : tree;
  }
  const newFirst  = removeLeaves(tree.first,  ids);
  const newSecond = removeLeaves(tree.second, ids);
  if (newFirst === null)  return newSecond;
  if (newSecond === null) return newFirst;
  return { ...tree, first: newFirst, second: newSecond };
}

function isUsableSessionId(sessionId: unknown): sessionId is string {
  return typeof sessionId === "string" && sessionId.trim().length > 0;
}

const GENERIC_SESSION_TITLES: ReadonlySet<string> = new Set([
  "terminal",
  "linux terminal",
  "shell",
  "zsh",
  "bash",
  "sh",
  "fish",
  "pwsh",
  "powershell",
]);

export function usefulSessionTitle(title: unknown): string | undefined {
  if (typeof title !== "string") return undefined;
  const trimmed = title.trim();
  if (trimmed === "" || GENERIC_SESSION_TITLES.has(trimmed.toLowerCase())) return undefined;
  return trimmed;
}

function makeLeaf(sessionId: string, title?: string): PaneLeaf {
  return {
    type: "leaf",
    id: nanoid(),
    sessionId,
    title: title ?? sessionId,
    zoomed: false,
  };
}

export function makeInitialMuxState(sessionId: string): MuxState {
  const leaf = makeLeaf(sessionId, "Terminal");
  const win: MuxWindow = {
    id: nanoid(),
    name: "1",
    root: leaf,
    focusedLeafId: leaf.id,
  };
  return { windows: [win], activeWindowId: win.id };
}

export function newWindow(state: MuxState, sessionId: string, title?: string, windowId?: string): MuxState {
  if (!isUsableSessionId(sessionId)) return state;
  const leaf = makeLeaf(sessionId, "Terminal");
  const win: MuxWindow = {
    id: windowId ?? nanoid(),
    name: usefulSessionTitle(title) ?? String(state.windows.length + 1),
    root: leaf,
    focusedLeafId: leaf.id,
  };
  return {
    windows: [...state.windows, win],
    activeWindowId: win.id,
    lastWindowId: state.activeWindowId,
  };
}

export function newWindowInBackground(state: MuxState, sessionId: string, title?: string, windowId?: string): MuxState {
  if (!isUsableSessionId(sessionId)) return state;
  const leaf = makeLeaf(sessionId, "Terminal");
  const win: MuxWindow = {
    id: windowId ?? nanoid(),
    name: usefulSessionTitle(title) ?? String(state.windows.length + 1),
    root: leaf,
    focusedLeafId: leaf.id,
  };
  return { ...state, windows: [...state.windows, win] };
}

export function closeWindow(state: MuxState, windowId: string): MuxState {
  const remaining = state.windows.filter((w) => w.id !== windowId);
  if (remaining.length === 0) return state;
  const newActiveId =
    state.activeWindowId === windowId
      ? (remaining[remaining.length - 1]?.id ?? remaining[0]?.id ?? "")
      : state.activeWindowId;
  const next: MuxState = { windows: remaining, activeWindowId: newActiveId };
  if (
    state.lastWindowId !== undefined &&
    state.lastWindowId !== windowId &&
    state.lastWindowId !== newActiveId
  ) {
    next.lastWindowId = state.lastWindowId;
  }
  return next;
}

export function nextWindow(state: MuxState): MuxState {
  const idx = state.windows.findIndex((w) => w.id === state.activeWindowId);
  const next = state.windows[(idx + 1) % state.windows.length];
  return next
    ? { ...state, activeWindowId: next.id, lastWindowId: state.activeWindowId }
    : state;
}

export function prevWindow(state: MuxState): MuxState {
  const idx = state.windows.findIndex((w) => w.id === state.activeWindowId);
  const prev = state.windows[(idx - 1 + state.windows.length) % state.windows.length];
  return prev
    ? { ...state, activeWindowId: prev.id, lastWindowId: state.activeWindowId }
    : state;
}

export function selectWindowById(state: MuxState, windowId: string): MuxState {
  const target = state.windows.find((w) => w.id === windowId);
  if (!target) return state;
  if (target.id === state.activeWindowId) return state;
  return {
    ...state,
    activeWindowId: target.id,
    lastWindowId: state.activeWindowId,
  };
}

export function selectWindowByIndex(state: MuxState, n: number): MuxState {
  if (n < 1 || n > state.windows.length) return state;
  const target = state.windows[n - 1];
  if (!target) return state;
  return selectWindowById(state, target.id);
}

export function lastWindow(state: MuxState): MuxState {
  const { lastWindowId } = state;
  if (!lastWindowId) return state;
  const target = state.windows.find((w) => w.id === lastWindowId);
  if (!target) return state;
  return {
    ...state,
    activeWindowId: lastWindowId,
    lastWindowId: state.activeWindowId,
  };
}

function findResizeAncestor(
  tree: PaneTree,
  targetId: string,
  axis: "h" | "v",
): { nodeId: string; leafInFirst: boolean } | null {
  if (tree.type === "leaf") return null;

  const inFirst  = findLeaf(tree.first,  targetId) !== null;
  const inSecond = findLeaf(tree.second, targetId) !== null;

  if (!inFirst && !inSecond) return null;

  if (tree.direction === axis) {
    return { nodeId: tree.id, leafInFirst: inFirst };
  }

  if (inFirst)  return findResizeAncestor(tree.first,  targetId, axis);
  if (inSecond) return findResizeAncestor(tree.second, targetId, axis);
  return null;
}

function findNodeRatio(tree: PaneTree, nodeId: string): number {
  if (tree.type === "leaf") return 0.5;
  if (tree.id === nodeId) return tree.ratio;
  const r = findNodeRatio(tree.first, nodeId);
  if (r !== 0.5 || tree.first.type === "node" && tree.first.id === nodeId) return r;
  return findNodeRatio(tree.second, nodeId);
}

function resizeSign(leafInFirst: boolean, dir: "left" | "right" | "up" | "down"): number {
  const towardFirst = dir === "left" || dir === "up";
  return leafInFirst === towardFirst ? -1 : 1;
}

export function resizePane(
  state: MuxState,
  leafId: string,
  dir: "left" | "right" | "up" | "down",
  delta = 0.05,
): MuxState {
  const win = getActiveWindow(state);
  if (!win) return state;

  const axis = dir === "left" || dir === "right" ? "h" : "v";
  const found = findResizeAncestor(win.root, leafId, axis);
  if (!found) return state;

  const sign = resizeSign(found.leafInFirst, dir);
  const currentRatio = findNodeRatio(win.root, found.nodeId);
  const newRatio = Math.max(0.1, Math.min(0.9, currentRatio + sign * delta));

  return updatePaneRatio(state, found.nodeId, newRatio);
}

export function setWindowGatePrio(
  state: MuxState,
  windowId: string,
  gate: GateName,
  on: boolean,
): MuxState {
  return {
    ...state,
    windows: state.windows.map((w) => {
      if (w.id !== windowId) return w;
      const next: GatePrio = { ...(normalizeGatePrio(w.gatePrio) ?? {}) };
      if (on) next[gate] = true;
      else delete next[gate];
      const { gatePrio: _old, ...rest } = w;
      return Object.keys(next).length > 0 ? { ...rest, gatePrio: next } : rest;
    }),
  };
}

export function renameWindow(state: MuxState, windowId: string, name: string): MuxState {
  return {
    ...state,
    windows: state.windows.map((w) =>
      w.id === windowId ? { ...w, name } : w,
    ),
  };
}

export function reorderWindows(
  state: MuxState,
  sourceWindowId: string,
  toIndex: number,
): MuxState {
  const fromIdx = state.windows.findIndex((w) => w.id === sourceWindowId);
  if (fromIdx < 0) return state;
  const clamped = Math.max(0, Math.min(toIndex, state.windows.length - 1));
  if (fromIdx === clamped) return state;
  const windows = [...state.windows];
  const [moved] = windows.splice(fromIdx, 1);
  if (!moved) return state;
  windows.splice(clamped, 0, moved);
  return { ...state, windows };
}

function dockAtRoot(
  root: PaneTree,
  leaf: PaneLeaf,
  direction: "h" | "v",
  side: "first" | "second",
): PaneNode {
  return {
    type: "node",
    id: nanoid(),
    direction,
    ratio: 0.5,
    first: side === "first" ? leaf : root,
    second: side === "first" ? root : leaf,
  };
}

function findDockEnds(
  state: MuxState,
  sourceWindowId: string,
  targetWindowId: string,
  targetLeafId: string | null,
): { sourceWin: MuxWindow; targetWin: MuxWindow; targetLeaf: PaneLeaf | null } | null {
  if (sourceWindowId === targetWindowId) return null;
  const sourceWin = state.windows.find((w) => w.id === sourceWindowId);
  const targetWin = state.windows.find((w) => w.id === targetWindowId);
  if (!sourceWin || !targetWin) return null;
  const targetLeaf =
    targetLeafId === null ? null : findLeaf(targetWin.root, targetLeafId);
  if (targetLeafId !== null && !targetLeaf) return null;
  return { sourceWin, targetWin, targetLeaf };
}

function leavesNoWindow(state: MuxState, sourceWouldEmpty: boolean): boolean {
  return sourceWouldEmpty && state.windows.length <= 1;
}

function pickMovedLeaf(sourceWin: MuxWindow, sourceLeaves: PaneLeaf[]): PaneLeaf | null {
  const focused = findLeaf(sourceWin.root, sourceWin.focusedLeafId);
  if (focused) return focused;
  return sourceLeaves.length === 1 ? (sourceLeaves[0] ?? null) : null;
}

function windowsAfterDock(
  state: MuxState,
  sourceWin: MuxWindow,
  newTargetWin: MuxWindow,
  leafToMove: PaneLeaf,
  sourceWouldEmpty: boolean,
): { windows: MuxWindow[]; sourceStillExists: boolean } | null {
  const targetWindowId = newTargetWin.id;
  if (sourceWouldEmpty) {
    const windows = state.windows
      .filter((w) => w.id !== sourceWin.id)
      .map((w) => (w.id === targetWindowId ? newTargetWin : w));
    return { windows, sourceStillExists: false };
  }
  const newSourceRoot = removeLeaf(sourceWin.root, leafToMove.id);
  if (!newSourceRoot) return null;
  const remaining = allLeaves(newSourceRoot);
  const newSourceWin: MuxWindow = {
    ...sourceWin,
    root: newSourceRoot,
    focusedLeafId:
      remaining.find((l) => l.id !== leafToMove.id)?.id ?? remaining[0]?.id ?? "",
  };
  const windows = state.windows.map((w) => {
    if (w.id === sourceWin.id) return newSourceWin;
    if (w.id === targetWindowId) return newTargetWin;
    return w;
  });
  return { windows, sourceStillExists: true };
}

function dockedTargetWindow(
  targetWin: MuxWindow,
  targetLeaf: PaneLeaf | null,
  leafToMove: PaneLeaf,
  direction: "h" | "v",
  side: "first" | "second",
): MuxWindow {
  const splitDir: "h" | "v" = direction === "v" ? "v" : "h";
  const splitSide: "first" | "second" = side === "first" ? "first" : "second";
  const targetRoot = clearZoom(targetWin.root);
  const newRoot =
    targetLeaf === null
      ? dockAtRoot(targetRoot, leafToMove, splitDir, splitSide)
      : mapLeafToNode(
          targetRoot,
          targetLeaf.id,
          dockAtRoot({ ...targetLeaf, zoomed: false }, leafToMove, splitDir, splitSide),
        );
  return {
    ...targetWin,
    root: newRoot,
    focusedLeafId: leafToMove.id,
  };
}

function lastWindowIdAfterDock(
  state: MuxState,
  sourceStillExists: boolean,
  sourceWindowId: string,
  targetWindowId: string,
): string | undefined {
  if (sourceStillExists) return sourceWindowId;
  return keepLastWindowId(state, sourceWindowId, targetWindowId) ? state.lastWindowId : undefined;
}

function keepLastWindowId(state: MuxState, sourceWindowId: string, targetWindowId: string): boolean {
  return (
    state.lastWindowId !== undefined &&
    state.lastWindowId !== sourceWindowId &&
    state.lastWindowId !== targetWindowId
  );
}

export function moveWindowIntoSplit(
  state: MuxState,
  sourceWindowId: string,
  targetWindowId: string,
  targetLeafId: string | null,
  direction: "h" | "v" = "h",
  side: "first" | "second" = "second",
): MuxState {
  const ends = findDockEnds(state, sourceWindowId, targetWindowId, targetLeafId);
  if (!ends) return state;
  const { sourceWin, targetWin, targetLeaf } = ends;

  const sourceLeaves = allLeaves(sourceWin.root);
  const movedLeaf = pickMovedLeaf(sourceWin, sourceLeaves);
  if (!movedLeaf) return state;
  const leafToMove: PaneLeaf = { ...movedLeaf, zoomed: false, tabName: sourceWin.name };

  const sourceWouldEmpty = sourceLeaves.length <= 1;
  if (leavesNoWindow(state, sourceWouldEmpty)) return state;

  const newTargetWin = dockedTargetWindow(targetWin, targetLeaf, leafToMove, direction, side);

  const moved = windowsAfterDock(state, sourceWin, newTargetWin, leafToMove, sourceWouldEmpty);
  if (!moved) return state;

  const next: MuxState = { windows: moved.windows, activeWindowId: targetWindowId };
  const lastId = lastWindowIdAfterDock(state, moved.sourceStillExists, sourceWindowId, targetWindowId);
  if (lastId !== undefined) next.lastWindowId = lastId;
  return next;
}

export function moveLeafInSplit(
  state: MuxState,
  leafId: string,
  dest: "left" | "right" | "bottom",
): MuxState {
  const owner = findLeafOwner(state, leafId);
  if (!owner) return state;
  const { winIdx, win } = owner;
  const root = win.root;
  if (root.type === "leaf") return state;

  const direction: "h" | "v" = dest === "bottom" ? "v" : "h";
  const side: "first" | "second" = dest === "left" ? "first" : "second";
  if (isDockedAtEdge(root, direction, side, leafId)) return state;

  const moved = findLeaf(root, leafId);
  const rest = removeLeaf(root, leafId);
  if (!moved || !rest) return state;
  const newRoot = dockAtRoot(rest, { ...moved, zoomed: false }, direction, side);
  const windows = state.windows.map((w, i) =>
    i === winIdx ? { ...w, root: newRoot, focusedLeafId: leafId } : w,
  );
  return { ...state, windows };
}

function findLeafOwner(state: MuxState, leafId: string): { winIdx: number; win: MuxWindow } | null {
  const winIdx = state.windows.findIndex((w) => findLeaf(w.root, leafId) !== null);
  if (winIdx < 0) return null;
  const win = state.windows[winIdx];
  return win ? { winIdx, win } : null;
}

function isDockedAtEdge(
  root: PaneNode,
  direction: "h" | "v",
  side: "first" | "second",
  leafId: string,
): boolean {
  const edgeChild = side === "first" ? root.first : root.second;
  return root.direction === direction && edgeChild.type === "leaf" && edgeChild.id === leafId;
}

export function adjustedInsertIndex(insertIndex: number, sourceIdx: number): number {
  return insertIndex > sourceIdx ? insertIndex - 1 : insertIndex;
}

export function promotableSourceWindowId(
  state: MuxState | null | undefined,
  leafId: string,
): string | undefined {
  if (!state) return undefined;
  const owner = findLeafOwner(state, leafId);
  return owner && allLeaves(owner.win.root).length > 1 ? owner.win.id : undefined;
}

export function promoteLeafToWindow(
  state: MuxState,
  leafId: string,
  insertIndex?: number,
  windowId?: string,
): MuxState {
  const owner = findLeafOwner(state, leafId);
  if (!owner) return state;
  const { winIdx: sourceIdx, win: sourceWin } = owner;
  const theLeaf = findLeaf(sourceWin.root, leafId);
  if (!theLeaf) return state;

  const leaves = allLeaves(sourceWin.root);
  if (leaves.length <= 1) {
    if (insertIndex === undefined) return state;
    return reorderWindows(state, sourceWin.id, adjustedInsertIndex(insertIndex, sourceIdx));
  }

  const newRoot = removeLeaf(sourceWin.root, leafId);
  if (!newRoot) return state;
  const updatedSource: MuxWindow = {
    ...sourceWin,
    root: newRoot,
    focusedLeafId: focusAfterLeafRemoval(sourceWin.focusedLeafId, leafId, allLeaves(newRoot)),
  };

  const newWin = windowFromPromotedLeaf(theLeaf, state.windows.length, windowId);

  const rawIdx = insertIndex !== undefined ? insertIndex : sourceIdx + 1;
  const clamped = Math.max(0, Math.min(rawIdx, state.windows.length));
  const windows = state.windows.map((w) =>
    w.id === sourceWin.id ? updatedSource : w,
  );
  windows.splice(clamped, 0, newWin);

  return {
    ...state,
    windows,
    activeWindowId: sourceWin.id,
  };
}

function focusAfterLeafRemoval(focusedLeafId: string, leafId: string, remaining: PaneLeaf[]): string {
  if (focusedLeafId === leafId) return remaining[0]?.id ?? "";
  return remaining.find((l) => l.id === focusedLeafId)?.id ?? remaining[0]?.id ?? "";
}

function windowFromPromotedLeaf(theLeaf: PaneLeaf, windowCount: number, windowId?: string): MuxWindow {
  const promotedLeaf: PaneLeaf = { ...theLeaf, zoomed: false };
  delete promotedLeaf.tabName;
  return {
    id: windowId ?? nanoid(),
    name: theLeaf.tabName || theLeaf.title || String(windowCount + 1),
    root: promotedLeaf,
    focusedLeafId: promotedLeaf.id,
  };
}

function updateActiveWindow(state: MuxState, fn: (w: MuxWindow) => MuxWindow): MuxState {
  return {
    ...state,
    windows: state.windows.map((w) =>
      w.id === state.activeWindowId ? fn(w) : w,
    ),
  };
}

export function getActiveWindow(
  state: MuxState | null | undefined,
): MuxWindow | undefined {
  if (!state) return undefined;
  return state.windows.find((w) => w.id === state.activeWindowId);
}

export function isPreviewLeaf(l: PaneLeaf): l is PaneLeaf & { preview: { url: string } } {
  return l.preview !== undefined;
}

function isDeadSessionLeaf(l: PaneLeaf, deadSessionIds: ReadonlySet<string>): boolean {
  return !isPreviewLeaf(l) && !isPeerSessionId(l.sessionId) && deadSessionIds.has(l.sessionId);
}

export const PREVIEW_SESSION_PREFIX = "preview:";

export function isPreviewSessionId(id: string): boolean {
  return id.startsWith(PREVIEW_SESSION_PREFIX);
}

export const PEER_SESSION_PREFIX = "peer:";

const PEER_NAME_RE = /^[a-z0-9][a-z0-9-]{0,62}$/;

export function isPeerSessionId(id: string): boolean {
  return id.startsWith(PEER_SESSION_PREFIX);
}

export function makePeerSessionId(peer: string, remoteId: string): string {
  return `${PEER_SESSION_PREFIX}${peer}:${remoteId}`;
}

export function parsePeerSessionId(id: string): { peer: string; sessionId: string } | null {
  if (!isPeerSessionId(id)) return null;
  const rest = id.slice(PEER_SESSION_PREFIX.length);
  const cut = rest.indexOf(":");
  if (cut < 0) return null;
  const peer = rest.slice(0, cut);
  const sessionId = rest.slice(cut + 1);
  return PEER_NAME_RE.test(peer) && sessionId !== "" ? { peer, sessionId } : null;
}

function makePreviewLeaf(url: string): PaneLeaf {
  const leaf = makeLeaf("", "Preview");
  return { ...leaf, sessionId: PREVIEW_SESSION_PREFIX + leaf.id, preview: { url } };
}

function makeProjectPreviewLeaf(project: string): PaneLeaf {
  return { ...makePreviewLeaf(""), preview: { url: "", project } };
}

export function findProjectPreviewLeaf(state: MuxState, project: string): PaneLeaf | null {
  for (const win of state.windows) {
    const hit = allLeaves(win.root).find((l) => l.preview?.project === project);
    if (hit) return hit;
  }
  return null;
}

export function splitPane(
  state: MuxState,
  leafId: string,
  direction: "h" | "v",
  newSessionId: string,
  windowId?: string,
): MuxState {
  if (!isUsableSessionId(newSessionId)) return state;
  return insertBeside(state, leafId, direction, makeLeaf(newSessionId, "Terminal"), windowId);
}

export function splitPreview(
  state: MuxState,
  leafId: string,
  direction: "h" | "v",
  url: string,
): MuxState {
  if (!canSplitInWindow(state, state.activeWindowId, leafId)) return state;
  return insertBeside(state, leafId, direction, makePreviewLeaf(url));
}

export function splitProjectPreview(
  state: MuxState,
  leafId: string,
  direction: "h" | "v",
  project: string,
): MuxState {
  if (!canSplitInWindow(state, state.activeWindowId, leafId)) return state;
  return insertBeside(state, leafId, direction, makeProjectPreviewLeaf(project));
}

function holdsPreviewLeaf(win: MuxWindow, leafId: string): boolean {
  const leaf = findLeaf(win.root, leafId);
  return leaf !== null && isPreviewLeaf(leaf);
}

export function setPreviewUrl(state: MuxState, leafId: string, url: string): MuxState {
  if (!state.windows.some((win) => holdsPreviewLeaf(win, leafId))) return state;
  return {
    ...state,
    windows: state.windows.map((win) => {
      const leaf = findLeaf(win.root, leafId);
      if (!leaf || !isPreviewLeaf(leaf)) return win;
      return { ...win, root: mapLeaf(win.root, leafId, (l) => ({ ...l, preview: { ...l.preview, url } })) };
    }),
  };
}

function insertBeside(
  state: MuxState,
  leafId: string,
  direction: "h" | "v",
  newLeaf: PaneLeaf,
  windowId?: string,
): MuxState {
  const targetWindowId = windowId ?? state.activeWindowId;
  return {
    ...state,
    windows: state.windows.map((win) => {
      if (win.id !== targetWindowId) return win;
      const leaf = findLeaf(win.root, leafId);
      if (!leaf) return win;
      const newNode: PaneNode = {
        type: "node",
        id: nanoid(),
        direction,
        ratio: 0.5,
        first: leaf,
        second: newLeaf,
      };
      const newRoot = mapLeafToNode(win.root, leafId, newNode);
      return { ...win, root: newRoot, focusedLeafId: newLeaf.id };
    }),
  };
}

export function canSplitInWindow(
  state: MuxState,
  windowId: string,
  leafId: string,
): boolean {
  const win = state.windows.find((w) => w.id === windowId);
  return !!win && !!findLeaf(win.root, leafId);
}

function clearZoom(tree: PaneTree): PaneTree {
  if (tree.type === "leaf") return tree.zoomed ? { ...tree, zoomed: false } : tree;
  return { ...tree, first: clearZoom(tree.first), second: clearZoom(tree.second) };
}

function mapLeafToNode(tree: PaneTree, leafId: string, node: PaneNode): PaneTree {
  if (tree.type === "leaf") {
    return tree.id === leafId ? node : tree;
  }
  return {
    ...tree,
    first:  mapLeafToNode(tree.first,  leafId, node),
    second: mapLeafToNode(tree.second, leafId, node),
  };
}

export function closePane(state: MuxState, leafId: string): MuxState {
  const win = getActiveWindow(state);
  if (!win) return state;
  const leaves = allLeaves(win.root);
  if (leaves.length <= 1) {
    return closeWindow(state, win.id);
  }
  return updateActiveWindow(state, (w) => {
    const newRoot = removeLeaf(w.root, leafId);
    if (!newRoot) return w;
    const newFocused =
      w.focusedLeafId === leafId
        ? (leaves.find((l) => l.id !== leafId)?.id ?? leaves[0]?.id ?? "")
        : w.focusedLeafId;
    return { ...w, root: newRoot, focusedLeafId: newFocused };
  });
}

export function focusPane(state: MuxState, leafId: string): MuxState {
  return updateActiveWindow(state, (win) => ({ ...win, focusedLeafId: leafId }));
}

export function focusSession(state: MuxState, sessionId: string): MuxState {
  for (const win of state.windows) {
    const hit = allLeaves(win.root).find((l) => l.sessionId === sessionId);
    if (hit !== undefined) {
      return focusPane(selectWindowById(state, win.id), hit.id);
    }
  }
  return state;
}

export function zoomPane(state: MuxState, leafId: string): MuxState {
  return updateActiveWindow(state, (win) => ({
    ...win,
    root: mapLeaf(win.root, leafId, (l) => ({ ...l, zoomed: !l.zoomed })),
  }));
}

export function updatePaneTitle(state: MuxState, leafId: string, title: string): MuxState {
  const owner = state.windows.find((win) => findLeaf(win.root, leafId) !== null);
  if (!owner || findLeaf(owner.root, leafId)?.title === title) return state;
  return {
    ...state,
    windows: state.windows.map((win) =>
      win !== owner
        ? win
        : { ...win, root: mapLeaf(win.root, leafId, (l) => ({ ...l, title })) },
    ),
  };
}

export function setLeafStatus<S>(
  prev: Map<string, S>,
  leafId: string,
  status: S,
): Map<string, S> {
  if (prev.get(leafId) === status) return prev;
  const next = new Map(prev);
  next.set(leafId, status);
  return next;
}

export function updatePaneRatio(state: MuxState, nodeId: string, ratio: number): MuxState {
  const clamped = Math.max(0.1, Math.min(0.9, ratio));
  return updateActiveWindow(state, (win) => ({
    ...win,
    root: mapNodeRatio(win.root, nodeId, clamped),
  }));
}

function mapNodeRatio(tree: PaneTree, nodeId: string, ratio: number): PaneTree {
  if (tree.type === "leaf") return tree;
  if (tree.id === nodeId) return { ...tree, ratio };
  return {
    ...tree,
    first:  mapNodeRatio(tree.first,  nodeId, ratio),
    second: mapNodeRatio(tree.second, nodeId, ratio),
  };
}

function withContentOf(l: PaneLeaf, from: PaneLeaf): PaneLeaf {
  const next: PaneLeaf = { ...l, sessionId: from.sessionId, title: from.title };
  if (from.tabName !== undefined) next.tabName = from.tabName;
  else delete next.tabName;
  return next;
}

export function swapPane(state: MuxState, leafId: string): MuxState {
  return updateActiveWindow(state, (win) => {
    const leaves = allLeaves(win.root);
    const idx = leaves.findIndex((l) => l.id === leafId);
    if (idx < 0) return win;
    const sibIdx = idx === 0 ? 1 : idx - 1;
    const sib = leaves[sibIdx];
    if (!sib) return win;
    let root = mapLeaf(win.root, leafId, (l) => withContentOf(l, sib));
    root = mapLeaf(root, sib.id, (l) => {
      const orig = leaves[idx];
      if (!orig) return l;
      return withContentOf(l, orig);
    });
    return { ...win, root };
  });
}

export function rebindLeafSession(
  state: MuxState,
  leafId: string,
  newSessionId: string,
  windowId?: string,
): MuxState {
  if (!isUsableSessionId(newSessionId)) return state;
  const targetWindowId = windowId ?? state.activeWindowId;
  return {
    ...state,
    windows: state.windows.map((win) => {
      if (win.id !== targetWindowId) return win;
      const leaf = findLeaf(win.root, leafId);
      if (!leaf || isPreviewLeaf(leaf)) return win;
      return {
        ...win,
        root: mapLeaf(win.root, leafId, (l) => ({
          ...l,
          sessionId: newSessionId,
          sessionMissing: false,
        })),
      };
    }),
  };
}

export interface PruneDeadSessionsResult {
  readonly state: MuxState;
  readonly removedLeafIds: readonly string[];
}

export function pruneDeadSessions(
  state: MuxState,
  deadSessionIds: ReadonlySet<string>,
): PruneDeadSessionsResult {
  if (deadSessionIds.size === 0) return { state, removedLeafIds: [] };

  if (countDeadLeaves(state, deadSessionIds) === 0) return { state, removedLeafIds: [] };

  const removedLeafIds: string[] = [];
  const newWindows: MuxWindow[] = [];

  for (const win of state.windows) {
    const pruned = pruneWindow(win, deadSessionIds);
    removedLeafIds.push(...pruned.removedIds);
    if (pruned.kept) newWindows.push(pruned.kept);
  }

  if (newWindows.length === 0) {
    return { state: placeholderMuxState(), removedLeafIds };
  }

  const activeWindowId = survivingActiveWindowId(state, newWindows);
  const lastWindowId = survivingLastWindowId(state, newWindows);

  return {
    state: {
      windows: newWindows,
      activeWindowId,
      ...(lastWindowId !== undefined ? { lastWindowId } : {}),
    },
    removedLeafIds,
  };
}

function survivingActiveWindowId(state: MuxState, newWindows: MuxWindow[]): string {
  return newWindows.some((w) => w.id === state.activeWindowId)
    ? state.activeWindowId
    : (newWindows[newWindows.length - 1]?.id ?? newWindows[0]?.id ?? "");
}

function countDeadLeaves(state: MuxState, deadSessionIds: ReadonlySet<string>): number {
  return state.windows.reduce(
    (n, w) =>
      n + allLeaves(w.root).filter((l) => isDeadSessionLeaf(l, deadSessionIds)).length,
    0,
  );
}

function survivingLastWindowId(state: MuxState, newWindows: MuxWindow[]): string | undefined {
  return state.lastWindowId !== undefined &&
    newWindows.some((w) => w.id === state.lastWindowId)
    ? state.lastWindowId
    : undefined;
}

function pruneWindow(
  win: MuxWindow,
  deadSessionIds: ReadonlySet<string>,
): { kept: MuxWindow | null; removedIds: string[] } {
  const leaves = allLeaves(win.root);
  const toRemove = new Set(
    leaves.filter((l) => isDeadSessionLeaf(l, deadSessionIds)).map((l) => l.id),
  );
  if (toRemove.size === 0) return { kept: win, removedIds: [] };

  const newRoot = removeLeaves(win.root, toRemove);
  const removedIds = [...toRemove];
  if (newRoot === null) return { kept: null, removedIds };

  const survivingLeaves = allLeaves(newRoot);
  const focusedLeafId = toRemove.has(win.focusedLeafId)
    ? (survivingLeaves.find((l) => !toRemove.has(l.id))?.id ?? survivingLeaves[0]?.id ?? "")
    : win.focusedLeafId;

  return { kept: { ...win, root: newRoot, focusedLeafId }, removedIds };
}

function placeholderMuxState(): MuxState {
  const placeholder = makeLeaf("", "Terminal");
  const placeholderWindow: MuxWindow = {
    id: nanoid(),
    name: "1",
    root: placeholder,
    focusedLeafId: placeholder.id,
  };
  return { windows: [placeholderWindow], activeWindowId: placeholderWindow.id };
}

export function detachSessions(
  state: MuxState,
  sessionIds: ReadonlySet<string>,
): MuxState {
  const keepsAPane = state.windows.some((w) =>
    allLeaves(w.root).some((l) => !sessionIds.has(l.sessionId)),
  );
  if (!keepsAPane) return state;
  return pruneDeadSessions(state, sessionIds).state;
}

function buildBalancedTree(leaves: PaneLeaf[], depth = 0): PaneTree {
  if (leaves.length === 0) {
    throw new Error("buildBalancedTree: empty leaf list");
  }
  if (leaves.length === 1) {
    return { ...leaves[0]! };
  }
  const mid = Math.floor(leaves.length / 2);
  const first = buildBalancedTree(leaves.slice(0, mid), depth + 1);
  const second = buildBalancedTree(leaves.slice(mid), depth + 1);
  const direction: "h" | "v" = depth % 2 === 0 ? "h" : "v";
  return {
    type: "node",
    id: nanoid(),
    direction,
    ratio: 0.5,
    first,
    second,
  };
}

export function balanceGrid(state: MuxState): MuxState {
  return updateActiveWindow(state, (win) => {
    const leaves = allLeaves(win.root);
    if (leaves.length <= 1) return win;
    const unzoomed: PaneLeaf[] = leaves.map((l) => ({ ...l, zoomed: false }));
    const newRoot = buildBalancedTree(unzoomed);
    const focusedLeafId =
      unzoomed.find((l) => l.id === win.focusedLeafId)?.id ?? unzoomed[0]?.id ?? "";
    return { ...win, root: newRoot, focusedLeafId };
  });
}

export const LAYOUT_VERSION = 1;

interface SPreview { u: string; k?: string }
interface SLeaf { t: "l"; id: string; sessionId: string; title: string; zoomed: boolean; tabName?: string; pv?: SPreview }
interface SNode  { t: "n"; id: string; dir: "h"|"v"; ratio: number; first: STree; second: STree }
type STree = SLeaf | SNode;

interface SWindow {
  id: string;
  name: string;
  focusedLeafId: string;
  root: STree;
  gatePrio?: GatePrio;
}

interface SLayout {
  v: number;
  activeWindowId: string;
  lastWindowId?: string;
  windows: SWindow[];
}

function serializePreview(preview: { url: string; project?: string }): SPreview {
  return preview.project === undefined ? { u: preview.url } : { u: preview.url, k: preview.project };
}

function serializeTree(tree: PaneTree): STree {
  if (tree.type === "leaf") {
    return {
      t: "l",
      id: tree.id,
      sessionId: tree.sessionId,
      title: tree.title,
      zoomed: tree.zoomed,
      ...(tree.tabName !== undefined ? { tabName: tree.tabName } : {}),
      ...(tree.preview !== undefined ? { pv: serializePreview(tree.preview) } : {}),
    };
  }
  return {
    t: "n",
    id: tree.id,
    dir: tree.direction,
    ratio: tree.ratio,
    first: serializeTree(tree.first),
    second: serializeTree(tree.second),
  };
}

export function serializeMux(state: MuxState): object {
  const layout: SLayout = {
    v: LAYOUT_VERSION,
    activeWindowId: state.activeWindowId,
    ...(state.lastWindowId !== undefined ? { lastWindowId: state.lastWindowId } : {}),
    windows: state.windows.map((w) => ({
      id: w.id,
      name: w.name,
      focusedLeafId: w.focusedLeafId,
      root: serializeTree(w.root),
      ...(normalizeGatePrio(w.gatePrio) ? { gatePrio: normalizeGatePrio(w.gatePrio) } : {}),
    })),
  };
  return layout;
}

export function hydrateMux(raw: unknown, liveSessionIds: Set<string>): MuxState | null {
  const layout = asV1Layout(raw);
  if (!layout) return null;

  const windows: MuxWindow[] = [];
  for (const sw of layout.windows) {
    const win = hydrateWindow(sw, windows.length, liveSessionIds);
    if (win) windows.push(win);
  }

  if (windows.length === 0) return null;

  const activeWindowId = restoredActiveWindowId(windows, layout.activeWindowId);
  const lastWindowId = restoredLastWindowId(windows, layout.lastWindowId);

  return { windows, activeWindowId, ...(lastWindowId !== undefined ? { lastWindowId } : {}) };
}

function restoredActiveWindowId(windows: MuxWindow[], saved: string | undefined): string {
  return windows.find((w) => w.id === saved)?.id ?? windows[0]?.id ?? "";
}

function restoredLastWindowId(windows: MuxWindow[], saved: string | undefined): string | undefined {
  return saved !== undefined && windows.find((w) => w.id === saved) ? saved : undefined;
}

function asV1Layout(raw: unknown): (Partial<SLayout> & { windows: SWindow[] }) | null {
  if (!raw || typeof raw !== "object") return null;
  const layout = raw as Partial<SLayout>;
  if (layout.v !== LAYOUT_VERSION) return null;
  if (!Array.isArray(layout.windows)) return null;
  return layout as Partial<SLayout> & { windows: SWindow[] };
}

export function emptyMuxState(): MuxState {
  return { windows: [], activeWindowId: "" };
}

export function hydrateWorkspaceMux(raw: unknown, liveSessionIds: Set<string>): MuxState | null {
  return asV1Layout(raw)?.windows.length === 0 ? emptyMuxState() : hydrateMux(raw, liveSessionIds);
}

function restoredPreview(pv: unknown): { url: string; project?: string } | undefined {
  if (!pv || typeof pv !== "object") return undefined;
  const u = (pv as { u?: unknown }).u;
  if (typeof u !== "string" || u.length > 2048) return undefined;
  const project = restoredProject((pv as { k?: unknown }).k);
  return project === undefined ? { url: u } : { url: u, project };
}

function restoredProject(k: unknown): string | undefined {
  return typeof k === "string" && isSafeAbsolutePath(k) ? k : undefined;
}

function isSafeAbsolutePath(path: string): boolean {
  if (path.length > 4096 || !path.startsWith("/")) return false;
  for (let i = 0; i < path.length; i++) {
    const code = path.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return false;
  }
  return true;
}

function hydrateLeaf(node: SLeaf, liveSessionIds: Set<string>): PaneLeaf {
  const preview = restoredPreview(node.pv);
  const missing =
    preview === undefined && !isPeerSessionId(node.sessionId) && !liveSessionIds.has(node.sessionId);
  return {
    type: "leaf",
    id: node.id,
    sessionId: node.sessionId,
    title: node.title ?? node.sessionId,
    zoomed: node.zoomed ?? false,
    ...(typeof node.tabName === "string" && node.tabName !== "" ? { tabName: node.tabName } : {}),
    ...(preview !== undefined ? { preview } : {}),
    ...(missing ? { sessionMissing: true } : {}),
  };
}

function hydrateTree(node: STree, liveSessionIds: Set<string>): PaneTree | null {
  if (node.t === "l") return hydrateLeaf(node, liveSessionIds);
  const first  = hydrateTree(node.first, liveSessionIds);
  const second = hydrateTree(node.second, liveSessionIds);
  if (!first && !second) return null;
  if (!first)  return second;
  if (!second) return first;
  const paneNode: PaneNode = {
    type: "node",
    id: node.id,
    direction: node.dir,
    ratio: Math.max(0.1, Math.min(0.9, node.ratio)),
    first,
    second,
  };
  return paneNode;
}

function hydrateWindow(
  sw: SWindow | null | undefined,
  index: number,
  liveSessionIds: Set<string>,
): MuxWindow | null {
  if (!sw || typeof sw !== "object") return null;
  const root = hydrateTree(sw.root as STree, liveSessionIds);
  if (!root) return null;
  const leaves = allLeaves(root);
  const focusedLeafId =
    leaves.find((l) => l.id === sw.focusedLeafId)?.id ?? leaves[0]?.id ?? "";
  const gatePrio = normalizeGatePrio(sw.gatePrio);
  return {
    id: sw.id,
    name: sw.name ?? String(index + 1),
    root,
    focusedLeafId,
    ...(gatePrio ? { gatePrio } : {}),
  };
}

export function navigatePane(
  state: MuxState,
  dir: "left" | "right" | "up" | "down",
): MuxState {
  const win = getActiveWindow(state);
  if (!win) return state;
  const leaves = allLeaves(win.root);
  if (leaves.length <= 1) return state;
  const idx = leaves.findIndex((l) => l.id === win.focusedLeafId);
  if (idx < 0) return state;

  let newIdx: number;
  if (dir === "left" || dir === "up") {
    newIdx = (idx - 1 + leaves.length) % leaves.length;
  } else {
    newIdx = (idx + 1) % leaves.length;
  }
  const target = leaves[newIdx];
  if (!target) return state;
  return focusPane(state, target.id);
}
