import {after} from "../../lib/timers";
import {loadPrefs, putPrefs, type TerminalPrefsDocument} from "../prefsClient";
import {
  BOARD_PREF_KEY,
  type BoardLayout,
  DEFAULT_LAYOUT,
  type LayoutPatch,
  clampRatio,
  decodeLayout,
  dividerKeyAction,
} from "./boardModel";

export interface BoardLayoutStore {
  subscribe(listener: () => void): () => void;
  getSnapshot(): BoardLayout;
  hydrate(): Promise<void>;
  commit(patch: LayoutPatch): void;
}

export interface BoardLayoutStoreOptions {
  load?: () => Promise<TerminalPrefsDocument | null>;
  put?: (partial: Record<string, unknown>) => Promise<TerminalPrefsDocument | null>;
  saveDelayMs?: number;
}

export const LAYOUT_SAVE_DELAY_MS = 300;

interface LayoutState {
  readonly load: () => Promise<TerminalPrefsDocument | null>;
  readonly put: (partial: Record<string, unknown>) => Promise<TerminalPrefsDocument | null>;
  readonly saveDelayMs: number;
  readonly listeners: Set<() => void>;
  layout: BoardLayout;
  touched: boolean;
  timer: (() => void) | null;
  hydrating: Promise<void> | null;
}

function emit(state: LayoutState): void {
  for (const listener of [...state.listeners]) listener();
}

function save(state: LayoutState): void {
  state.timer = null;
  void (state.hydrating ?? Promise.resolve()).then(() => state.put({[BOARD_PREF_KEY]: state.layout}));
}

function applyHydrated(state: LayoutState, doc: TerminalPrefsDocument | null): void {
  if (doc === null) return;
  const saved = decodeLayout(doc.prefs);
  if (saved !== null && !state.touched) state.layout = saved;
  emit(state);
}

function hydrate(state: LayoutState): Promise<void> {
  state.hydrating ??= state.load().then((doc) => applyHydrated(state, doc));
  return state.hydrating;
}

function applyPatch(current: BoardLayout, patch: LayoutPatch): BoardLayout {
  return {
    ratio: patch.ratio === undefined ? current.ratio : clampRatio(patch.ratio),
    collapsed: patch.collapsed ?? current.collapsed,
  };
}

function commit(state: LayoutState, patch: LayoutPatch): void {
  state.layout = applyPatch(state.layout, patch);
  state.touched = true;
  emit(state);
  if (state.timer !== null) state.timer();
  state.timer = after(state.saveDelayMs, () => save(state));
}

function subscribeLayouts(state: LayoutState, listener: () => void): () => void {
  state.listeners.add(listener);
  return () => {
    state.listeners.delete(listener);
  };
}

export function createBoardLayoutStore(options: BoardLayoutStoreOptions = {}): BoardLayoutStore {
  const state: LayoutState = {
    load: options.load ?? loadPrefs,
    put: options.put ?? putPrefs,
    saveDelayMs: options.saveDelayMs ?? LAYOUT_SAVE_DELAY_MS,
    listeners: new Set<() => void>(),
    layout: DEFAULT_LAYOUT,
    touched: false,
    timer: null,
    hydrating: null,
  };
  return {
    subscribe: (listener) => subscribeLayouts(state, listener),
    getSnapshot: () => state.layout,
    hydrate: () => hydrate(state),
    commit: (patch) => commit(state, patch),
  };
}

let shared: BoardLayoutStore | null = null;

export function sharedLayoutStore(): BoardLayoutStore {
  shared ??= createBoardLayoutStore();
  return shared;
}

export interface DividerPointerEvent {
  readonly button: number;
  readonly pointerId: number;
  readonly clientY: number;
  preventDefault(): void;
  readonly currentTarget: {
    setPointerCapture(pointerId: number): void;
    releasePointerCapture(pointerId: number): void;
  };
}

export interface DividerKeyEvent {
  readonly key: string;
  preventDefault(): void;
}

export interface DividerDeps {
  getLayout(): BoardLayout;
  getSplitBox(): {readonly top: number; readonly height: number} | null;
  preview(ratio: number): void;
  restore(): void;
  commit(patch: LayoutPatch): void;
  requestFrame(callback: () => void): number;
  cancelFrame(handle: number): void;
}

export interface DividerController {
  onPointerDown(event: DividerPointerEvent): void;
  onPointerMove(event: DividerPointerEvent): void;
  onPointerUp(event: DividerPointerEvent): void;
  onPointerCancel(event: DividerPointerEvent): void;
  onKeyDown(event: DividerKeyEvent): void;
  toggle(): void;
}

interface Drag {
  readonly pointerId: number;
  frame: number;
  pending: number | null;
}

interface DividerState {
  readonly deps: DividerDeps;
  drag: Drag | null;
}

function dragOf(state: DividerState, event: DividerPointerEvent): Drag | null {
  const active = state.drag;
  return active !== null && active.pointerId === event.pointerId ? active : null;
}

function endDrag(state: DividerState, active: Drag): void {
  if (active.frame !== 0) state.deps.cancelFrame(active.frame);
  active.frame = 0;
  state.drag = null;
}

function attempt(action: () => void): void {
  try {
    action();
  } catch {
  }
}

function pointerDown(state: DividerState, event: DividerPointerEvent): void {
  if (event.button !== 0) return;
  event.preventDefault();
  attempt(() => event.currentTarget.setPointerCapture(event.pointerId));
  state.drag = {pointerId: event.pointerId, frame: 0, pending: null};
}

function previewOnFrame(state: DividerState, active: Drag): void {
  if (active.frame !== 0) return;
  active.frame = state.deps.requestFrame(() => {
    active.frame = 0;
    if (state.drag === active && active.pending !== null) state.deps.preview(active.pending);
  });
}

function pointerMove(state: DividerState, event: DividerPointerEvent): void {
  const active = dragOf(state, event);
  if (active === null) return;
  const box = state.deps.getSplitBox();
  if (box === null || box.height <= 0) return;
  active.pending = clampRatio((event.clientY - box.top) / box.height);
  previewOnFrame(state, active);
}

function pointerUp(state: DividerState, event: DividerPointerEvent): void {
  const active = dragOf(state, event);
  if (active === null) return;
  const final = active.pending;
  endDrag(state, active);
  attempt(() => event.currentTarget.releasePointerCapture(event.pointerId));
  if (final === null) return;
  state.deps.preview(final);
  state.deps.commit({ratio: final, collapsed: false});
}

function pointerCancel(state: DividerState, event: DividerPointerEvent): void {
  const active = dragOf(state, event);
  if (active === null) return;
  endDrag(state, active);
  state.deps.restore();
}

function keyDown(state: DividerState, event: DividerKeyEvent): void {
  const patch = dividerKeyAction(event.key, state.deps.getLayout());
  if (patch === null) return;
  event.preventDefault();
  state.deps.commit(patch);
}

export function createDividerController(deps: DividerDeps): DividerController {
  const state: DividerState = {deps, drag: null};
  return {
    onPointerDown: (event) => pointerDown(state, event),
    onPointerMove: (event) => pointerMove(state, event),
    onPointerUp: (event) => pointerUp(state, event),
    onPointerCancel: (event) => pointerCancel(state, event),
    onKeyDown: (event) => keyDown(state, event),
    toggle: () => deps.commit({collapsed: !deps.getLayout().collapsed}),
  };
}
