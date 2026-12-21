import { useCallback, useSyncExternalStore } from "react";
import { browserLocalStorage, type KeyValueStorage } from "./usePaneViewMode";

export const PANE_BROWSER_URL_STORAGE_KEY = "ssg.terminal.paneBrowserUrls.v1";
export const PANE_BROWSER_URL_MAX_ENTRIES = 200;
export const PANE_BROWSER_URL_MAX_CHARS = 2048;

export type PaneBrowserUrlMap = Readonly<Record<string, string>>;

function dictionary(entries: Iterable<readonly [string, string]>): Record<string, string> {
  const out: Record<string, string> = Object.create(null);
  for (const [paneId, url] of entries) out[paneId] = url;
  return out;
}

export function parsePaneBrowserUrls(raw: string | null): PaneBrowserUrlMap {
  if (typeof raw !== "string" || raw === "") return {};
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return {};
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) return {};
  const kept = Object.entries(parsed).filter(
    (entry): entry is [string, string] =>
      typeof entry[1] === "string" && entry[1] !== "" && entry[1].length <= PANE_BROWSER_URL_MAX_CHARS,
  );
  return dictionary(kept);
}

function urlOf(map: PaneBrowserUrlMap, paneId: string): string {
  const value: unknown = map[paneId];
  return typeof value === "string" ? value : "";
}

function withPaneBrowserUrl(map: PaneBrowserUrlMap, paneId: string, url: string): PaneBrowserUrlMap {
  const next = dictionary(Object.entries(map).filter(([id]) => id !== paneId));
  if (url !== "") next[paneId] = url;
  return dictionary(Object.entries(next).slice(-PANE_BROWSER_URL_MAX_ENTRIES));
}

function readStored(storage: KeyValueStorage | null): PaneBrowserUrlMap | null {
  if (storage === null) return null;
  try {
    return parsePaneBrowserUrls(storage.getItem(PANE_BROWSER_URL_STORAGE_KEY));
  } catch {
    return null;
  }
}

function writeStored(storage: KeyValueStorage | null, map: PaneBrowserUrlMap): void {
  if (storage === null) return;
  try {
    storage.setItem(PANE_BROWSER_URL_STORAGE_KEY, JSON.stringify(map));
  } catch {
    return;
  }
}

let memory: PaneBrowserUrlMap | null = null;
const listeners = new Set<() => void>();

function currentMap(): PaneBrowserUrlMap {
  if (memory === null) memory = readStored(browserLocalStorage()) ?? {};
  return memory;
}

function notify(): void {
  for (const listener of listeners) listener();
}

function onStorageEvent(event: Event): void {
  const key: unknown = Reflect.get(event, "key");
  if (key !== PANE_BROWSER_URL_STORAGE_KEY && key !== null) return;
  const newValue: unknown = Reflect.get(event, "newValue");
  memory = parsePaneBrowserUrls(typeof newValue === "string" ? newValue : null);
  notify();
}

function subscribe(listener: () => void): () => void {
  if (listeners.size === 0) {
    memory = readStored(browserLocalStorage()) ?? memory;
    if (typeof globalThis.addEventListener === "function") {
      globalThis.addEventListener("storage", onStorageEvent);
    }
  }
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && typeof globalThis.removeEventListener === "function") {
      globalThis.removeEventListener("storage", onStorageEvent);
    }
  };
}

export function setPaneBrowserUrl(paneId: string, url: string): void {
  if (url.length > PANE_BROWSER_URL_MAX_CHARS) return;
  const storage = browserLocalStorage();
  const base = readStored(storage) ?? currentMap();
  const next = withPaneBrowserUrl(base, paneId, url);
  writeStored(storage, next);
  memory = next;
  notify();
}

export function usePaneBrowserUrl(paneId: string): [string, (url: string) => void] {
  const url = useSyncExternalStore(
    subscribe,
    () => urlOf(currentMap(), paneId),
    () => "",
  );
  const setUrl = useCallback(
    (next: string) => {
      setPaneBrowserUrl(paneId, next);
    },
    [paneId],
  );
  return [url, setUrl];
}
