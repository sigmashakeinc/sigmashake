import {type ReactNode} from "react";
import type {AnchorRect} from "./contextMenuPosition";
import type {
  FactoryMetrics,
  FactoryMetricValue,
} from "./useFactoryMetrics";
import {FACTORY_METRIC_UNKNOWN} from "./useFactoryMetrics";
import {
  OverflowMenu,
  type OverflowMenuItem,
} from "./OverflowMenu";
import {Glyph} from "./chrome/Glyph";

export interface TerminalHeaderProps {
  factoryMetrics: FactoryMetrics;
  newSessionReady: boolean;
  onNewSession: () => void;
  overflowItems: OverflowMenuItem[];
  overflowMenuOpen: boolean;
  onOverflowMenuClose: () => void;
  onOverflowMenuToggle?: ((anchor: AnchorRect) => void) | undefined;
  overflowAnchorRect?: AnchorRect | null | undefined;
  statusItems?: ReactNode;
  alerts?: ReactNode;
}

export interface MetricChip {
  key: string;
  label: string;
  value: FactoryMetricValue;
  title?: string | undefined;
  action?: MetricChipAction | undefined;
}

export type TerminalNavDest = "audit-block" | "audit-ask" | "agents";

export type MetricChipAction =
  | {
      kind: "nav";
      dest: TerminalNavDest;
      path: "/audit?decision=block" | "/audit?decision=ask" | "/agents";
      hint: string;
    }
  | {
      kind: "overflow";
      itemId: "sessions" | "workspaces";
      hint: string;
    };

export function visibleMetricChips(metrics: FactoryMetrics): MetricChip[] {
  const chips: MetricChip[] = [
    {key: "allowed", label: "Allowed", value: metrics.allowed},
    {
      key: "blocked",
      label: "Blocked",
      value: metrics.blocked,
      action: {
        kind: "nav",
        dest: "audit-block",
        path: "/audit?decision=block",
        hint: "view blocked decisions",
      },
    },
    {
      key: "asks",
      label: "Asks",
      value: metrics.asks,
      title: "escalations raised",
      action: {
        kind: "nav",
        dest: "audit-ask",
        path: "/audit?decision=ask",
        hint: "view held decisions",
      },
    },
    {key: "force", label: "Force", value: metrics.force},
    {key: "total", label: "Total", value: metrics.total},
    {
      key: "sessions",
      label: "Sessions",
      value: metrics.sessions,
      title:
        metrics.dormantSessions === FACTORY_METRIC_UNKNOWN
          ? undefined
          : `${metrics.dormantSessions} dormant`,
      action: {
        kind: "overflow",
        itemId: "sessions",
        hint: "choose a session",
      },
    },
    {
      key: "agents",
      label: "Agents",
      value: metrics.agents,
      action: {
        kind: "nav",
        dest: "agents",
        path: "/agents",
        hint: "view agents",
      },
    },
    {
      key: "workspaces",
      label: "Workspaces",
      value: metrics.workspaces,
      action: {
        kind: "overflow",
        itemId: "workspaces",
        hint: "open workspaces and layouts",
      },
    },
  ];
  return chips.filter((chip) => chip.value !== FACTORY_METRIC_UNKNOWN);
}

export function hasInteractiveMetrics(metrics: FactoryMetrics): boolean {
  return visibleMetricChips(metrics).length > 0;
}

export function navigateFromTerminal(dest: TerminalNavDest, path: string): void {
  const embedded = window.parent !== window;
  if (embedded) {
    window.parent.postMessage(
      {source: "ssg-terminal", type: "nav", dest},
      "*",
    );
    return;
  }
  window.location.assign(path);
}

export function TerminalHeader({
  factoryMetrics: _factoryMetrics,
  newSessionReady,
  onNewSession,
  overflowItems,
  overflowMenuOpen,
  onOverflowMenuClose,
  onOverflowMenuToggle,
  overflowAnchorRect,
  statusItems,
  alerts,
}: TerminalHeaderProps) {
  return (
    <>
      <header
        className="ss-sidebar-header term-sidebar-header"
        data-terminal-tour="header"
      >
        <button
          type="button"
          className="term-sidebar-title"
          aria-haspopup="menu"
          aria-expanded={overflowMenuOpen}
          onPointerDown={(e) => {
            if (overflowMenuOpen) e.stopPropagation();
          }}
          onClick={(e) =>
            onOverflowMenuToggle?.(e.currentTarget.getBoundingClientRect())}
        >
          <span>SS Terminal</span>
          <Glyph name="chevron" size={16} />
        </button>
        <OverflowMenu
          items={overflowItems}
          open={overflowMenuOpen}
          onClose={onOverflowMenuClose}
          anchor="sidebar"
          anchorRect={overflowAnchorRect}
        />
      </header>
      {alerts}
      <div className="ss-sidebar-body term-sidebar-body">
        <button
          type="button"
          className="ss-channel term-new"
          disabled={!newSessionReady}
          aria-disabled={!newSessionReady}
          style={!newSessionReady
            ? {cursor: "not-allowed", opacity: 0.55}
            : undefined}
          onClick={onNewSession}
          aria-label="Create new window"
          data-terminal-tour="new-session"
        >
          <span className="ss-channel-glyph" aria-hidden="true">+</span>
          <span className="ss-channel-name"><span>New Window</span></span>
        </button>
        {statusItems}
      </div>
    </>
  );
}
