import { useRailTipDismiss } from "../../components/shell/useRailTipDismiss";
import { Glyph } from "./Glyph";
import { RailItem, RailNewItem } from "./WorkspaceRailItem";
import { useRailKeyNav } from "./useRailKeyNav";
import { useRailStatus } from "./useRailStatus";
import { useRailSwitch } from "./useRailSwitch";
import type { SwitchStatus } from "./useWorkspaceSwitching";
import { activeWorkspaceIndex, activeWorkspaceName, railWorkspaces, type WorkspaceSummary } from "./workspaceRailModel";

export interface WorkspaceRailProps<W extends WorkspaceSummary> {
  workspaces: readonly W[];
  activeId: string | null;
  hide?: (ws: W) => boolean;
  onSwitch: (wsId: string) => Promise<SwitchStatus>;
  onNew: () => void;
}

export function WorkspaceRail<W extends WorkspaceSummary>({
  workspaces,
  activeId,
  hide,
  onSwitch,
  onNew,
}: WorkspaceRailProps<W>) {
  const shown = railWorkspaces(workspaces, activeId, hide);
  const activeIdx = activeWorkspaceIndex(shown, activeId);
  const nav = useRailKeyNav(shown.length + 1, activeIdx, activeId);
  const { status, say } = useRailStatus(activeId, shown);
  const { busy, select } = useRailSwitch(activeId, onSwitch, say);
  useRailTipDismiss();
  const itemRef = (index: number) => (el: HTMLButtonElement | null) => {
    nav.itemRefs.current[index] = el;
  };

  return (
    <nav
      className="ss-rail term-ws-rail"
      aria-label="Workspaces"
      aria-busy={busy}
      data-testid="workspace-rail"
      onKeyDown={nav.onKeyDown}
    >
      {shown.map((ws, index) => (
        <RailItem
          key={ws.id}
          ws={ws}
          selected={index === activeIdx}
          tabStop={index === nav.tabStop}
          itemRef={itemRef(index)}
          onFocus={() => nav.setRoving(index)}
          onSelect={(item) => void select(item)}
        />
      ))}
      <span className="ss-rail-sep" aria-hidden="true" />
      <RailNewItem
        tabStop={shown.length === nav.tabStop}
        itemRef={itemRef(shown.length)}
        onFocus={() => nav.setRoving(shown.length)}
        onNew={onNew}
      />
      <div className="sr-only" role="status" aria-live="polite">
        <span key={status.count}>{status.text}</span>
      </div>
    </nav>
  );
}

export function WorkspaceHeader({
  workspaces,
  activeId,
  onOpen,
}: {
  workspaces: readonly WorkspaceSummary[];
  activeId: string | null;
  onOpen: () => void;
}) {
  const name = activeWorkspaceName(workspaces, activeId);
  return (
    <header className="ss-sidebar-header term-sidebar-header term-ws-header" data-testid="workspace-header">
      <button
        type="button"
        className="term-sidebar-title"
        aria-haspopup="dialog"
        aria-label={`${name}, manage workspaces`}
        onClick={onOpen}
      >
        <span className="term-ws-name">{name}</span>
        <Glyph name="chevron" size={16} />
      </button>
    </header>
  );
}
