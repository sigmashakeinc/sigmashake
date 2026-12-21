export type WriteChunk = string | Uint8Array;

export const WRITE_COALESCE_MAX_BYTES = 256 * 1024;

export interface WriteCoalescerDeps {
  write: (data: WriteChunk) => void;
  requestFrame: (cb: () => void) => number;
  cancelFrame: (id: number) => void;
  isHidden: () => boolean;
  maxBytes?: number;
}

export interface WriteCoalescer {
  push(data: WriteChunk): void;
  flush(): void;
  dispose(): void;
}

const encoder = new TextEncoder();

function join(parts: WriteChunk[]): WriteChunk {
  if (parts.length === 1) return parts[0] as WriteChunk;
  if (parts.every((p) => typeof p === "string")) return parts.join("");
  const bufs = parts.map((p) => (typeof p === "string" ? encoder.encode(p) : p));
  const out = new Uint8Array(bufs.reduce((n, b) => n + b.length, 0));
  let at = 0;
  for (const b of bufs) {
    out.set(b, at);
    at += b.length;
  }
  return out;
}

export function createWriteCoalescer(deps: WriteCoalescerDeps): WriteCoalescer {
  const cap = deps.maxBytes ?? WRITE_COALESCE_MAX_BYTES;
  let pending: WriteChunk[] = [];
  let pendingBytes = 0;
  let frame: number | null = null;

  const drain = (): boolean => {
    if (pending.length === 0) return false;
    const data = join(pending);
    pending = [];
    pendingBytes = 0;
    deps.write(data);
    return true;
  };

  const closeBatch = (): void => {
    if (frame === null) return;
    deps.cancelFrame(frame);
    frame = null;
  };

  const flush = (): void => {
    closeBatch();
    drain();
  };

  const onFrame = (): void => {
    frame = null;
    if (drain()) frame = deps.requestFrame(onFrame);
  };

  return {
    push(data) {
      if (deps.isHidden()) {
        closeBatch();
        drain();
        deps.write(data);
        return;
      }
      if (frame === null) {
        deps.write(data);
        frame = deps.requestFrame(onFrame);
        return;
      }
      pending.push(data);
      pendingBytes += typeof data === "string" ? data.length * 3 : data.length;
      if (pendingBytes >= cap) drain();
    },
    flush,
    dispose: flush,
  };
}
