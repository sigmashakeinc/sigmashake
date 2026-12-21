import {
  useCallback,
  useRef,
  useState,
  type CSSProperties,
  type ReactElement,
  type ReactNode,
} from "react";
import type { WindowListPosition } from "../keymap/types";
import { postUiPrefChange } from "../uiPrefsBridgeClient";
import { browserStorage } from "./sessionSidebarModel";
import { SidebarResizeHandle } from "./SidebarResizeHandle";
import {
  PERSONA_DEFAULT_WIDTH_PX,
  SIDE_PANE_MIN_WIDTH_PX,
  SIDE_PANE_RAIL_WIDTH_PX,
  fitPersonaPane,
  dockChoiceLayout,
  loadLayout,
  parseLayoutJson,
  personaMaxDragPx,
  saveLayout,
  sessionsHandleReservePx,
  setWidth,
  setPersonaOn,
  sideOf,
  swapSides,
  toggleCollapsed,
  type PaneSide,
  type SidePaneId,
  type SidePaneLayout,
} from "./sidePaneLayout";
import { SIDEBAR_DEFAULT_WIDTH_PX, type WidthBounds } from "./sidebarWidth";

export const PERSONA_WIDTH_CSS_VAR = "--term-persona-w";
const PANE_TITLE: Record<SidePaneId, string> = { persona: "Persona", sessions: "Sessions" };

export interface SessionsWidthInput {
  readonly widthPx: number | null;
  readonly viewportWidthPx: number;
  readonly reservedPx: number;
}

export interface SidePanes {
  readonly layout: SidePaneLayout;
  readonly active: boolean;
  readonly sessionsSide: PaneSide;
  readonly personaPx: number | null;
  readonly personaRail: boolean;
  readonly personaNoRoom: boolean;
  readonly personaOn: boolean;
  readonly personaReservePx: number;
  readonly personaBounds: WidthBounds;
  readonly setPersona: (on: boolean) => void;
  readonly swap: () => void;
  readonly toggle: (pane: SidePaneId) => void;
  readonly chooseDock: (target: WindowListPosition | undefined) => void;
  readonly applyFromParent: (raw: string | null) => void;
  readonly commitPersona: (widthPx: number) => void;
  readonly resetPersona: () => void;
  readonly appVars: CSSProperties;
}

function sessionsPaneWidth(layout: SidePaneLayout, sessions: SessionsWidthInput): number {
  if (layout.collapsed.sessions) return SIDE_PANE_RAIL_WIDTH_PX;
  return sessions.widthPx ?? SIDEBAR_DEFAULT_WIDTH_PX;
}

interface PersonaGeometry {
  readonly px: number | null;
  readonly rail: boolean;
  readonly noRoom: boolean;
  readonly bounds: WidthBounds;
}

function personaGeometry(
  layout: SidePaneLayout,
  sessions: SessionsWidthInput,
  active: boolean,
  sessionsPx: number,
): PersonaGeometry {
  const fit = active
    ? fitPersonaPane(layout, sessions.viewportWidthPx, sessions.reservedPx, sessionsPx)
    : null;
  return {
    px: fit === null ? null : fit.px,
    rail: fit !== null && fit.rail,
    noRoom: fit !== null && fit.noRoom,
    bounds: {
      minPx: SIDE_PANE_MIN_WIDTH_PX,
      maxPx: personaMaxDragPx(sessions.viewportWidthPx, sessions.reservedPx, sessionsPx),
      defaultPx: PERSONA_DEFAULT_WIDTH_PX,
    },
  };
}

function appVarsFor(active: boolean, personaPx: number | null): CSSProperties {
  return active ? ({ [PERSONA_WIDTH_CSS_VAR]: `${personaPx ?? 0}px` } as CSSProperties) : {};
}

function applyWhenChanged(
  current: SidePaneLayout,
  next: SidePaneLayout,
  apply: (layout: SidePaneLayout) => void,
): void {
  if (next !== current) apply(next);
}

function dockedLayoutFor(
  current: SidePaneLayout,
  target: WindowListPosition | undefined,
): SidePaneLayout {
  return target === undefined ? current : dockChoiceLayout(current, target);
}

export function useSidePanes(dock: WindowListPosition, sessions: SessionsWidthInput): SidePanes {
  const [layout, setLayout] = useState<SidePaneLayout>(() => loadLayout(browserStorage()));
  const layoutRef = useRef(layout);
  layoutRef.current = layout;
  const apply = useCallback((next: SidePaneLayout) => {
    layoutRef.current = next;
    setLayout(next);
    saveLayout(browserStorage(), next);
    postUiPrefChange({ pref: "sidePanes", value: JSON.stringify(next) });
  }, []);
  const applyFromParent = useCallback((raw: string | null) => {
    const parsed = parseLayoutJson(raw);
    if (parsed === null) return;
    layoutRef.current = parsed;
    setLayout(parsed);
  }, []);

  const active = dock === "left" || dock === "right";
  const sessionsPx = sessionsPaneWidth(layout, sessions);
  const persona = personaGeometry(layout, sessions, active, sessionsPx);
  const boundsMaxRef = useRef(persona.bounds.maxPx);
  boundsMaxRef.current = persona.bounds.maxPx;
  const viewportRef = useRef(sessions.viewportWidthPx);
  viewportRef.current = sessions.viewportWidthPx;

  const swap = useCallback(() => apply(swapSides(layoutRef.current)), [apply]);
  const setPersona = useCallback(
    (on: boolean) => {
      const next = setPersonaOn(layoutRef.current, on);
      applyWhenChanged(layoutRef.current, next, apply);
    },
    [apply],
  );
  const toggle = useCallback(
    (pane: SidePaneId) => apply(toggleCollapsed(layoutRef.current, pane)),
    [apply],
  );
  const chooseDock = useCallback(
    (target: WindowListPosition | undefined) =>
      applyWhenChanged(layoutRef.current, dockedLayoutFor(layoutRef.current, target), apply),
    [apply],
  );
  const commitPersona = useCallback(
    (widthPx: number) => {
      const room = Math.min(widthPx, boundsMaxRef.current);
      apply(setWidth(layoutRef.current, "persona", room, viewportRef.current));
    },
    [apply],
  );
  const resetPersona = useCallback(
    () => apply({ ...layoutRef.current, widths: { ...layoutRef.current.widths, persona: PERSONA_DEFAULT_WIDTH_PX } }),
    [apply],
  );

  return {
    layout,
    active,
    sessionsSide: sideOf(layout, "sessions"),
    personaPx: persona.px,
    personaRail: persona.rail,
    personaNoRoom: persona.noRoom,
    personaOn: layout.personaOn,
    personaReservePx: sessionsHandleReservePx(persona.px),
    personaBounds: persona.bounds,
    swap,
    toggle,
    chooseDock,
    applyFromParent,
    setPersona,
    commitPersona,
    resetPersona,
    appVars: appVarsFor(active, persona.px),
  };
}

export function SidePaneHeader({
  pane,
  side,
  collapsed,
  expandBlocked = false,
  onSwap,
  onToggle,
}: {
  pane: SidePaneId;
  side: PaneSide;
  collapsed: boolean;
  expandBlocked?: boolean;
  onSwap: () => void;
  onToggle: () => void;
}): ReactElement {
  const title = PANE_TITLE[pane];
  const collapseLabel = expandBlocked
    ? `No room to expand ${title} pane`
    : collapsed
      ? `Expand ${title} pane`
      : `Collapse ${title} pane`;
  const target: PaneSide = side === "left" ? "right" : "left";
  const outward = side === "left" ? "‹" : "›";
  const inward = side === "left" ? "›" : "‹";
  return (
    <div className="term-pane-head">
      <span className="term-pane-title">{title}</span>
      <button
        type="button"
        className="term-pane-btn term-pane-swap"
        aria-label={`Move ${title} to the ${target} side`}
        title={`Move ${title} to the ${target} side`}
        onClick={onSwap}
      >
        <span aria-hidden="true">{"⇄"}</span>
      </button>
      <button
        type="button"
        className="term-pane-btn term-pane-collapse"
        aria-label={collapseLabel}
        title={collapseLabel}
        aria-expanded={!collapsed}
        disabled={expandBlocked}
        onClick={onToggle}
      >
        <span aria-hidden="true">{collapsed ? inward : outward}</span>
      </button>
    </div>
  );
}

export function PersonaPaneFrame({
  panes,
  viewportWidthPx,
  children,
}: {
  panes: SidePanes;
  viewportWidthPx: number;
  children: ReactNode;
}): ReactElement {
  const { layout } = panes;
  const side = sideOf(layout, "persona");
  const collapsed = panes.personaRail;
  return (
    <aside
      className="term-persona"
      aria-label="Persona"
      data-side={side}
      data-collapsed={collapsed ? "" : undefined}
    >
      <SidePaneHeader
        pane="persona"
        side={side}
        collapsed={collapsed}
        expandBlocked={panes.personaNoRoom}
        onSwap={panes.swap}
        onToggle={() => panes.toggle("persona")}
      />
      {collapsed ? null : <div className="term-persona-body">{children}</div>}
      {collapsed ? null : (
        <SidebarResizeHandle
          widthPx={panes.personaPx}
          viewportWidthPx={viewportWidthPx}
          bounds={panes.personaBounds}
          edge={side === "left" ? "right" : "left"}
          cssVar={PERSONA_WIDTH_CSS_VAR}
          label="Resize persona pane"
          onCommit={panes.commitPersona}
          onReset={panes.resetPersona}
        />
      )}
    </aside>
  );
}
