export function sanitizeDefaultCwd(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

export function resolveSpawnCwd(
  explicitCwd: string | undefined,
  defaultCwd: string | undefined,
  governed: boolean,
): string | undefined {
  if (explicitCwd !== undefined) return explicitCwd;
  if (!governed) return undefined;
  const folder = sanitizeDefaultCwd(defaultCwd);
  return folder === "" ? undefined : folder;
}

export function shouldRetryWithoutDefaultCwd(
  status: number | null,
  code: string | undefined,
  cwdFromDefault: boolean,
): boolean {
  if (!cwdFromDefault) return false;
  return (status === 400 && code === "SSG-TERM-0007") || (status === 409 && code === "SSG-TERM-0009");
}

export function defaultCwdFallbackNotice(path: string): string {
  return `Default folder "${path}" is not available. The session started in the standard folder.`;
}

type FallbackListener = (path: string) => void;

const fallbackListeners = new Set<FallbackListener>();

export function onDefaultCwdFallback(listener: FallbackListener): () => void {
  fallbackListeners.add(listener);
  return () => {
    fallbackListeners.delete(listener);
  };
}

export function notifyDefaultCwdFallback(path: string): void {
  for (const listener of [...fallbackListeners]) {
    try {
      listener(path);
    } catch {
    }
  }
}
