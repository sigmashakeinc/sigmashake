import { useEffect, useId, useRef, type CSSProperties } from "react";
import type { WorkspaceFormDone } from "./WorkspaceCreateForm";
import { announceWorkspaceChange } from "./workspaceBroadcast";
import { useDrawerActions } from "./useDrawerActions";
import type { DrawerStepOptions } from "./drawerHandlers";
import type { NoticeTone } from "./NoticeChip";
import { panelKeyDown, useDrawerDocumentKeys, useDrawerInitialFocus } from "./useDrawerDialog";
import { CreateArea } from "./WorkspaceDrawerCreate";
import { ProblemLine } from "./WorkspaceDrawerProblem";
import { DrawerHeader, DrawerList, DrawerLiveRegion } from "./WorkspaceDrawerParts";
import type { DeleteDeps, RenameDeps } from "./workspaceManage";
import { railWorkspaces, type WorkspaceSummary } from "./workspaceRailModel";

export interface DrawerWorkspace extends WorkspaceSummary {
  updated: string;
}

export interface WorkspaceDrawerProps {
  activeWorkspaceId: string | null;
  workspaces: readonly DrawerWorkspace[];
  loaded: boolean;
  hide: (ws: DrawerWorkspace) => boolean;
  formatUpdated: (iso: string) => string;
  createDefault?: string;
  deps: RenameDeps & DeleteDeps;
  onRefresh: () => Promise<void>;
  refreshFactoryInputs?: () => void;
  onLoad: (wsId: string, options?: DrawerStepOptions) => Promise<string | null>;
  onNew: (name: string, options?: DrawerStepOptions) => Promise<boolean>;
  onActiveDeleted?: (wsId: string) => void;
  onNotice: (message: string, tone?: NoticeTone) => void;
  onClose: () => void;
}

const backdropStyle: CSSProperties = {
  position: "absolute",
  inset: 0,
  zIndex: 50,
  display: "flex",
  justifyContent: "flex-end",
};

const panelStyle: CSSProperties = {
  width: 340,
  height: "100%",
  background: "var(--color-surface-1)",
  borderLeft: "1px solid var(--color-line-1)",
  display: "flex",
  flexDirection: "column",
  overflow: "hidden",
  outline: "none",
};

export function WorkspaceDrawer(props: WorkspaceDrawerProps) {
  const { activeWorkspaceId, onRefresh, onClose } = props;
  const panelRef = useRef<HTMLDivElement | null>(null);
  const titleId = useId();
  const problemId = useId();
  const nameRef = useRef<HTMLInputElement | null>(null);
  const created = async ({ id }: WorkspaceFormDone) => {
    announceWorkspaceChange({ kind: "created", id });
    const message = await props.onLoad(id);
    if (message === null) props.refreshFactoryInputs?.();
    else props.onNotice(message);
    await onRefresh();
  };
  const actions = useDrawerActions({
    deps: props.deps,
    activeWorkspaceId,
    workspaces: props.workspaces,
    leave: {
      switchTo: (id) => props.onLoad(id, { keepOpen: true, fresh: true }),
      create: (name) => props.onNew(name, { keepOpen: true, fresh: true }),
      ...(props.onActiveDeleted !== undefined ? { stopSave: props.onActiveDeleted } : {}),
    },
    panelRef,
    onRefresh,
    onNotice: props.onNotice,
  });

  const workspaces = railWorkspaces(
    props.workspaces.filter((ws) => !actions.deletedIds.has(ws.id)),
    activeWorkspaceId,
    props.hide,
  );

  useEffect(() => {
    void onRefresh();
  }, [onRefresh]);
  useDrawerInitialFocus(props.createDefault, panelRef, nameRef);
  useDrawerDocumentKeys(panelRef, onClose);

  return (
    <div
      className="ghostmux-modal-backdrop"
      style={backdropStyle}
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        data-testid="workspace-drawer"
        style={panelStyle}
        onClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => panelKeyDown(e, panelRef.current, onClose)}
      >
        <DrawerHeader titleId={titleId} onClose={onClose} />
        <DrawerList
          workspaces={workspaces}
          loaded={props.loaded}
          activeId={activeWorkspaceId}
          formatUpdated={props.formatUpdated}
          onLoad={props.onLoad}
          onRename={actions.rename}
          onDelete={actions.remove}
          onRefresh={onRefresh}
        />
        {actions.leaveProblem !== null && <ProblemLine id={problemId} text={actions.leaveProblem} />}
        <CreateArea initialName={props.createDefault ?? ""} nameRef={nameRef} onDone={(d) => void created(d)} />
        <DrawerLiveRegion status={actions.status} />
      </div>
    </div>
  );
}
