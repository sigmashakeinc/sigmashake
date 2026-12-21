export const GLOW_PAUSE_TIER = 2;
export const GLOW_RESUME_TIER = 0;

export function nextGlowPaused(paused: boolean, tier: number | null): boolean {
  if (tier === null) return false;
  if (tier >= GLOW_PAUSE_TIER) return true;
  if (tier <= GLOW_RESUME_TIER) return false;
  return paused;
}

function livingQualityEnvelope(data: unknown): Record<string, unknown> | null {
  if (!data || typeof data !== 'object' || Array.isArray(data)) return null;
  const message = data as Record<string, unknown>;
  if (Object.keys(message).length !== 3) return null;
  if (message['source'] !== 'ssg-shell' || message['type'] !== 'living-quality') return null;
  return message;
}

function isValidTier(tier: unknown): tier is number {
  return typeof tier === 'number' && Number.isInteger(tier) && tier >= 0 && tier <= 4;
}

export function parseLivingQualityMessage(
  event: Pick<MessageEvent, 'source' | 'data'>,
  parentWindow: Window,
): number | null | undefined {
  if (event.source !== parentWindow) return undefined;
  const message = livingQualityEnvelope(event.data);
  if (message === null) return undefined;
  const tier = message['level'];
  if (tier === null) return null;
  return isValidTier(tier) ? tier : undefined;
}

let glowPaused = false;
const glowPauseListeners = new Set<() => void>();

export function isGlowPausedByLiving(): boolean {
  return glowPaused;
}

export function setLivingQualityTier(tier: number | null): void {
  const next = nextGlowPaused(glowPaused, tier);
  if (next === glowPaused) return;
  glowPaused = next;
  for (const listener of glowPauseListeners) listener();
}

let glowZoomLive = false;

export function isGlowPausedByZoom(): boolean {
  return glowZoomLive;
}

export function setGlowZoomLive(live: boolean): void {
  if (live === glowZoomLive) return;
  glowZoomLive = live;
  for (const listener of glowPauseListeners) listener();
}

export function subscribeGlowPause(listener: () => void): () => void {
  glowPauseListeners.add(listener);
  return () => {
    glowPauseListeners.delete(listener);
  };
}
