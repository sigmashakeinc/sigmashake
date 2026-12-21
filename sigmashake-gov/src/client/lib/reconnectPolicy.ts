export const FAST_BASE_MS = 250;
export const FAST_CAP_MS = 2_000;
export const FAST_WINDOW_MS = 60_000;
export const SLOW_BASE_MS = 500;
export const SLOW_MAX_MS = 30_000;
export const QUIET_RECONNECT_MS = 4_000;
export const PRIORITY_STAGGER_MS = 150;

export function slowBackoffMs(attempt: number, baseMs: number = SLOW_BASE_MS): number {
  return Math.min(baseMs * Math.pow(2, attempt), SLOW_MAX_MS);
}

export interface ReconnectDelayInput {
  sinceDropMs: number;
  fastAttempt: number;
  slowAttempt: number;
  priority?: number;
  slowBaseMs?: number;
  random?: () => number;
}

export function reconnectDelayMs(input: ReconnectDelayInput): number {
  const random = input.random ?? Math.random;
  const priority = input.priority ?? 0;
  if (input.sinceDropMs >= FAST_WINDOW_MS) {
    return slowBackoffMs(input.slowAttempt, input.slowBaseMs);
  }
  const nominal = Math.min(FAST_BASE_MS * Math.pow(2, input.fastAttempt), FAST_CAP_MS);
  const jittered = Math.round(nominal * (0.5 + 0.5 * random()));
  return jittered + priority * PRIORITY_STAGGER_MS;
}
