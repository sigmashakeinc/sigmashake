export interface PersonaSlotOps {
  retain: () => boolean;
  release: () => void;
}

export interface PersonaSlot {
  release: () => void;
}

const evictors = new Set<() => void>();

export function acquirePersonaSlot(ops: PersonaSlotOps, onEvict: () => void): PersonaSlot | null {
  if (!ops.retain()) return null;
  let held = true;
  const release = (): void => {
    if (!held) return;
    held = false;
    evictors.delete(evict);
    ops.release();
  };
  const evict = (): void => {
    release();
    onEvict();
  };
  evictors.add(evict);
  return {release};
}

export function evictPersonaSlot(): boolean {
  const first = evictors.values().next();
  if (first.done) return false;
  first.value();
  return true;
}

export function personaSlotHolders(): number {
  return evictors.size;
}
