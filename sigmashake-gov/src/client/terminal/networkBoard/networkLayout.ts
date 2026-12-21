import {after} from "../../lib/timers";
import {loadPrefs, putPrefs, type TerminalPrefsDocument} from "../prefsClient";
import {isRecord} from "./networkModel";

export const NETWORK_PREF_KEY = "network_board_layout";
export const NETWORK_LAYOUT_SAVE_DELAY_MS = 300;

export interface NetworkLayout {
  readonly collapsed: boolean;
}

export const DEFAULT_NETWORK_LAYOUT: NetworkLayout = {collapsed: true};

export function decodeNetworkLayout(prefs: unknown): NetworkLayout | null {
  if (!isRecord(prefs)) return null;
  const saved = prefs[NETWORK_PREF_KEY];
  if (!isRecord(saved)) return null;
  const collapsed = saved["collapsed"];
  return {collapsed: typeof collapsed === "boolean" ? collapsed : DEFAULT_NETWORK_LAYOUT.collapsed};
}

export interface NetworkLayoutStore {
  subscribe(listener: () => void): () => void;
  getSnapshot(): NetworkLayout;
  hydrate(): Promise<void>;
  toggle(): void;
}

export interface NetworkLayoutStoreOptions {
  load?: () => Promise<TerminalPrefsDocument | null>;
  put?: (partial: Record<string, unknown>) => Promise<TerminalPrefsDocument | null>;
  saveDelayMs?: number;
}

interface LayoutState {
  readonly load: () => Promise<TerminalPrefsDocument | null>;
  readonly put: (partial: Record<string, unknown>) => Promise<TerminalPrefsDocument | null>;
  readonly saveDelayMs: number;
  readonly listeners: Set<() => void>;
  layout: NetworkLayout;
  touched: boolean;
  timer: (() => void) | null;
  hydrating: Promise<void> | null;
}

function emit(state: LayoutState): void {
  for (const listener of [...state.listeners]) listener();
}

function save(state: LayoutState): void {
  state.timer = null;
  void (state.hydrating ?? Promise.resolve()).then(() => state.put({[NETWORK_PREF_KEY]: {collapsed: state.layout.collapsed}}));
}

function applyHydrated(state: LayoutState, doc: TerminalPrefsDocument | null): void {
  if (doc === null) return;
  const saved = decodeNetworkLayout(doc.prefs);
  if (saved !== null && !state.touched) state.layout = saved;
  emit(state);
}

function hydrate(state: LayoutState): Promise<void> {
  state.hydrating ??= state.load().then((doc) => applyHydrated(state, doc));
  return state.hydrating;
}

function toggle(state: LayoutState): void {
  state.layout = {collapsed: !state.layout.collapsed};
  state.touched = true;
  emit(state);
  if (state.timer !== null) state.timer();
  state.timer = after(state.saveDelayMs, () => save(state));
}

export function createNetworkLayoutStore(options: NetworkLayoutStoreOptions = {}): NetworkLayoutStore {
  const state: LayoutState = {
    load: options.load ?? loadPrefs,
    put: options.put ?? putPrefs,
    saveDelayMs: options.saveDelayMs ?? NETWORK_LAYOUT_SAVE_DELAY_MS,
    listeners: new Set<() => void>(),
    layout: DEFAULT_NETWORK_LAYOUT,
    touched: false,
    timer: null,
    hydrating: null,
  };
  return {
    subscribe: (listener) => {
      state.listeners.add(listener);
      return () => {
        state.listeners.delete(listener);
      };
    },
    getSnapshot: () => state.layout,
    hydrate: () => hydrate(state),
    toggle: () => toggle(state),
  };
}

let shared: NetworkLayoutStore | null = null;

export function sharedNetworkLayoutStore(): NetworkLayoutStore {
  shared ??= createNetworkLayoutStore();
  return shared;
}
