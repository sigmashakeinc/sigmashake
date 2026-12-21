export const Z_BANDS = [2.5, 3.5, 5.0] as const;

export type Band = 0 | 1 | 2 | 3;

export interface ScoredPoint {
  t: number;
  value: number | null;
  mean: number | null;
  std: number | null;
  z: number | null;
  band: Band;
}

export interface ScoreOptions {
  alpha?: number;
  warmup?: number;
}

const DEFAULT_ALPHA = 0.1;

const DEFAULT_WARMUP = 12;

const MAX_VALUE = 1e12;

export function bandFor(z: number | null): Band {
  if (z === null) return 0;
  const a = Math.abs(z);
  if (a >= Z_BANDS[2]) return 3;
  if (a >= Z_BANDS[1]) return 2;
  if (a >= Z_BANDS[0]) return 1;
  return 0;
}

export function maxBand(points: ReadonlyArray<ScoredPoint>): Band {
  let top: Band = 0;
  for (const p of points) {
    if (p.band > top) top = p.band;
  }
  return top;
}

function isUsable(v: number | null): v is number {
  return v !== null && Number.isFinite(v) && v >= 0 && v <= MAX_VALUE;
}

function pickAlpha(alpha: number | undefined): number {
  return alpha !== undefined && alpha > 0 && alpha <= 1 ? alpha : DEFAULT_ALPHA;
}

function pickWarmup(warmup: number | undefined): number {
  return warmup !== undefined && warmup >= 0 ? Math.floor(warmup) : DEFAULT_WARMUP;
}

export function effectiveStd(mean: number, std: number): number {
  return Math.max(std, Math.sqrt(Math.max(Math.abs(mean), 1)));
}

function zOf(value: number, mean: number, std: number): number {
  const diff = value - mean;
  if (diff === 0) return 0;
  return diff / effectiveStd(mean, std);
}

function foldSample(
  seen: number,
  mean: number,
  variance: number,
  value: number,
  alpha: number,
): { mean: number; variance: number } {
  if (seen === 0) return { mean: value, variance: 0 };
  const diff = value - mean;
  return {
    mean: mean + alpha * diff,
    variance: (1 - alpha) * (variance + alpha * diff * diff),
  };
}

interface FoldState {
  seen: number;
  mean: number;
  variance: number;
}

interface Baseline {
  mean: number | null;
  std: number | null;
}

function baselineOf(state: FoldState): Baseline {
  if (state.seen === 0) return { mean: null, std: null };
  return { mean: state.mean, std: Math.sqrt(state.variance) };
}

function zFor(value: number, base: Baseline, seen: number, warmup: number): number | null {
  if (base.mean === null || base.std === null || seen < warmup) return null;
  return zOf(value, base.mean, base.std);
}

function scoreOne(
  t: number,
  value: number | null,
  state: FoldState,
  alpha: number,
  warmup: number,
): ScoredPoint {
  const base = baselineOf(state);
  if (!isUsable(value)) {
    return { t, value: null, mean: base.mean, std: base.std, z: null, band: 0 };
  }
  const z = zFor(value, base, state.seen, warmup);
  const next = foldSample(state.seen, state.mean, state.variance, value, alpha);
  state.mean = next.mean;
  state.variance = next.variance;
  state.seen += 1;
  return { t, value, mean: base.mean, std: base.std, z, band: bandFor(z) };
}

export function scoreSeries(
  points: ReadonlyArray<readonly [number, number | null]>,
  opts: ScoreOptions = {},
): ScoredPoint[] {
  const alpha = pickAlpha(opts.alpha);
  const warmup = pickWarmup(opts.warmup);
  const state: FoldState = { seen: 0, mean: 0, variance: 0 };
  return points.map(([t, value]) => scoreOne(t, value, state, alpha, warmup));
}
