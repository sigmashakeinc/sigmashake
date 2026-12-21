import type { ReactNode } from "react";
import { Glyph } from "./Glyph";
import { workspaceInitials, workspaceLabel, type WorkspaceSummary } from "./workspaceRailModel";

interface RailButtonProps {
  label: string;
  tabStop: boolean;
  selected?: boolean;
  data: Record<`data-${string}`, string>;
  itemRef: (el: HTMLButtonElement | null) => void;
  onFocus: () => void;
  onClick: () => void;
  children: ReactNode;
}

function RailButton({ label, tabStop, selected = false, data, itemRef, onFocus, onClick, children }: RailButtonProps) {
  return (
    <button
      ref={itemRef}
      type="button"
      className="ss-rail-item"
      data-tip={label}
      aria-label={label}
      tabIndex={tabStop ? 0 : -1}
      {...data}
      {...(selected ? { "aria-current": "true" as const, "data-selected": "" } : {})}
      onFocus={onFocus}
      onClick={onClick}
    >
      <span className="ss-rail-pill" aria-hidden="true" />
      <span className="ss-rail-icon" aria-hidden="true">
        {children}
      </span>
    </button>
  );
}

export interface RailItemProps {
  ws: WorkspaceSummary;
  selected: boolean;
  tabStop: boolean;
  itemRef: (el: HTMLButtonElement | null) => void;
  onFocus: () => void;
  onSelect: (ws: WorkspaceSummary) => void;
}

export function RailItem({ ws, selected, tabStop, itemRef, onFocus, onSelect }: RailItemProps) {
  return (
    <RailButton
      label={workspaceLabel(ws)}
      tabStop={tabStop}
      selected={selected}
      data={{ "data-workspace-id": ws.id }}
      itemRef={itemRef}
      onFocus={onFocus}
      onClick={() => onSelect(ws)}
    >
      {workspaceInitials(ws.name)}
    </RailButton>
  );
}

export interface RailNewItemProps {
  tabStop: boolean;
  itemRef: (el: HTMLButtonElement | null) => void;
  onFocus: () => void;
  onNew: () => void;
}

export function RailNewItem({ tabStop, itemRef, onFocus, onNew }: RailNewItemProps) {
  return (
    <RailButton
      label="New workspace"
      tabStop={tabStop}
      data={{ "data-workspace-new": "" }}
      itemRef={itemRef}
      onFocus={onFocus}
      onClick={onNew}
    >
      <Glyph name="plus" size={20} />
    </RailButton>
  );
}
