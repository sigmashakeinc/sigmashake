import type { KillSessionResult } from "../TerminalPage";

export const END_FRESH_RETRY_MS = 1_000;

export interface EndFreshDeps {
  kill: (id: string) => Promise<KillSessionResult>;
  wait: (ms: number) => Promise<void>;
  warn: (message: string) => void;
}

async function tryKill(id: string, kill: EndFreshDeps["kill"]): Promise<{ done: boolean; error: string }> {
  try {
    const result = await kill(id);
    if (result.ok || result.status === 404) return { done: true, error: "" };
    return { done: false, error: result.error };
  } catch (error) {
    return { done: false, error: error instanceof Error ? error.message : "Delete request failed" };
  }
}

export async function endFreshWithRetry(id: string, deps: EndFreshDeps): Promise<void> {
  const first = await tryKill(id, deps.kill);
  if (first.done) return;
  await deps.wait(END_FRESH_RETRY_MS);
  const second = await tryKill(id, deps.kill);
  if (second.done) return;
  deps.warn(`SS Terminal: could not end the unadopted fresh session ${id}: ${second.error}`);
}
