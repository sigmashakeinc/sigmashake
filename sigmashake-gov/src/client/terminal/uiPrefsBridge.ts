import { DETAIL_PANE_STORAGE_KEY } from "./chrome/sessionSidebarModel";
import { SIDE_PANES_STORAGE_KEY, parseLayoutJson } from "./chrome/sidePaneLayout";
import {
  SIDEBAR_MAIN_MIN_WIDTH_PX,
  SIDEBAR_MAX_WIDTH_PX,
  clampSidebarWidthPx,
  clearSidebarWidthPx,
  loadSidebarWidthPx,
  saveSidebarWidthPx,
} from "./chrome/sidebarWidth";

export interface UiPrefs {
  readonly sidebarWidthPx: number | null;
  readonly detailOpen: boolean | null;
  readonly sidePanes: string | null;
}

export type UiPrefChange =
  | {readonly pref: "sidebarWidthPx"; readonly value: number | null}
  | {readonly pref: "detailOpen"; readonly value: boolean}
  | {readonly pref: "sidePanes"; readonly value: string};

export interface UiPrefsMessage extends UiPrefs {
  readonly source: "ssg-shell";
  readonly type: "ui-prefs";
}

export interface UiPrefsRequestMessage {
  readonly source: "ssg-terminal";
  readonly type: "ui-prefs-request";
}

export type UiPrefsChangedMessage = UiPrefChange & {
  readonly source: "ssg-terminal";
  readonly type: "ui-prefs-changed";
};

const PARENT_CLAMP_VIEWPORT_PX = SIDEBAR_MAX_WIDTH_PX + SIDEBAR_MAIN_MIN_WIDTH_PX;

export function clampBridgeWidthPx(value: unknown): number | null {
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) return null;
  return clampSidebarWidthPx(value, PARENT_CLAMP_VIEWPORT_PX);
}

function isRecord(data: unknown): data is Record<string, unknown> {
  return data !== null && typeof data === "object" && !Array.isArray(data);
}

function normalSidePanes(raw: unknown): string | null {
  const layout = parseLayoutJson(raw);
  return layout === null ? null : JSON.stringify(layout);
}

export function uiPrefsMessage(prefs: UiPrefs): UiPrefsMessage {
  return {
    source: "ssg-shell",
    type: "ui-prefs",
    sidebarWidthPx: prefs.sidebarWidthPx,
    detailOpen: prefs.detailOpen,
    sidePanes: normalSidePanes(prefs.sidePanes),
  };
}

export function uiPrefsRequestMessage(): UiPrefsRequestMessage {
  return {source: "ssg-terminal", type: "ui-prefs-request"};
}

export function uiPrefsChangedMessage(change: UiPrefChange): UiPrefsChangedMessage | null {
  if (change.pref === "sidebarWidthPx") {
    const value = change.value === null ? null : clampBridgeWidthPx(change.value);
    if (change.value !== null && value === null) return null;
    return {source: "ssg-terminal", type: "ui-prefs-changed", pref: "sidebarWidthPx", value};
  }
  if (change.pref === "sidePanes") {
    const value = normalSidePanes(change.value);
    return value === null
      ? null
      : {source: "ssg-terminal", type: "ui-prefs-changed", pref: "sidePanes", value};
  }
  if (typeof change.value !== "boolean") return null;
  return {source: "ssg-terminal", type: "ui-prefs-changed", pref: "detailOpen", value: change.value};
}

function hasUiPrefsKeys(data: Record<string, unknown>): boolean {
  const expected = Object.hasOwn(data, "sidePanes") ? 5 : 4;
  return Object.keys(data).length === expected;
}

function parseUiPrefsFields(
  data: Record<string, unknown>,
): {readonly sidebarWidthPx: number | null; readonly detailOpen: boolean | null} | null {
  const widthRaw = data["sidebarWidthPx"];
  let sidebarWidthPx: number | null = null;
  if (widthRaw !== null) {
    sidebarWidthPx = clampBridgeWidthPx(widthRaw);
    if (sidebarWidthPx === null) return null;
  }
  const detailRaw = data["detailOpen"];
  if (detailRaw !== null && typeof detailRaw !== "boolean") return null;
  return {sidebarWidthPx, detailOpen: detailRaw};
}

export function parseUiPrefsMessage(
  event: Pick<MessageEvent, "source" | "data">,
  parentWindow: Window,
): UiPrefs | null {
  if (event.source !== parentWindow) return null;
  const data = event.data;
  if (!isRecord(data) || !hasUiPrefsKeys(data)) return null;
  if (data["source"] !== "ssg-shell" || data["type"] !== "ui-prefs") return null;
  const fields = parseUiPrefsFields(data);
  if (fields === null) return null;
  const sidePanes = Object.hasOwn(data, "sidePanes") ? normalSidePanes(data["sidePanes"]) : null;
  return {...fields, sidePanes};
}

function parseUiPrefChange(message: Record<string, unknown>): UiPrefChange | null {
  const raw = message["value"];
  if (message["pref"] === "sidebarWidthPx") {
    if (raw === null) return {pref: "sidebarWidthPx", value: null};
    const value = clampBridgeWidthPx(raw);
    return value === null ? null : {pref: "sidebarWidthPx", value};
  }
  if (message["pref"] === "sidePanes") {
    const value = normalSidePanes(raw);
    return value === null ? null : {pref: "sidePanes", value};
  }
  if (message["pref"] === "detailOpen" && typeof raw === "boolean") {
    return {pref: "detailOpen", value: raw};
  }
  return null;
}

export function parseUiPrefsChanged(
  message: Record<string, unknown>,
): UiPrefsChangedMessage | null {
  if (Object.keys(message).length !== 4) return null;
  if (message["source"] !== "ssg-terminal" || message["type"] !== "ui-prefs-changed") return null;
  const change = parseUiPrefChange(message);
  if (change === null) return null;
  return {source: "ssg-terminal", type: "ui-prefs-changed", ...change};
}

export interface UiPrefsStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export function parentUiPrefsStorage(): UiPrefsStorage | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

export function loadUiPrefs(storage: UiPrefsStorage | null | undefined): UiPrefs {
  const sidebarWidthPx = loadSidebarWidthPx(storage, PARENT_CLAMP_VIEWPORT_PX);
  let detailOpen: boolean | null = null;
  try {
    const raw = storage?.getItem(DETAIL_PANE_STORAGE_KEY);
    if (raw === "1") detailOpen = true;
    else if (raw === "0") detailOpen = false;
  } catch {
  }
  return {sidebarWidthPx, detailOpen, sidePanes: loadSidePanes(storage)};
}

function loadSidePanes(storage: UiPrefsStorage | null | undefined): string | null {
  try {
    return normalSidePanes(storage?.getItem(SIDE_PANES_STORAGE_KEY));
  } catch {
    return null;
  }
}

export function saveUiPrefChange(
  storage: UiPrefsStorage | null | undefined,
  change: UiPrefChange,
): void {
  if (!storage) return;
  if (change.pref === "sidebarWidthPx") {
    if (change.value === null) clearSidebarWidthPx(storage);
    else saveSidebarWidthPx(storage, change.value);
    return;
  }
  if (change.pref === "sidePanes") {
    const value = normalSidePanes(change.value);
    if (value === null) return;
    try {
      storage.setItem(SIDE_PANES_STORAGE_KEY, value);
    } catch {
    }
    return;
  }
  try {
    storage.setItem(DETAIL_PANE_STORAGE_KEY, change.value ? "1" : "0");
  } catch {
  }
}
