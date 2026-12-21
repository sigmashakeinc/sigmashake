export type SidePaneId = "persona" | "sessions";
export type PaneSide = "left" | "right";

export interface SidePaneLayout {
  readonly v: 1;
  readonly personaSide: PaneSide;
  readonly widths: { readonly persona: number; readonly sessions: number };
  readonly collapsed: { readonly persona: boolean; readonly sessions: boolean };
  readonly personaOn: boolean;
}

export const SIDE_PANES_STORAGE_KEY = "ssg.terminal.sidePanes.v1";
export const SIDE_PANES_MAX_CHARS = 2048;
export const SIDE_PANES_LEGACY_SESSIONS_KEY = "ssg.terminal.sidebarWidthPx.v1";
export const SIDE_PANE_MIN_WIDTH_PX = 220;
export const SIDE_PANE_MAX_WIDTH_PX = 640;
export const SIDE_PANE_MAX_VIEWPORT_RATIO = 0.45;
export const PERSONA_DEFAULT_WIDTH_PX = 320;
export const SESSIONS_DEFAULT_WIDTH_PX = 240;
export const SIDE_PANE_RAIL_WIDTH_PX = 40;
export const CENTER_MIN_WIDTH_PX = 480;
export const SIDE_PANE_NARROW_MAX_VIEWPORT_PX = 767;
export const SIDE_PANE_NUDGE_PX = 16;
export const SIDE_PANE_NUDGE_BIG_PX = 64;

export interface LayoutReader {
  getItem(key: string): string | null;
}
export interface LayoutWriter {
  setItem(key: string, value: string): void;
}

export function defaultLayout(): SidePaneLayout {
  return {
    v: 1,
    personaSide: "left",
    widths: { persona: PERSONA_DEFAULT_WIDTH_PX, sessions: SESSIONS_DEFAULT_WIDTH_PX },
    collapsed: { persona: false, sessions: false },
    personaOn: false,
  };
}

export function paneMaxWidthPx(viewportWidthPx: number): number {
  const byViewport = Number.isFinite(viewportWidthPx)
    ? Math.floor(viewportWidthPx * SIDE_PANE_MAX_VIEWPORT_RATIO)
    : SIDE_PANE_MAX_WIDTH_PX;
  return Math.max(SIDE_PANE_MIN_WIDTH_PX, Math.min(SIDE_PANE_MAX_WIDTH_PX, byViewport));
}

function clampPx(px: number, maxPx: number): number {
  return Math.min(maxPx, Math.max(SIDE_PANE_MIN_WIDTH_PX, Math.round(px)));
}

function storedWidth(raw: unknown, fallbackPx: number): number {
  return typeof raw === "number" && Number.isFinite(raw) && raw > 0
    ? clampPx(raw, SIDE_PANE_MAX_WIDTH_PX)
    : fallbackPx;
}

function isRecord(x: unknown): x is Record<string, unknown> {
  return typeof x === "object" && x !== null && !Array.isArray(x);
}

function layoutFromJson(parsed: unknown): SidePaneLayout {
  const base = defaultLayout();
  if (!isRecord(parsed) || parsed.v !== 1) return base;
  const widths = isRecord(parsed.widths) ? parsed.widths : {};
  const collapsed = isRecord(parsed.collapsed) ? parsed.collapsed : {};
  return {
    v: 1,
    personaSide: parsed.personaSide === "right" ? "right" : "left",
    widths: {
      persona: storedWidth(widths.persona, base.widths.persona),
      sessions: storedWidth(widths.sessions, base.widths.sessions),
    },
    collapsed: {
      persona: collapsed.persona === true,
      sessions: collapsed.sessions === true,
    },
    personaOn: parsed.personaOn === true,
  };
}

export function setPersonaOn(layout: SidePaneLayout, on: boolean): SidePaneLayout {
  return layout.personaOn === on ? layout : { ...layout, personaOn: on };
}

export function layoutJsonWithPersona(raw: unknown, on: boolean): string {
  const layout = parseLayoutJson(raw) ?? defaultLayout();
  return JSON.stringify(setPersonaOn(layout, on));
}

export function parseLayoutJson(raw: unknown): SidePaneLayout | null {
  if (typeof raw !== "string" || raw.length === 0 || raw.length > SIDE_PANES_MAX_CHARS) return null;
  try {
    const parsed: unknown = JSON.parse(raw);
    return isRecord(parsed) && parsed.v === 1 ? layoutFromJson(parsed) : null;
  } catch {
    return null;
  }
}

function legacySessionsWidth(storage: LayoutReader): number | null {
  const raw = storage.getItem(SIDE_PANES_LEGACY_SESSIONS_KEY);
  if (raw === null || raw === "") return null;
  const n = Number(raw);
  return Number.isFinite(n) && n > 0 ? clampPx(n, SIDE_PANE_MAX_WIDTH_PX) : null;
}

export function loadLayout(storage: LayoutReader | null | undefined): SidePaneLayout {
  if (!storage) return defaultLayout();
  try {
    const raw = storage.getItem(SIDE_PANES_STORAGE_KEY);
    if (raw === null) {
      const legacy = legacySessionsWidth(storage);
      const base = defaultLayout();
      return legacy === null ? base : { ...base, widths: { ...base.widths, sessions: legacy } };
    }
    return layoutFromJson(JSON.parse(raw));
  } catch {
    return defaultLayout();
  }
}

export function saveLayout(storage: LayoutWriter | null | undefined, layout: SidePaneLayout): void {
  if (!storage) return;
  try {
    storage.setItem(SIDE_PANES_STORAGE_KEY, JSON.stringify(layout));
  } catch {
  }
}

export function swapSides(layout: SidePaneLayout): SidePaneLayout {
  return { ...layout, personaSide: layout.personaSide === "left" ? "right" : "left" };
}

export function setSessionsSide(layout: SidePaneLayout, side: PaneSide): SidePaneLayout {
  const personaSide: PaneSide = side === "left" ? "right" : "left";
  return layout.personaSide === personaSide ? layout : { ...layout, personaSide };
}

export function dockChoiceLayout(
  layout: SidePaneLayout,
  target: PaneSide | "top" | "bottom",
): SidePaneLayout {
  return target === "left" || target === "right" ? setSessionsSide(layout, target) : layout;
}

export function setWidth(
  layout: SidePaneLayout,
  pane: SidePaneId,
  widthPx: number,
  viewportWidthPx: number,
): SidePaneLayout {
  const maxPx = paneMaxWidthPx(viewportWidthPx);
  const next = Number.isFinite(widthPx)
    ? clampPx(widthPx, maxPx)
    : Math.min(maxPx, pane === "persona" ? PERSONA_DEFAULT_WIDTH_PX : SESSIONS_DEFAULT_WIDTH_PX);
  return { ...layout, widths: { ...layout.widths, [pane]: next } };
}

export function toggleCollapsed(layout: SidePaneLayout, pane: SidePaneId): SidePaneLayout {
  return { ...layout, collapsed: { ...layout.collapsed, [pane]: !layout.collapsed[pane] } };
}

export function sideOf(layout: SidePaneLayout, pane: SidePaneId): PaneSide {
  if (pane === "persona") return layout.personaSide;
  return layout.personaSide === "left" ? "right" : "left";
}

export function fitPersonaPx(
  layout: SidePaneLayout,
  viewportWidthPx: number,
  reservedPx: number,
  sessionsPx: number,
): number | null {
  if (!layout.personaOn) return null;
  if (!Number.isFinite(viewportWidthPx) || viewportWidthPx <= SIDE_PANE_NARROW_MAX_VIEWPORT_PX) {
    return null;
  }
  const reserved = Number.isFinite(reservedPx) && reservedPx > 0 ? reservedPx : 0;
  const room = Math.floor(viewportWidthPx) - reserved - sessionsPx - CENTER_MIN_WIDTH_PX;
  if (layout.collapsed.persona) return room >= SIDE_PANE_RAIL_WIDTH_PX ? SIDE_PANE_RAIL_WIDTH_PX : null;
  const wanted = Math.min(layout.widths.persona, paneMaxWidthPx(viewportWidthPx));
  if (room >= wanted) return wanted;
  return room >= SIDE_PANE_MIN_WIDTH_PX ? room : null;
}

export interface PersonaFit {
  readonly px: number;
  readonly rail: boolean;
  readonly noRoom: boolean;
}

export function fitPersonaPane(
  layout: SidePaneLayout,
  viewportWidthPx: number,
  reservedPx: number,
  sessionsPx: number,
): PersonaFit | null {
  if (!layout.personaOn) return null;
  if (!Number.isFinite(viewportWidthPx) || viewportWidthPx <= SIDE_PANE_NARROW_MAX_VIEWPORT_PX) {
    return null;
  }
  const px = fitPersonaPx(layout, viewportWidthPx, reservedPx, sessionsPx);
  if (px === null) {
    return { px: SIDE_PANE_RAIL_WIDTH_PX, rail: true, noRoom: !layout.collapsed.persona };
  }
  return { px, rail: layout.collapsed.persona, noRoom: false };
}

export function sessionsHandleReservePx(personaPx: number | null): number {
  return personaPx !== null && Number.isFinite(personaPx) && personaPx > 0 ? personaPx : 0;
}

export function personaMaxDragPx(
  viewportWidthPx: number,
  reservedPx: number,
  sessionsPx: number,
): number {
  const reserved = Number.isFinite(reservedPx) && reservedPx > 0 ? reservedPx : 0;
  const room = Math.floor(viewportWidthPx) - reserved - sessionsPx - CENTER_MIN_WIDTH_PX;
  return Math.max(SIDE_PANE_MIN_WIDTH_PX, Math.min(paneMaxWidthPx(viewportWidthPx), room));
}
