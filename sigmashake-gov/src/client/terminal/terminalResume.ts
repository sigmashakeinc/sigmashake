export type ReplayMode = "delta" | "full";

export interface ReplayStart {
  mode: ReplayMode;
  epoch: string;
  from: number;
  spawn: number | null;
}

function isOffset(v: unknown): v is number {
  return typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
}

export function parseReplayStart(msg: Record<string, unknown>): ReplayStart | null {
  const mode = msg["mode"];
  const epoch = msg["epoch"];
  const from = msg["from"];
  if (mode !== "delta" && mode !== "full") return null;
  if (typeof epoch !== "string" || epoch === "") return null;
  if (!isOffset(from)) return null;
  const spawn = msg["spawn"];
  return { mode, epoch, from, spawn: isOffset(spawn) && spawn > 0 ? spawn : null };
}

export function parseReplayCompleteOffset(msg: Record<string, unknown>): number | null {
  const offset = msg["offset"];
  return isOffset(offset) ? offset : null;
}

export function resumeQuery(epoch: string, offset: number): string {
  return `&since=${offset}&epoch=${encodeURIComponent(epoch)}`;
}

export const STRICT_ATTACH_QUERY = "&since=0";
