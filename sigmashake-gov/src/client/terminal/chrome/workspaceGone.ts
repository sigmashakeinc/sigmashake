export const WORKSPACE_GONE_STATUS = 410;

type GoneListener = (id: string) => void;

const listeners = new Set<GoneListener>();

export function onWorkspaceGone(listener: GoneListener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function notifyWorkspaceGone(id: string): void {
  for (const listener of [...listeners]) {
    try {
      listener(id);
    } catch {
    }
  }
}

export function workspaceGoneNotice(name: string): string {
  return `Workspace "${name}" was deleted in another window.`;
}
