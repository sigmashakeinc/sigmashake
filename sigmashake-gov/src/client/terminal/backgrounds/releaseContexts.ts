import { after } from "../../lib/timers";

interface LoseContextExtension {
  loseContext(): void;
}

interface WebglLike {
  isContextLost(): boolean;
  getExtension(name: "WEBGL_lose_context"): LoseContextExtension | null;
}

interface CanvasLike {
  getContext(type: string): unknown;
}

function isWebglLike(value: unknown): value is WebglLike {
  return (
    typeof value === "object" &&
    value !== null &&
    typeof Reflect.get(value, "isContextLost") === "function" &&
    typeof Reflect.get(value, "getExtension") === "function"
  );
}

export function releaseWebglContext(canvas: CanvasLike): boolean {
  try {
    const gl: unknown = canvas.getContext("webgl2") ?? canvas.getContext("webgl");
    if (!isWebglLike(gl) || gl.isContextLost()) return false;
    const extension = gl.getExtension("WEBGL_lose_context");
    if (extension === null) return false;
    extension.loseContext();
    return true;
  } catch {
    return false;
  }
}

function collectCanvases(node: Node, into: Set<HTMLCanvasElement>): void {
  if (node instanceof HTMLCanvasElement) into.add(node);
  if (node instanceof Element) {
    for (const canvas of node.querySelectorAll("canvas")) into.add(canvas);
  }
}

function collectAdded(records: readonly MutationRecord[], into: Set<HTMLCanvasElement>): void {
  for (const record of records) {
    for (const node of record.addedNodes) collectCanvases(node, into);
  }
}

function releaseDisconnected(seen: Set<HTMLCanvasElement>): void {
  for (const canvas of seen) {
    if (!canvas.isConnected) releaseWebglContext(canvas);
  }
  seen.clear();
}

export function trackBackdropContexts(stage: Element): () => void {
  const seen = new Set<HTMLCanvasElement>();
  collectCanvases(stage, seen);
  const observer = new MutationObserver((records) => collectAdded(records, seen));
  observer.observe(stage, { childList: true, subtree: true });

  return () => {
    collectAdded(observer.takeRecords(), seen);
    observer.disconnect();
    after(0, () => releaseDisconnected(seen));
  };
}
