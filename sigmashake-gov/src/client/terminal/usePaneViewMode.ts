import { useCallback, useSyncExternalStore } from "react";

export type PaneViewMode = "terminal" | "chat" | "browser" | "preview";

export type PaneViewModeMap = Readonly<Record<string, PaneViewMode>>;

export interface KeyValueStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

export const PANE_VIEW_MODE_STORAGE_KEY = "ssg.terminal.paneViewModes.v1";

export const DEFAULT_PANE_VIEW_MODE: PaneViewMode = "terminal";

export const PANE_VIEW_MODE_MAX_ENTRIES = 200;

export function isPaneViewMode(value: unknown): value is PaneViewMode {
  return value === "terminal" || value === "chat" || value === "browser" || value === "preview";
}

const NEXT_PANE_VIEW_MODE: Readonly<Record<PaneViewMode, PaneViewMode>> = {
  terminal: "chat",
  chat: "browser",
  browser: "preview",
  preview: "terminal",
};

export function nextPaneViewMode(mode: PaneViewMode): PaneViewMode {
  return NEXT_PANE_VIEW_MODE[mode];
}

export function isKeyValueStorage(value: unknown): value is KeyValueStorage {
  return (
    typeof value === "object" &&
    value !== null &&
    "getItem" in value &&
    typeof value.getItem === "function" &&
    "setItem" in value &&
    typeof value.setItem === "function"
  );
}

export function parsePaneViewModes(raw: string | null | undefined): PaneViewModeMap {
  if (typeof raw !== "string" || raw === "") return {};
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return {};
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) return {};
  const out: Record<string, PaneViewMode> = {};
  for (const [paneId, value] of Object.entries(parsed)) {
    if (paneId === "__proto__") continue;
    if (isPaneViewMode(value)) out[paneId] = value;
  }
  return out;
}

export function paneViewModeOf(map: PaneViewModeMap, paneId: string): PaneViewMode {
  const value: unknown = map[paneId];
  return isPaneViewMode(value) ? value : DEFAULT_PANE_VIEW_MODE;
}

export function withPaneViewMode(
  map: PaneViewModeMap,
  paneId: string,
  mode: PaneViewMode,
): PaneViewModeMap {
  const next: Record<string, PaneViewMode> = { ...map };
  delete next[paneId];
  if (mode !== DEFAULT_PANE_VIEW_MODE) next[paneId] = mode;
  return next;
}

export function pruneForStorage(map: PaneViewModeMap): PaneViewModeMap {
  const kept = Object.entries(map).filter(([, mode]) => mode !== DEFAULT_PANE_VIEW_MODE);
  return Object.fromEntries(kept.slice(-PANE_VIEW_MODE_MAX_ENTRIES));
}

function tryReadPaneViewModes(storage: KeyValueStorage): PaneViewModeMap | null {
  try {
    return parsePaneViewModes(storage.getItem(PANE_VIEW_MODE_STORAGE_KEY));
  } catch {
    return null;
  }
}

export function readPaneViewModes(storage: KeyValueStorage | null): PaneViewModeMap {
  if (storage === null) return {};
  return tryReadPaneViewModes(storage) ?? {};
}

export function writePaneViewModes(storage: KeyValueStorage | null, map: PaneViewModeMap): boolean {
  if (storage === null) return false;
  try {
    storage.setItem(PANE_VIEW_MODE_STORAGE_KEY, JSON.stringify(map));
    return true;
  } catch {
    return false;
  }
}

export function browserLocalStorage(): KeyValueStorage | null {
  try {
    const store: unknown = globalThis.localStorage;
    return isKeyValueStorage(store) ? store : null;
  } catch {
    return null;
  }
}

export function commitPaneViewMode(
  storage: KeyValueStorage | null,
  base: PaneViewModeMap,
  paneId: string,
  mode: PaneViewMode,
): PaneViewModeMap {
  if (storage === null) return pruneForStorage(withPaneViewMode(base, paneId, mode));
  const stored = tryReadPaneViewModes(storage);
  const next = pruneForStorage(withPaneViewMode(stored ?? base, paneId, mode));
  if (stored !== null) writePaneViewModes(storage, next);
  return next;
}

let cache: PaneViewModeMap | null = null;
const listeners = new Set<() => void>();

function currentMap(): PaneViewModeMap {
  if (cache === null) cache = readPaneViewModes(browserLocalStorage());
  return cache;
}

function resetCache(): void {
  const storage = browserLocalStorage();
  if (storage !== null && tryReadPaneViewModes(storage) !== null) cache = null;
}

export function currentPaneViewModes(): PaneViewModeMap {
  return currentMap();
}

function notify(): void {
  for (const listener of listeners) listener();
}

function onStorageEvent(event: Event): void {
  const key: unknown = Reflect.get(event, "key");
  if (key !== PANE_VIEW_MODE_STORAGE_KEY && key !== null) return;
  const newValue: unknown = Reflect.get(event, "newValue");
  cache = parsePaneViewModes(typeof newValue === "string" ? newValue : null);
  notify();
}

export function subscribePaneViewModes(listener: () => void): () => void {
  if (listeners.size === 0) {
    resetCache();
    if (typeof globalThis.addEventListener === "function") {
      globalThis.addEventListener("storage", onStorageEvent);
    }
  }
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      if (typeof globalThis.removeEventListener === "function") {
        globalThis.removeEventListener("storage", onStorageEvent);
      }
      resetCache();
    }
  };
}

export function setPaneViewMode(paneId: string, mode: PaneViewMode): void {
  cache = commitPaneViewMode(browserLocalStorage(), currentMap(), paneId, mode);
  notify();
}

export function usePaneViewMode(
  paneId: string,
): [PaneViewMode, (mode: PaneViewMode) => void] {
  const mode = useSyncExternalStore(
    subscribePaneViewModes,
    () => paneViewModeOf(currentMap(), paneId),
    () => DEFAULT_PANE_VIEW_MODE,
  );
  const setMode = useCallback(
    (next: PaneViewMode) => {
      setPaneViewMode(paneId, next);
    },
    [paneId],
  );
  return [mode, setMode];
}
