import { useCallback, useState } from "react";
import { useDialogOpener } from "./useDialogOpener";
import { activeWorkspaceName, nextWorkspaceName, type WorkspaceSummary } from "./workspaceRailModel";

export interface WorkspaceDrawerDeps {
  workspaces: readonly WorkspaceSummary[];
  activeWorkspaceId: string | null;
  narrowViewport: boolean;
  setLoaderOpen: (open: boolean) => void;
  setAppDrawerOpen: (open: boolean) => void;
  restoreFocus: () => void;
}

export type CreateDefaultProps = { readonly createDefault: string } | Record<never, never>;

export type NarrowHeaderProps =
  | { readonly workspaceName: string; readonly onOpenWorkspaces: () => void }
  | Record<never, never>;

export interface WorkspaceDrawerControls {
  createDefaultProps: CreateDefaultProps;
  narrowHeaderProps: NarrowHeaderProps;
  openDrawer: () => void;
  openCreate: () => void;
  closeDrawer: () => void;
}

export function narrowHeaderPropsOf(
  narrow: boolean,
  workspaces: readonly WorkspaceSummary[],
  activeId: string | null,
  onOpenWorkspaces: () => void,
): NarrowHeaderProps {
  if (!narrow) return {};
  return { workspaceName: activeWorkspaceName(workspaces, activeId), onOpenWorkspaces };
}

export function useWorkspaceDrawer(deps: WorkspaceDrawerDeps): WorkspaceDrawerControls {
  const { workspaces, activeWorkspaceId, narrowViewport, setLoaderOpen, setAppDrawerOpen, restoreFocus } = deps;
  const [createDefault, setCreateDefault] = useState<string | null>(null);
  const { capture, restore } = useDialogOpener(restoreFocus);

  const openDrawer = useCallback(() => {
    capture();
    setAppDrawerOpen(false);
    setLoaderOpen(true);
  }, [capture, setAppDrawerOpen, setLoaderOpen]);

  const openCreate = useCallback(() => {
    setCreateDefault(nextWorkspaceName(workspaces));
    openDrawer();
  }, [workspaces, openDrawer]);

  const closeDrawer = useCallback(() => {
    setLoaderOpen(false);
    setCreateDefault(null);
    restore();
  }, [setLoaderOpen, restore]);

  const createDefaultProps: CreateDefaultProps = createDefault === null ? {} : { createDefault };
  const narrowHeaderProps = narrowHeaderPropsOf(narrowViewport, workspaces, activeWorkspaceId, openDrawer);

  return { createDefaultProps, narrowHeaderProps, openDrawer, openCreate, closeDrawer };
}
