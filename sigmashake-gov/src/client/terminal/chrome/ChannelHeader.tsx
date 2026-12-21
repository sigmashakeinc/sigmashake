import {useId, useRef, useState, type ReactNode, type RefObject} from "react";
import {Glyph} from "./Glyph";
import {workspaceInitials} from "./workspaceRailModel";
import {BrandLogo} from "../../brand/BrandLogo";
import type {AnchorRect} from "../contextMenuPosition";
import {Toggle} from "../../components/ui/toggle";
import {useDismiss} from "../../components/shell/useDismiss";
import type {GateName, GatePrio} from "../paneTree";

const GATE_SWITCHES: ReadonlyArray<{gate: GateName; label: string}> = [
  {gate: "build", label: "Build"},
  {gate: "test", label: "Test"},
  {gate: "push", label: "Push"},
];

export interface ChannelHeaderProps {
  name: string;
  windowNumber?: number | null;
  topic: string;
  onSplit: () => void;
  onSearch: () => void;
  detailOpen: boolean;
  onToggleDetail: () => void;
  moreOpen: boolean;
  onToggleMore: (anchor: AnchorRect) => void;
  drawerOpen: boolean;
  onToggleDrawer: () => void;
  alert?: ReactNode;
  workspaceName?: string;
  onOpenWorkspaces?: () => void;
  workingDir?: ReactNode;
  windowId?: string;
  gatePrio?: GatePrio;
  onGatePrio?: (windowId: string, gate: GateName, on: boolean) => void;
  sessionEnv?: ReactNode;
  children?: ReactNode;
}

export interface GatePanelState {
  open: boolean;
  onToggle: () => void;
  panelId: string;
  rootRef: RefObject<HTMLDivElement | null>;
  buttonRef: RefObject<HTMLButtonElement | null>;
}

export interface ChannelHeaderViewProps extends ChannelHeaderProps {
  gatePanel?: GatePanelState;
}

const CLOSED_GATE_PANEL: GatePanelState = {
  open: false,
  onToggle: () => {},
  panelId: "",
  rootRef: { current: null },
  buttonRef: { current: null },
};

interface GatePrioControlProps {
  windowId: string;
  gatePrio?: GatePrio;
  onGatePrio: (windowId: string, gate: GateName, on: boolean) => void;
  panel: GatePanelState;
}

function GatePrioControl({ windowId, gatePrio, onGatePrio, panel }: GatePrioControlProps) {
  const gateOn = GATE_SWITCHES.filter(({ gate }) => gatePrio?.[gate] === true).length;
  const countId = `${panel.panelId}-count`;
  return (
    <div className="term-gateprio-wrap" ref={panel.rootRef}>
      <button
        type="button"
        className="ss-iconbtn term-gateprio-btn"
        aria-label="Queue priority"
        aria-expanded={panel.open}
        aria-controls={panel.panelId}
        aria-describedby={gateOn > 0 ? countId : undefined}
        title="Queue priority"
        ref={panel.buttonRef}
        onClick={panel.onToggle}
      >
        <Glyph name="chevron" size={16} />
        {gateOn > 0 && (
          <>
            <span className="term-gateprio-count" aria-hidden="true">{gateOn}</span>
            <span id={countId} className="sr-only">{gateOn} on</span>
          </>
        )}
      </button>
      <div
        id={panel.panelId}
        role="group"
        aria-label="Gate priority"
        className={panel.open ? "term-gateprio term-gateprio-open" : "term-gateprio"}
      >
        {GATE_SWITCHES.map(({ gate, label }) => (
          <label key={gate} className="term-gateprio-item">
            <span className="term-gateprio-label" aria-hidden="true">{label}</span>
            <Toggle
              size="sm"
              label={label}
              title={`Jobs from this window go first in the ${gate} queue`}
              checked={gatePrio?.[gate] === true}
              onChange={(on) => onGatePrio(windowId, gate, on)}
            />
          </label>
        ))}
      </div>
    </div>
  );
}

export function searchShortcutLabel(): string {
  const platform = typeof navigator !== "undefined" ? navigator.platform : undefined;
  return platform !== undefined && /mac|iphone|ipad/i.test(platform) ? "⌘K" : "Ctrl K";
}

export function ChannelHeader(props: ChannelHeaderProps) {
  const [gateOpen, setGateOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const panelId = useId();
  useDismiss(gateOpen, setGateOpen, rootRef, buttonRef);
  return (
    <ChannelHeaderView
      {...props}
      gatePanel={{
        open: gateOpen,
        onToggle: () => setGateOpen((open) => !open),
        panelId,
        rootRef,
        buttonRef,
      }}
    />
  );
}

export function ChannelHeaderView({
  name,
  windowNumber,
  topic,
  onSplit,
  onSearch,
  detailOpen,
  onToggleDetail,
  moreOpen,
  onToggleMore,
  drawerOpen,
  onToggleDrawer,
  alert,
  workspaceName,
  onOpenWorkspaces,
  workingDir,
  windowId,
  gatePrio,
  onGatePrio,
  sessionEnv,
  children,
  gatePanel = CLOSED_GATE_PANEL,
}: ChannelHeaderViewProps) {
  return (
    <header className="ss-header term-header" aria-label="Session">
      <button
        type="button"
        className="ss-iconbtn ss-drawer-toggle"
        aria-label="Show the session list"
        aria-expanded={drawerOpen}
        onClick={onToggleDrawer}
      >
        <Glyph name="menu" />
      </button>
      {alert}
      {workspaceName !== undefined && onOpenWorkspaces !== undefined && (
        <button
          type="button"
          className="term-ws-narrow"
          data-testid="workspace-narrow"
          aria-haspopup="dialog"
          aria-label={`${workspaceName}, manage workspaces`}
          onClick={onOpenWorkspaces}
        >
          <span className="term-ws-name">{workspaceName}</span>
          <span className="term-ws-initials" aria-hidden="true">
            {workspaceInitials(workspaceName)}
          </span>
          <Glyph name="chevron" size={16} />
        </button>
      )}
      <h1 className="ss-header-title">
        {typeof windowNumber === "number" && (
          <span className="term-header-number">{windowNumber} </span>
        )}
        {name}
      </h1>
      {topic !== "" && (
        <p className="ss-header-topic" title={topic}>
          {topic}
        </p>
      )}
      {workingDir}
      {windowId !== undefined && onGatePrio !== undefined && (
        <GatePrioControl windowId={windowId} gatePrio={gatePrio} onGatePrio={onGatePrio} panel={gatePanel} />
      )}
      {sessionEnv}
      <div className="ss-header-actions">
        <button
          type="button"
          className="ss-iconbtn"
          aria-label="Split pane"
          title="Split pane"
          onClick={onSplit}
        >
          <Glyph name="split" />
        </button>
        <button
          type="button"
          className="ss-searchbar-box term-search"
          aria-label={`Search sessions and commands (${searchShortcutLabel()})`}
          aria-keyshortcuts="Meta+K Control+K"
          title="Search and commands (Ctrl+K)"
          onClick={onSearch}
        >
          <Glyph name="search" />
          <span className="ss-searchbar-text term-search-text">Search sessions and commands</span>
          <kbd className="ss-kbd term-search-kbd">{searchShortcutLabel()}</kbd>
        </button>
        <button
          type="button"
          className="ss-iconbtn"
          aria-label="Session details"
          aria-pressed={detailOpen}
          data-detail-toggle=""
          title="Session details"
          onClick={onToggleDetail}
        >
          <Glyph name="members" />
        </button>
        <button
          type="button"
          className="ss-iconbtn"
          aria-label="More session actions"
          aria-haspopup="menu"
          aria-expanded={moreOpen}
          title="More"
          onPointerDown={(e) => {
            if (moreOpen) e.stopPropagation();
          }}
          onClick={(e) => onToggleMore(e.currentTarget.getBoundingClientRect())}
        >
          <Glyph name="more" />
        </button>
      </div>
      <BrandLogo size={28} className="term-header-logo" />
      {children}
    </header>
  );
}
