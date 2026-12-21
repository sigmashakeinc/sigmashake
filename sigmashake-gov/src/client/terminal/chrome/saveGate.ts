import { after } from "../../lib/timers";

export const GATE_READ_TIMEOUT_MS = 4000;

export type SaveGate = (wsId: string) => Promise<boolean>;

export const openSaveGate: SaveGate = async () => true;

export interface SaveGateDeps {
  activeWorkspaceIdRef: { readonly current: string | null };
  fetchList: () => Promise<readonly { id: string }[]>;
  onGone: (id: string) => void;
  readTimeoutMs?: number;
}

function readWithin(read: () => Promise<readonly { id: string }[]>, ms: number): Promise<readonly { id: string }[]> {
  return new Promise((resolve) => {
    const cancel = after(ms, () => resolve([]));
    read()
      .catch(() => [])
      .then((list) => {
        cancel();
        resolve(list);
      });
  });
}

export function createSaveGate(deps: SaveGateDeps): SaveGate {
  let read: Promise<readonly { id: string }[]> | null = null;
  const readOnce = (): Promise<readonly { id: string }[]> => {
    read ??= readWithin(deps.fetchList, deps.readTimeoutMs ?? GATE_READ_TIMEOUT_MS).finally(() => {
      read = null;
    });
    return read;
  };
  return async (wsId) => {
    const list = await readOnce();
    if (list.length === 0 || list.some((ws) => ws.id === wsId)) return true;
    if (deps.activeWorkspaceIdRef.current === wsId) deps.onGone(wsId);
    return false;
  };
}

export async function saveThroughGate(
  gateRef: { readonly current: SaveGate },
  wsId: string,
  save: () => Promise<unknown>,
): Promise<void> {
  if (await gateRef.current(wsId)) await save();
}

export async function saveDebounced(
  refs: {
    readonly pendingRef: { current: boolean };
    readonly timerRef: { readonly current: unknown };
    readonly gateRef: { readonly current: SaveGate };
  },
  wsId: string,
  save: () => Promise<unknown>,
): Promise<void> {
  try {
    await saveThroughGate(refs.gateRef, wsId, save);
  } finally {
    if (refs.timerRef.current === null) refs.pendingRef.current = false;
  }
}
