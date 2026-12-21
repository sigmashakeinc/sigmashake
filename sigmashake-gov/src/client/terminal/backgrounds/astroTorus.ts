const THETA_STEPS = 120;
const PHI_STEPS = 60;
const ASTRO_MAX_POINTS = THETA_STEPS * PHI_STEPS;
const ASTRO_EMPTY = 255;

export interface AstroScratch {
  width: number;
  height: number;
  zbuf: Float32Array;
  cbuf: Uint8Array;
  touched: Int32Array;
  touchedCount: number;
  groups: number[][];
}

export function makeAstroScratch(width: number, height: number): AstroScratch {
  const px = Math.max(1, width * height);
  return {
    width,
    height,
    zbuf: new Float32Array(px),
    cbuf: new Uint8Array(px).fill(ASTRO_EMPTY),
    touched: new Int32Array(ASTRO_MAX_POINTS),
    touchedCount: 0,
    groups: Array.from({ length: 8 }, (): number[] => []),
  };
}

const R = 1.0;
const r = 0.42;
const K2 = 5;

const SHADE = [
  "rgba(30, 40, 80, 0.55)",
  "rgba(40, 55, 110, 0.60)",
  "rgba(55, 75, 145, 0.65)",
  "rgba(70, 100, 175, 0.70)",
  "rgba(90, 130, 200, 0.75)",
  "rgba(120, 165, 220, 0.80)",
  "rgba(160, 200, 235, 0.85)",
  "rgba(200, 225, 248, 0.90)",
] as const;

const THETA_INC = (2 * Math.PI) / THETA_STEPS;
const PHI_INC = (2 * Math.PI) / PHI_STEPS;

const LX = 0;
const LY = 1 / Math.SQRT2;
const LZ = -1 / Math.SQRT2;

interface FrameView {
  cx: number;
  cy: number;
  K1: number;
  cosA: number;
  sinA: number;
  cosB: number;
  sinB: number;
}

function claimPixel(scratch: AstroScratch, idx: number, ooz: number): boolean {
  const { zbuf, cbuf, touched } = scratch;
  const empty = cbuf[idx] === ASTRO_EMPTY;
  if (!empty && ooz <= (zbuf[idx] ?? -Infinity)) return false;
  if (empty) {
    if (scratch.touchedCount >= touched.length) return false;
    touched[scratch.touchedCount] = idx;
    scratch.touchedCount++;
  }
  zbuf[idx] = ooz;
  return true;
}

function plotSample(
  scratch: AstroScratch,
  v: FrameView,
  cosT: number,
  sinT: number,
  cosP: number,
  sinP: number,
): void {
  const { cosA, sinA, cosB, sinB } = v;
  const circX = R + r * cosT;
  const ox = circX * cosP;
  const oy = circX * sinP;
  const oz = r * sinT;

  const nx0 = cosT * cosP;
  const ny0 = cosT * sinP;
  const nz0 = sinT;

  const ox1 = ox;
  const oy1 = oy * cosA - oz * sinA;
  const oz1 = oy * sinA + oz * cosA;
  const ox2 = ox1 * cosB - oy1 * sinB;
  const oy2 = ox1 * sinB + oy1 * cosB;
  const oz2 = oz1;

  const nx1 = nx0;
  const ny1 = ny0 * cosA - nz0 * sinA;
  const nz1 = ny0 * sinA + nz0 * cosA;
  const nx2 = nx1 * cosB - ny1 * sinB;
  const ny2 = nx1 * sinB + ny1 * cosB;
  const nz2 = nz1;

  const zOff = oz2 + K2;
  if (zOff <= 0) return;
  const ooz = 1 / zOff;
  const sx = Math.round(v.cx + v.K1 * ox2 * ooz);
  const sy = Math.round(v.cy - v.K1 * oy2 * ooz);

  const W = scratch.width;
  if (sx < 0 || sx >= W || sy < 0 || sy >= scratch.height) return;

  const idx = sy * W + sx;
  if (!claimPixel(scratch, idx, ooz)) return;

  const lum = Math.max(0, nx2 * LX + ny2 * LY + nz2 * LZ);
  scratch.cbuf[idx] = Math.min(7, Math.floor(lum * 8));
}

function clearPreviousFrame(scratch: AstroScratch): void {
  const { cbuf, touched } = scratch;
  for (let i = 0; i < scratch.touchedCount; i++) {
    const idx = touched[i];
    if (idx !== undefined) cbuf[idx] = ASTRO_EMPTY;
  }
  scratch.touchedCount = 0;
}

function bucketByShade(scratch: AstroScratch): void {
  const { cbuf, touched, groups } = scratch;
  for (let s = 0; s < 8; s++) {
    const g = groups[s];
    if (g !== undefined) g.length = 0;
  }
  for (let i = 0; i < scratch.touchedCount; i++) {
    const idx = touched[i];
    if (idx === undefined) continue;
    const ci = cbuf[idx];
    if (ci !== undefined && ci < 8) groups[ci]?.push(idx);
  }
}

function paintGroups(ctx: CanvasRenderingContext2D, scratch: AstroScratch): void {
  const W = scratch.width;
  for (let s = 0; s < 8; s++) {
    const pts = scratch.groups[s];
    const shade = SHADE[s];
    if (pts === undefined || pts.length === 0 || shade === undefined) continue;
    ctx.fillStyle = shade;
    for (const i of pts) {
      const px = i % W;
      const py = (i - px) / W;
      ctx.fillRect(px, py, 2, 2);
    }
  }
}

export function drawAstro(
  ctx: CanvasRenderingContext2D,
  scratch: AstroScratch,
  A: number,
  B: number,
): void {
  const width = scratch.width;
  const height = scratch.height;
  ctx.clearRect(0, 0, width, height);
  ctx.fillStyle = "rgba(8, 8, 18, 0.92)";
  ctx.fillRect(0, 0, width, height);

  const scale = Math.min(width, height) * 0.38;
  const view: FrameView = {
    cx: width / 2,
    cy: height / 2,
    K1: (scale * K2) / (K2 + R + r),
    cosA: Math.cos(A),
    sinA: Math.sin(A),
    cosB: Math.cos(B),
    sinB: Math.sin(B),
  };

  clearPreviousFrame(scratch);

  for (let ti = 0; ti < THETA_STEPS; ti++) {
    const theta = ti * THETA_INC;
    const cosT = Math.cos(theta);
    const sinT = Math.sin(theta);
    for (let pi = 0; pi < PHI_STEPS; pi++) {
      const phi = pi * PHI_INC;
      plotSample(scratch, view, cosT, sinT, Math.cos(phi), Math.sin(phi));
    }
  }

  bucketByShade(scratch);
  paintGroups(ctx, scratch);
}
