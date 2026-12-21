import { useId, type CSSProperties } from "react";
import { useRowCore, useRowDelete, useRowLoad, useRowRename } from "./useDrawerRow";
import { workspaceWindowCount } from "./workspaceRailModel";
import { ProblemLine } from "./WorkspaceDrawerProblem";
import { DeleteConfirm, RenameForm, RowActions, RowSummary } from "./WorkspaceDrawerRowParts";
import { announceWorkspaceChange } from "./workspaceBroadcast";
import { WorkspaceCreateForm } from "./WorkspaceCreateForm";
import type { DrawerWorkspace } from "./WorkspaceDrawer";

export interface WorkspaceRowProps {
  ws: DrawerWorkspace;
  activeId: string | null;
  formatUpdated: (iso: string) => string;
  onLoad: (wsId: string) => Promise<string | null>;
  onRename: (ws: DrawerWorkspace, raw: string) => Promise<string | null>;
  onDelete: (ws: DrawerWorkspace) => Promise<string | null>;
  onRefresh: () => Promise<void>;
}

function rowStyle(isActive: boolean): CSSProperties {
  return {
    padding: "7px 8px",
    borderRadius: 6,
    marginBottom: 2,
    background: isActive ? "color-mix(in oklab, var(--color-hig-blue) 8%, transparent)" : "transparent",
    border: isActive
      ? "1px solid color-mix(in oklab, var(--color-hig-blue) 25%, transparent)"
      : "1px solid transparent",
  };
}

export function WorkspaceRow({ ws, activeId, formatUpdated, onLoad, onRename, onDelete, onRefresh }: WorkspaceRowProps) {
  const core = useRowCore(ws);
  const rename = useRowRename(ws, core, onRename);
  const del = useRowDelete(ws, core, onDelete);
  const load = useRowLoad(core, onLoad);
  const problemId = useId();
  const isActive = ws.id === activeId;
  const shownProblemId = core.problem === null ? null : problemId;

  return (
    <div data-workspace-row={ws.id} style={rowStyle(isActive)}>
      <RowSummary
        ws={ws}
        isActive={isActive}
        formatUpdated={formatUpdated}
        problemId={shownProblemId}
        onLoad={load}
      />
      {core.mode === "view" && (
        <RowActions
          ws={ws}
          problemId={shownProblemId}
          renameRef={core.refs.rename}
          folderRef={core.refs.folder}
          deleteRef={core.refs.delete}
          onRename={rename.begin}
          onFolder={() => core.setMode("folder")}
          onDelete={del.begin}
        />
      )}
      {core.mode === "rename" && (
        <RenameForm
          ws={ws}
          draft={core.draft}
          busy={core.busy}
          problemId={shownProblemId}
          inputRef={core.refs.input}
          onDraft={core.setDraft}
          onKeyDown={rename.onKeyDown}
          onSave={() => void rename.save()}
          onCancel={rename.cancel}
        />
      )}
      {core.mode === "folder" && (
        <WorkspaceCreateForm
          mode={{ kind: "edit", workspaceId: ws.id }}
          initialDir={ws.dir ?? ""}
          onDone={() => {
            core.stop("folder");
            announceWorkspaceChange({ kind: "renamed", id: ws.id });
            void onRefresh();
          }}
          onCancel={() => core.stop("folder")}
        />
      )}
      {core.mode === "confirm" && (
        <DeleteConfirm
          ws={ws}
          windows={workspaceWindowCount(ws)}
          busy={core.busy}
          keepRef={core.refs.keep}
          onKeyDown={del.onKeyDown}
          onConfirm={() => void del.confirm()}
          onKeep={del.keep}
        />
      )}
      {core.problem !== null && <ProblemLine id={problemId} text={core.problem} inRow />}
    </div>
  );
}
