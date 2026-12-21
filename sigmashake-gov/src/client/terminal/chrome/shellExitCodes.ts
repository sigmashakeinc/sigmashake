const codes = new Map<string, number>();
const listeners = new Set<() => void>();
let version = 0;

export function recordShellExit(sessionId: string, code: number): void {
  if (sessionId === "" || codes.get(sessionId) === code) return;
  codes.set(sessionId, code);
  version += 1;
  for (const listener of listeners) listener();
}

export function clearShellExit(sessionId: string): void {
  if (!codes.delete(sessionId)) return;
  version += 1;
  for (const listener of listeners) listener();
}

export function shellExitVersion(): number {
  return version;
}

export function shellExitCodeOf(sessionIds: readonly string[]): number | undefined {
  let found: number | undefined;
  for (const id of sessionIds) {
    const code = codes.get(id);
    if (code === undefined) continue;
    if (code !== 0) return code;
    found = 0;
  }
  return found;
}

export function subscribeShellExit(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
