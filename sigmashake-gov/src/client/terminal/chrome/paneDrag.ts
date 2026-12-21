let active = false;
const endListeners = new Set<() => void>();

export function setPaneDragActive(next: boolean): void {
  if (active === next) return;
  active = next;
  if (next) return;
  for (const cb of [...endListeners]) cb();
}

export function isPaneDragActive(): boolean {
  return active;
}

export function onPaneDragEnd(cb: () => void): () => void {
  endListeners.add(cb);
  return () => {
    endListeners.delete(cb);
  };
}
