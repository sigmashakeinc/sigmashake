import type { CSSProperties } from "react";
import type { DrawerStatus } from "./useDrawerActions";
import { WorkspaceRow, type WorkspaceRowProps } from "./WorkspaceDrawerRow";
import type { DrawerWorkspace } from "./WorkspaceDrawer";

const iconBtn: CSSProperties = {
  background: "none",
  border: "none",
  cursor: "pointer",
  color: "var(--color-fg-3)",
  fontSize: 13,
  padding: "2px 4px",
  lineHeight: 1,
  borderRadius: 4,
};
const barStyle: CSSProperties = {
  display: "flex",
  alignItems: "center",
  justifyContent: "space-between",
  padding: "12px 16px",
  borderBottom: "1px solid var(--color-line-0)",
};
const titleStyle: CSSProperties = { fontWeight: 600, fontSize: 13, color: "var(--color-fg-0)" };
const listStyle: CSSProperties = { flex: 1, overflow: "auto", padding: 8 };
const emptyStyle: CSSProperties = { fontSize: 12, color: "var(--color-fg-3)", padding: 8 };

export function DrawerHeader({ titleId, onClose }: { titleId: string; onClose: () => void }) {
  return (
    <div style={barStyle}>
      <span id={titleId} style={titleStyle}>
        Workspaces
      </span>
      <button type="button" onClick={onClose} style={iconBtn} aria-label="Close">
        ×
      </button>
    </div>
  );
}

export interface DrawerListProps extends Omit<WorkspaceRowProps, "ws"> {
  workspaces: readonly DrawerWorkspace[];
  loaded: boolean;
}

export function DrawerList({ workspaces, loaded, ...row }: DrawerListProps) {
  return (
    <div style={listStyle}>
      {!loaded && <div style={emptyStyle}>Loading…</div>}
      {loaded && workspaces.length === 0 && <div style={emptyStyle}>No saved workspaces yet.</div>}
      {workspaces.map((ws) => (
        <WorkspaceRow key={ws.id} ws={ws} {...row} />
      ))}
    </div>
  );
}

export function DrawerLiveRegion({ status }: { status: DrawerStatus }) {
  return (
    <div role="status" aria-live="polite" data-testid="workspace-drawer-status" className="sr-only">
      <span key={status.count}>{status.text}</span>
    </div>
  );
}
