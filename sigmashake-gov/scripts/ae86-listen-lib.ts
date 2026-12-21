export type CueName = 'riseS' | 'detachS' | 'roarStartS' | 'touchdownS';
type CueSource = 'detected' | 'fallback';
export type PhaseName =
  | 'bottom'
  | 'climb'
  | 'ceiling'
  | 'fall'
  | 'boost'
  | 'exit';

export interface Cues {
  riseS: number;
  detachS: number;
  roarStartS: number;
  touchdownS: number;
}

export interface Phase {
  startS: number;
  endS: number;
}

export interface RampTimingFile {
  version: 1;
  source: string;
  durationS: number;
  analyzer: string;
  cues: Cues;
  cueSource: Record<CueName, CueSource>;
  phases: Record<PhaseName, Phase>;
}

export interface Features {
  hopS: number;
  frameS: number;
  lowDb: Float64Array;
  midDb: Float64Array;
  highDb: Float64Array;
  flux: Float64Array;
  flatness: Float64Array;
}

export const SAMPLE_RATE = 22050;
export const FRAME = 2048;
export const HOP = 512;
const BANDS_HZ = {
  low: [40, 400],
  mid: [400, 2000],
  high: [2000, 11000],
} as const;

export const RULES = {
  smoothFrames: 5,
  openingS: 2,
  riseDb: 15,
  riseMinS: 0.5,
  cutDb: 12,
  cutWindowS: 0.15,
  cutEdgeS: 0.5,
  noiseFlatMin: 0.04,
  noiseHighDb: 10,
  noiseGapS: 0.12,
  noiseNearCutS: 0.5,
  coreFlatMin: 0.25,
  coreMinS: 0.3,
  dipDb: 5,
  dipMaxS: 0.4,
  dipBaselineS: 0.6,
  dipBeforeCoreS: 0.5,
  dipAfterCoreS: 0.6,
  dipToRoarMinS: 0.1,
  detachBeforeRoarS: 0.3,
  fallbackRise: 0.24,
  fallbackDetach: 0.45,
  fallbackTouchdown: 0.75,
  minGapS: 0.3,
  climbShare: 0.7,
  fallShare: 0.2,
  fallMinS: 0.8,
  fallMaxS: 1.6,
  boostMinS: 0.1,
} as const;

const EPS = 1e-12;

function swapAt(re: Float64Array, im: Float64Array, i: number, j: number) {
  const tr = re[i] ?? 0;
  re[i] = re[j] ?? 0;
  re[j] = tr;
  const ti = im[i] ?? 0;
  im[i] = im[j] ?? 0;
  im[j] = ti;
}

function nextReversed(j: number, n: number): number {
  let bit = n >> 1;
  let r = j;
  for (; r & bit; bit >>= 1) {
    r ^= bit;
  }
  return r ^ bit;
}

function bitReverse(re: Float64Array, im: Float64Array) {
  const n = re.length;
  for (let i = 1, j = 0; i < n; i++) {
    j = nextReversed(j, n);
    if (i < j) {
      swapAt(re, im, i, j);
    }
  }
}

function butterflyBlock(
  re: Float64Array,
  im: Float64Array,
  start: number,
  half: number,
  wr: number,
  wi: number,
) {
  let cr = 1;
  let ci = 0;
  for (let k = 0; k < half; k++) {
    const a = start + k;
    const b = a + half;
    const br = re[b] ?? 0;
    const bi = im[b] ?? 0;
    const xr = br * cr - bi * ci;
    const xi = br * ci + bi * cr;
    const ar = re[a] ?? 0;
    const ai = im[a] ?? 0;
    re[b] = ar - xr;
    im[b] = ai - xi;
    re[a] = ar + xr;
    im[a] = ai + xi;
    const nr = cr * wr - ci * wi;
    ci = cr * wi + ci * wr;
    cr = nr;
  }
}

function butterflyStage(re: Float64Array, im: Float64Array, len: number) {
  const ang = (-2 * Math.PI) / len;
  const wr = Math.cos(ang);
  const wi = Math.sin(ang);
  for (let i = 0; i < re.length; i += len) {
    butterflyBlock(re, im, i, len >> 1, wr, wi);
  }
}

export function fft(re: Float64Array, im: Float64Array): void {
  const n = re.length;
  if (n < 2 || (n & (n - 1)) !== 0 || im.length !== n) {
    throw new Error('fft: length must be a power of 2 and re/im must match');
  }
  bitReverse(re, im);
  for (let len = 2; len <= n; len <<= 1) {
    butterflyStage(re, im, len);
  }
}

export function hannWindow(n: number): Float64Array {
  const w = new Float64Array(n);
  for (let i = 0; i < n; i++) {
    w[i] = 0.5 - 0.5 * Math.cos((2 * Math.PI * i) / n);
  }
  return w;
}

function frameCount(sampleCount: number): number {
  return sampleCount >= FRAME ? 1 + Math.floor((sampleCount - FRAME) / HOP) : 0;
}

function windowPower(win: Float64Array): number {
  let power = 0;
  for (const v of win) {
    power += v * v;
  }
  return power;
}

function bandBins(sampleRate: number) {
  const binHz = sampleRate / FRAME;
  const bin = (hz: number) =>
    Math.min(FRAME / 2, Math.max(1, Math.round(hz / binHz)));
  return {
    lowA: bin(BANDS_HZ.low[0]),
    lowB: bin(BANDS_HZ.low[1]),
    midB: bin(BANDS_HZ.mid[1]),
    highB: bin(Math.min(BANDS_HZ.high[1], sampleRate / 2)),
  };
}

function loadFrame(
  samples: Float32Array,
  off: number,
  win: Float64Array,
  re: Float64Array,
  im: Float64Array,
) {
  for (let i = 0; i < FRAME; i++) {
    re[i] = (samples[off + i] ?? 0) * (win[i] ?? 0);
    im[i] = 0;
  }
}

function magnitudes(re: Float64Array, im: Float64Array, mag: Float64Array) {
  for (let k = 0; k <= FRAME / 2; k++) {
    mag[k] = Math.hypot(re[k] ?? 0, im[k] ?? 0);
  }
}

function bandDb(mag: Float64Array, a: number, b: number, power: number) {
  let s = 0;
  for (let k = a; k < b; k++) {
    const m = mag[k] ?? 0;
    s += m * m;
  }
  return 10 * Math.log10(s / power + EPS);
}

function flatnessOf(mag: Float64Array, a: number, b: number): number {
  let logSum = 0;
  let sum = 0;
  let n = 0;
  for (let k = a; k < b; k++) {
    const p = (mag[k] ?? 0) ** 2 + EPS;
    logSum += Math.log(p);
    sum += p;
    n++;
  }
  return n > 0 ? Math.exp(logSum / n) / (sum / n) : 0;
}

function fluxOf(mag: Float64Array, prev: Float64Array, power: number): number {
  let fl = 0;
  for (let k = 0; k <= FRAME / 2; k++) {
    const d = (mag[k] ?? 0) - (prev[k] ?? 0);
    if (d > 0) {
      fl += d * d;
    }
  }
  return Math.sqrt(fl / power);
}

export function computeFeatures(
  samples: Float32Array,
  sampleRate: number = SAMPLE_RATE,
): Features {
  const count = frameCount(samples.length);
  const out: Features = {
    hopS: HOP / sampleRate,
    frameS: FRAME / sampleRate,
    lowDb: new Float64Array(count),
    midDb: new Float64Array(count),
    highDb: new Float64Array(count),
    flux: new Float64Array(count),
    flatness: new Float64Array(count),
  };
  const win = hannWindow(FRAME);
  const power = windowPower(win);
  const {lowA, lowB, midB, highB} = bandBins(sampleRate);
  const re = new Float64Array(FRAME);
  const im = new Float64Array(FRAME);
  let prev = new Float64Array(FRAME / 2 + 1);
  let mag = new Float64Array(FRAME / 2 + 1);
  for (let f = 0; f < count; f++) {
    loadFrame(samples, f * HOP, win, re, im);
    fft(re, im);
    magnitudes(re, im, mag);
    out.lowDb[f] = bandDb(mag, lowA, lowB, power);
    out.midDb[f] = bandDb(mag, lowB, midB, power);
    out.highDb[f] = bandDb(mag, midB, highB, power);
    out.flatness[f] = flatnessOf(mag, lowB, highB);
    out.flux[f] = f === 0 ? 0 : fluxOf(mag, prev, power);
    const t = prev;
    prev = mag;
    mag = t;
  }
  return out;
}

export function smooth(x: Float64Array, width: number): Float64Array {
  const out = new Float64Array(x.length);
  const r = Math.max(0, Math.floor(width / 2));
  for (let i = 0; i < x.length; i++) {
    let s = 0;
    let n = 0;
    for (let j = Math.max(0, i - r); j <= Math.min(x.length - 1, i + r); j++) {
      s += x[j] ?? 0;
      n++;
    }
    out[i] = n > 0 ? s / n : 0;
  }
  return out;
}

export function median(values: ArrayLike<number>): number {
  const a = Array.from(values).sort((p, q) => p - q);
  if (a.length === 0) {
    return 0;
  }
  const mid = a.length >> 1;
  return a.length % 2 === 1
    ? (a[mid] ?? 0)
    : ((a[mid - 1] ?? 0) + (a[mid] ?? 0)) / 2;
}

export function frameTime(f: Features, i: number): number {
  return i * f.hopS + f.frameS / 2;
}

export interface Run {
  start: number;
  end: number;
}

export function runsOf(flags: ArrayLike<boolean>, maxGap = 0): Run[] {
  const runs: Run[] = [];
  let cur: Run | null = null;
  for (let i = 0; i < flags.length; i++) {
    if (flags[i]) {
      if (cur && i - cur.end - 1 <= maxGap) {
        cur.end = i;
      } else {
        cur = {start: i, end: i};
        runs.push(cur);
      }
    }
  }
  return runs;
}

const framesOf = (f: Features, seconds: number) =>
  Math.max(1, Math.round(seconds / f.hopS));

function openingHigh(f: Features, high: Float64Array): number {
  return median(
    high.subarray(0, Math.min(high.length, framesOf(f, RULES.openingS))),
  );
}

function detectRise(f: Features): number | null {
  const high = smooth(f.highDb, RULES.smoothFrames);
  const base = openingHigh(f, high);
  const minFrames = framesOf(f, RULES.riseMinS);
  const flags = Array.from(high, v => v >= base + RULES.riseDb);
  for (const run of runsOf(flags)) {
    if (run.end - run.start + 1 >= minFrames) {
      return frameTime(f, run.start);
    }
  }
  return null;
}

function broadDb(f: Features): Float64Array {
  const out = new Float64Array(f.midDb.length);
  for (let i = 0; i < out.length; i++) {
    const p = 10 ** ((f.midDb[i] ?? 0) / 10) + 10 ** ((f.highDb[i] ?? 0) / 10);
    out[i] = 10 * Math.log10(p + EPS);
  }
  return out;
}

function levelAfter(level: Float64Array, i: number, w: number): number {
  let after = Infinity;
  for (let j = 1; j <= w; j++) {
    after = Math.min(after, level[i + j] ?? Infinity);
  }
  return after;
}

function levelBefore(level: Float64Array, i: number): number {
  return ((level[i - 1] ?? 0) + (level[i] ?? 0)) / 2;
}

function steepestDrop(level: Float64Array, w: number, edge: number) {
  let index = -1;
  let drop = 0;
  for (let i = Math.max(1, edge); i <= level.length - 1 - w - edge; i++) {
    const d = levelBefore(level, i) - levelAfter(level, i, w);
    if (d > drop) {
      drop = d;
      index = i;
    }
  }
  return {index, drop};
}

function detectCut(f: Features): number | null {
  const level = broadDb(f);
  const w = framesOf(f, RULES.cutWindowS);
  const {index, drop} = steepestDrop(level, w, framesOf(f, RULES.cutEdgeS));
  if (drop < RULES.cutDb) {
    return null;
  }
  const before = levelBefore(level, index);
  let j = index + 1;
  while (j < index + w && (level[j] ?? 0) > before - RULES.cutDb / 2) {
    j++;
  }
  return j;
}

function detectNoiseSection(f: Features, cutIndex: number): Run | null {
  const high = smooth(f.highDb, RULES.smoothFrames);
  const flat = smooth(f.flatness, RULES.smoothFrames);
  const base = openingHigh(f, high);
  const flags = Array.from(
    high,
    (v, i) =>
      i <= cutIndex &&
      (flat[i] ?? 0) >= RULES.noiseFlatMin &&
      v >= base + RULES.noiseHighDb,
  );
  const near = framesOf(f, RULES.noiseNearCutS);
  let best: Run | null = null;
  for (const run of runsOf(flags, framesOf(f, RULES.noiseGapS))) {
    if (
      Math.abs(run.end - cutIndex) <= near &&
      (!best || run.end - run.start > best.end - best.start)
    ) {
      best = run;
    }
  }
  return best;
}

function detectCoreStart(f: Features, section: Run): number | null {
  const flat = smooth(f.flatness, RULES.smoothFrames);
  const flags = Array.from(
    flat,
    (v, i) => i >= section.start && i <= section.end && v >= RULES.coreFlatMin,
  );
  const minFrames = framesOf(f, RULES.coreMinS);
  for (const run of runsOf(flags)) {
    if (run.end - run.start + 1 >= minFrames) {
      return run.start;
    }
  }
  return null;
}

function detectDropout(f: Features, coreIndex: number): Run | null {
  const mid = smooth(f.midDb, 3);
  const r = framesOf(f, RULES.dipBaselineS);
  const flags: boolean[] = [];
  for (let i = 0; i < mid.length; i++) {
    const win = mid.subarray(
      Math.max(0, i - r),
      Math.min(mid.length, i + r + 1),
    );
    flags.push((mid[i] ?? 0) <= median(win) - RULES.dipDb);
  }
  const maxFrames = framesOf(f, RULES.dipMaxS);
  const lo = coreIndex - framesOf(f, RULES.dipBeforeCoreS);
  const hi = coreIndex + framesOf(f, RULES.dipAfterCoreS);
  let best: Run | null = null;
  for (const run of runsOf(flags)) {
    const ok =
      run.end - run.start + 1 <= maxFrames &&
      run.start >= lo &&
      run.start <= hi;
    if (
      ok &&
      (!best ||
        Math.abs(run.start - coreIndex) < Math.abs(best.start - coreIndex))
    ) {
      best = run;
    }
  }
  return best;
}

const round3 = (v: number) => Math.round(v * 1000) / 1000;

export interface Detection {
  cues: Cues;
  cueSource: Record<CueName, CueSource>;
}

function fallbackDetection(durationS: number): Detection {
  const detachS = RULES.fallbackDetach * durationS;
  return {
    cues: {
      riseS: RULES.fallbackRise * durationS,
      detachS,
      roarStartS: detachS + RULES.detachBeforeRoarS,
      touchdownS: RULES.fallbackTouchdown * durationS,
    },
    cueSource: {
      riseS: 'fallback',
      detachS: 'fallback',
      roarStartS: 'fallback',
      touchdownS: 'fallback',
    },
  };
}

function locateRoar(f: Features, cutIndex: number | null) {
  const section = cutIndex === null ? null : detectNoiseSection(f, cutIndex);
  const coreIndex = section === null ? null : detectCoreStart(f, section);
  const dip = coreIndex === null ? null : detectDropout(f, coreIndex);
  return {coreIndex, dip};
}

function roarCues(
  f: Features,
  fb: Cues,
  coreIndex: number | null,
  dip: Run | null,
) {
  if (coreIndex === null) {
    return {
      detachS: fb.detachS,
      roarStartS: fb.roarStartS,
      detachSrc: 'fallback' as CueSource,
      roarSrc: 'fallback' as CueSource,
    };
  }
  const core = frameTime(f, coreIndex);
  if (!dip) {
    return {
      detachS: core - RULES.detachBeforeRoarS,
      roarStartS: core,
      detachSrc: 'fallback' as CueSource,
      roarSrc: 'detected' as CueSource,
    };
  }
  const detachS = frameTime(f, dip.start);
  const roarStartS = Math.max(
    core,
    frameTime(f, dip.end),
    detachS + RULES.dipToRoarMinS,
  );
  return {
    detachS,
    roarStartS,
    detachSrc: 'detected' as CueSource,
    roarSrc: 'detected' as CueSource,
  };
}

function findCues(f: Features, fb: Detection): Detection {
  const rise = detectRise(f);
  const cutIndex = detectCut(f);
  const {coreIndex, dip} = locateRoar(f, cutIndex);
  const roar = roarCues(f, fb.cues, coreIndex, dip);
  return {
    cues: {
      riseS: rise ?? fb.cues.riseS,
      detachS: roar.detachS,
      roarStartS: roar.roarStartS,
      touchdownS: cutIndex === null ? fb.cues.touchdownS : frameTime(f, cutIndex),
    },
    cueSource: {
      riseS: rise === null ? 'fallback' : 'detected',
      detachS: roar.detachSrc,
      roarStartS: roar.roarSrc,
      touchdownS: cutIndex === null ? 'fallback' : 'detected',
    },
  };
}

function isOrdered(c: Cues, durationS: number): boolean {
  return (
    c.riseS + RULES.minGapS <= c.detachS &&
    c.detachS < c.roarStartS &&
    c.roarStartS + RULES.minGapS <= c.touchdownS &&
    c.touchdownS < durationS
  );
}

export function detectCues(f: Features, durationS: number): Detection {
  const fb = fallbackDetection(durationS);
  const found = findCues(f, fb);
  const {cues, cueSource} = isOrdered(found.cues, durationS) ? found : fb;
  return {
    cues: {
      riseS: round3(cues.riseS),
      detachS: round3(cues.detachS),
      roarStartS: round3(cues.roarStartS),
      touchdownS: round3(cues.touchdownS),
    },
    cueSource,
  };
}

export function buildPhases(
  cues: Cues,
  durationS: number,
): Record<PhaseName, Phase> {
  const climbEnd = cues.riseS + RULES.climbShare * (cues.detachS - cues.riseS);
  const fallLen = Math.min(
    Math.max(
      RULES.fallShare * (cues.touchdownS - cues.detachS),
      RULES.fallMinS,
    ),
    RULES.fallMaxS,
  );
  const fallEnd = Math.min(
    cues.detachS + fallLen,
    cues.touchdownS - RULES.boostMinS,
  );
  const t = [
    0,
    cues.riseS,
    climbEnd,
    cues.detachS,
    fallEnd,
    cues.touchdownS,
    durationS,
  ].map(round3);
  const at = (i: number) => t[i] ?? 0;
  return {
    bottom: {startS: at(0), endS: at(1)},
    climb: {startS: at(1), endS: at(2)},
    ceiling: {startS: at(2), endS: at(3)},
    fall: {startS: at(3), endS: at(4)},
    boost: {startS: at(4), endS: at(5)},
    exit: {startS: at(5), endS: at(6)},
  };
}

export function buildTiming(
  detection: Detection,
  durationS: number,
  source: string,
  analyzer: string,
): RampTimingFile {
  const dur = round3(durationS);
  return {
    version: 1,
    source,
    durationS: dur,
    analyzer,
    cues: detection.cues,
    cueSource: detection.cueSource,
    phases: buildPhases(detection.cues, dur),
  };
}

export function analyzeSamples(
  samples: Float32Array,
  sampleRate: number,
  source: string,
  analyzer: string,
  durationS: number = samples.length / sampleRate,
): {timing: RampTimingFile; features: Features} {
  const features = computeFeatures(samples, sampleRate);
  return {
    timing: buildTiming(
      detectCues(features, durationS),
      durationS,
      source,
      analyzer,
    ),
    features,
  };
}
