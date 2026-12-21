import { useCallback, useEffect, useMemo, useRef } from "react";
import { originOsNotice, type LocalHostInfo } from "../hosts";
import {
  applyProjectLayout,
  fetchProjectLayoutStatus,
  isDefaultMuxShape,
  shouldAutoApply,
  shouldReattachAppliedWorkspace,
  type ProjectLayoutStatus,
} from "../layoutPortable";
import type { MuxState } from "../paneTree";
import type { NoticeTone } from "./NoticeChip";

const PROJECT_FILE = ".sigmashake/terminal-layout.json";

export interface ProjectLayoutActions {
  bootCreatedFreshWorkspaceRef: { readonly current: boolean };
  muxStateRef: { readonly current: MuxState | null };
  activeWorkspaceIdRef: { readonly current: string | null };
  projectLayoutPresentRef: { current: boolean };
  switchFromChrome: (wsId: string) => Promise<boolean>;
  showNotice: (message: string, tone?: NoticeTone) => void;
  localHost: LocalHostInfo | null;
}

export interface ProjectLayoutDeps extends ProjectLayoutActions {
  booting: boolean;
  bootError: string | null;
  bootGenerationRef: { readonly current: number };
}

function projectNotice(verb: string, originOs: string | undefined, localOs: string | undefined): string {
  return originOsNotice(`${verb} project layout (${PROJECT_FILE})`, originOs, localOs);
}

async function applyChangedFile(deps: ProjectLayoutActions, data: ProjectLayoutStatus): Promise<void> {
  const applied = await applyProjectLayout(false);
  if (applied.kind !== "success" || !applied.data.applied) return;
  if (!(await deps.switchFromChrome(applied.data.workspace_id))) return;
  deps.showNotice(projectNotice("Applied", data.origin_os, deps.localHost?.os), "info");
}

async function reattachApplied(deps: ProjectLayoutActions, data: ProjectLayoutStatus): Promise<void> {
  if (!(await deps.switchFromChrome(data.workspace_id))) return;
  deps.showNotice(projectNotice("Restored", data.origin_os, deps.localHost?.os), "info");
}

export async function autoApplyProjectLayout(deps: ProjectLayoutActions): Promise<void> {
  const status = await fetchProjectLayoutStatus();
  if (status.kind !== "success") return;
  const data = status.data;
  deps.projectLayoutPresentRef.current = data.present;
  if (data.present && !data.valid) {
    deps.showNotice(`Project layout file is invalid: ${data.error || "incompatible layout file"}`);
    return;
  }
  if (shouldAutoApply(data)) {
    await applyChangedFile(deps, data);
    return;
  }
  const reattach = shouldReattachAppliedWorkspace(data, {
    freshBoot: deps.bootCreatedFreshWorkspaceRef.current,
    muxIsDefault: isDefaultMuxShape(deps.muxStateRef.current),
    currentWorkspaceId: deps.activeWorkspaceIdRef.current,
  });
  if (reattach) await reattachApplied(deps, data);
}

export async function applyProjectLayoutNow(deps: ProjectLayoutActions): Promise<void> {
  const result = await applyProjectLayout(true);
  if (result.kind !== "success" || !result.data.applied) {
    deps.showNotice("Couldn't apply the project layout file.");
    return;
  }
  deps.projectLayoutPresentRef.current = true;
  if (!(await deps.switchFromChrome(result.data.workspace_id))) return;
  deps.showNotice(`Applied project layout (${PROJECT_FILE})`, "info");
}

export function useWorkspaceProjectLayout(deps: ProjectLayoutDeps): () => Promise<void> {
  const { booting, bootError, bootGenerationRef } = deps;
  const { bootCreatedFreshWorkspaceRef, muxStateRef, activeWorkspaceIdRef, projectLayoutPresentRef } = deps;
  const { switchFromChrome, showNotice, localHost } = deps;
  const actions = useMemo<ProjectLayoutActions>(
    () => ({
      bootCreatedFreshWorkspaceRef,
      muxStateRef,
      activeWorkspaceIdRef,
      projectLayoutPresentRef,
      switchFromChrome,
      showNotice,
      localHost,
    }),
    [
      bootCreatedFreshWorkspaceRef,
      muxStateRef,
      activeWorkspaceIdRef,
      projectLayoutPresentRef,
      switchFromChrome,
      showNotice,
      localHost,
    ],
  );
  const lastGenerationRef = useRef(-1);

  useEffect(() => {
    if (booting || bootError) return;
    if (lastGenerationRef.current === bootGenerationRef.current) return;
    lastGenerationRef.current = bootGenerationRef.current;
    void autoApplyProjectLayout(actions);
  }, [booting, bootError, bootGenerationRef, actions]);

  return useCallback(() => applyProjectLayoutNow(actions), [actions]);
}
