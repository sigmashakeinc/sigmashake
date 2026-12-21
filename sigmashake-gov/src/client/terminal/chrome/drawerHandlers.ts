import type { SwitchDetail, SwitchOptions } from "./useWorkspaceSwitching";

export const LOAD_FAILED_TEXT = "Couldn't load the workspace — try again.";

export const CREATE_FAILED_TEXT = "Couldn't create the workspace — try again.";

export interface DrawerHandlersDeps {
  switchFromChromeDetailed: (wsId: string, options?: SwitchOptions) => Promise<SwitchDetail>;
  createWorkspace: (name: string, options?: SwitchOptions) => Promise<boolean>;
  closeDrawer: () => void;
}

export interface DrawerStepOptions {
  keepOpen?: boolean;
  fresh?: boolean;
}

export interface DrawerHandlers {
  onLoad: (wsId: string, options?: DrawerStepOptions) => Promise<string | null>;
  onNew: (name: string, options?: DrawerStepOptions) => Promise<boolean>;
}

export function makeDrawerHandlers(deps: DrawerHandlersDeps): DrawerHandlers {
  const { switchFromChromeDetailed, createWorkspace, closeDrawer } = deps;

  async function onLoad(wsId: string, options: DrawerStepOptions = {}): Promise<string | null> {
    const { status, message } = await switchFromChromeDetailed(wsId, { fresh: options.fresh === true });
    if (status === "failed") return message ?? LOAD_FAILED_TEXT;
    if (status === "switched" && options.keepOpen !== true) closeDrawer();
    return null;
  }

  async function onNew(name: string, options: DrawerStepOptions = {}): Promise<boolean> {
    if (!(await createWorkspace(name, { fresh: options.fresh === true }))) return false;
    if (options.keepOpen !== true) closeDrawer();
    return true;
  }

  return { onLoad, onNew };
}
