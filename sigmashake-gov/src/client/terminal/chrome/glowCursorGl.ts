// Port of React Bits Glow Cursor (DavidHDev/react-bits, MIT + Commons Clause).
// Copyright (c) 2026 David Haz.

export const MAX_POINTS = 64;
const FRAME_MS = 16.667;

export type GlowBlendMode = "normal" | "screen" | "plus-lighter";

export interface GlowConfig {
  color: string;
  secondaryColor: string;
  trailLength: number;
  trailWidth: number;
  trailTaper: number;
  followSpeed: number;
  glowIntensity: number;
  glowSpread: number;
  hotspot: number;
  brightness: number;
  opacity: number;
  pulseSpeed: number;
  noiseStrength: number;
  idleFade: boolean;
  idleTimeout: number;
  fadeDuration: number;
  blendMode: GlowBlendMode;
  maxDevicePixelRatio: number;
  enabled: boolean;
}

export const GLOW_DEFAULTS: GlowConfig = {
  color: "#67E8F9",
  secondaryColor: "#A78BFA",
  trailLength: 40,
  trailWidth: 8,
  trailTaper: 0.8,
  followSpeed: 0.16,
  glowIntensity: 1.9,
  glowSpread: 1.2,
  hotspot: 0.65,
  brightness: 1.25,
  opacity: 1,
  pulseSpeed: 1.1,
  noiseStrength: 0.035,
  idleFade: true,
  idleTimeout: 700,
  fadeDuration: 900,
  blendMode: "screen",
  maxDevicePixelRatio: 1.5,
  enabled: true,
};

export const GLOW_FADE_EPSILON = 0.002;

export const VERTEX_SHADER = `
attribute vec2 position;
attribute vec2 uv;
varying vec2 vUv;

void main() {
  vUv = uv;
  gl_Position = vec4(position, 0.0, 1.0);
}
`;

export const FRAGMENT_SHADER = `
precision highp float;

#define MAX_POINTS 64

uniform vec2 uResolution;
uniform vec2 uPoints[MAX_POINTS];
uniform float uPointCount;
uniform vec3 uColor;
uniform vec3 uSecondaryColor;
uniform float uTrailWidth;
uniform float uTaper;
uniform float uGlowIntensity;
uniform float uGlowSpread;
uniform float uHotspot;
uniform float uBrightness;
uniform float uOpacity;
uniform float uPulseSpeed;
uniform float uNoiseStrength;
uniform float uNormalBlend;
uniform float uTime;
uniform float uFade;

varying vec2 vUv;

float sRGB(float x) {
  if (x <= 0.00031308) return 12.92 * x;
  return 1.055 * pow(x, 1.0 / 2.4) - 0.055;
}

float hash(vec2 p) {
  return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453123);
}

float filmGrain(vec2 p, float time) {
  float frame = time * 18.0;
  float frameIndex = mod(floor(frame), 256.0);
  float nextFrameIndex = mod(frameIndex + 1.0, 256.0);
  float blend = fract(frame);
  blend = blend * blend * (3.0 - 2.0 * blend);
  vec2 pixel = floor(p);
  float current = hash(pixel + vec2(frameIndex * 17.0, frameIndex * 31.0));
  float next = hash(pixel + vec2(nextFrameIndex * 17.0, nextFrameIndex * 31.0));
  return mix(current, next, blend) * 2.0 - 1.0;
}

void main() {
  vec2 pixel = vUv * uResolution;
  float denominator = max(uPointCount - 1.0, 1.0);
  float strongest = 0.0;
  float strongestCore = 0.0;
  float colorWeight = 0.0;
  vec3 colorSum = vec3(0.0);

  for (int i = 0; i < MAX_POINTS - 1; i++) {
    float index = float(i);
    float active = 1.0 - step(uPointCount - 1.0, index);
    vec2 start = uPoints[i];
    vec2 end = uPoints[i + 1];
    vec2 toPixel = pixel - start;
    vec2 segment = end - start;
    float along = clamp(dot(toPixel, segment) / max(dot(segment, segment), 0.0001), 0.0, 1.0);
    float progress = clamp((index + along) / denominator, 0.0, 1.0);
    float life = pow(max(1.0 - progress, 0.0), mix(0.55, 1.25, uTaper));
    float width = uTrailWidth * mix(1.0, 0.25, pow(progress, mix(0.55, 1.6, uTaper)));
    float distanceToTrail = length(toPixel - segment * along);
    float falloff = max(width * (0.8 + uGlowSpread * 1.4), 0.5);
    float beam = min(1.0, (falloff * falloff) / (distanceToTrail * distanceToTrail + falloff * falloff));
    float core = exp(-pow(distanceToTrail / max(width, 0.5), 2.0) * 2.5);
    float pulseAmount = min(abs(uPulseSpeed), 1.0);
    float pulse = 1.0 + sin(uTime * uPulseSpeed * 3.0 - progress * 11.0) * 0.16 * pulseAmount;
    float intensity = (core + beam * uGlowIntensity * 0.55) * life * pulse * active;
    vec3 segmentColor = mix(uColor, uSecondaryColor, progress);

    strongest = max(strongest, intensity);
    strongestCore = max(strongestCore, core * life * active);
    colorSum += segmentColor * intensity;
    colorWeight += intensity;
  }

  float grain = filmGrain(pixel, uTime);
  float noiseAmount = (1.0 - exp(-uNoiseStrength * 2.2)) * 0.4;
  float alpha = clamp(strongest * uOpacity * uFade, 0.0, 1.0);
  if (alpha < 0.0005) discard;

  vec3 color = colorSum / max(colorWeight, 0.0001);
  color = mix(color, vec3(1.0), smoothstep(0.25, 0.95, strongestCore) * uHotspot);
  float luminance = sRGB(clamp(strongest * uBrightness, 0.0, 1.0));
  luminance *= 1.0 + grain * noiseAmount;
  vec3 additiveColor = color * luminance;
  float normalAlpha = clamp(strongest * uBrightness * uOpacity * uFade, 0.0, 1.0);
  vec3 normalColor = mix(color, vec3(1.0), smoothstep(0.45, 1.0, strongestCore) * uHotspot * 0.35);
  gl_FragColor = vec4(mix(additiveColor, normalColor, uNormalBlend), mix(alpha, normalAlpha, uNormalBlend));
}
`;

export const clamp = (value: number, min: number, max: number): number =>
  Math.min(Math.max(value, min), max);

export const hexToRgb = (hex: string): [number, number, number] => {
  let value = (hex || "").replace("#", "").trim();
  if (value.length === 3) {
    value = value
      .split("")
      .map((char: string) => char + char)
      .join("");
  }
  const parsed = Number.parseInt(value || "000000", 16);
  return [((parsed >> 16) & 255) / 255, ((parsed >> 8) & 255) / 255, (parsed & 255) / 255];
};

export interface GlowPoint {
  x: number;
  y: number;
}

export interface GlowTrailState {
  points: Float64Array;
  target: GlowPoint;
  head: GlowPoint;
  initialized: boolean;
  pointerInside: boolean;
  fade: number;
  fadeTarget: number;
  lastInputTime: number;
  lastFrameTime: number;
}

export function createGlowTrailState(now: number): GlowTrailState {
  return {
    points: new Float64Array(MAX_POINTS * 2),
    target: { x: 0, y: 0 },
    head: { x: 0, y: 0 },
    initialized: false,
    pointerInside: false,
    fade: 0,
    fadeTarget: 0,
    lastInputTime: now,
    lastFrameTime: now,
  };
}

export function initializeGlowTrail(state: GlowTrailState, x: number, y: number): void {
  state.target.x = x;
  state.target.y = y;
  state.head.x = x;
  state.head.y = y;
  for (let i = 0; i < MAX_POINTS; i++) {
    state.points[i * 2] = x;
    state.points[i * 2 + 1] = y;
  }
  state.initialized = true;
  state.fade = 1;
}

export function noteGlowPointer(state: GlowTrailState, x: number, y: number, now: number): void {
  if (!state.initialized) initializeGlowTrail(state, x, y);
  state.target.x = x;
  state.target.y = y;
  state.pointerInside = true;
  state.lastInputTime = now;
}

export function glowPointerLeft(state: GlowTrailState, now: number): void {
  state.pointerInside = false;
  state.lastInputTime = now;
}

export function pointerToGlowSpace(
  clientX: number,
  clientY: number,
  rect: { left: number; top: number; width: number; height: number },
): GlowPoint {
  return {
    x: clamp(clientX - rect.left, 0, rect.width),
    y: clamp(rect.height - (clientY - rect.top), 0, rect.height),
  };
}

export function advanceGlowTrail(state: GlowTrailState, followSpeed: number, delta: number): void {
  const headEase = 1 - Math.pow(1 - clamp(followSpeed, 0.01, 0.99), delta);
  const chainBase = clamp(0.28 + followSpeed * 0.35, 0.08, 0.92);
  const chainEase = 1 - Math.pow(1 - chainBase, delta);
  const p = state.points;
  state.head.x += (state.target.x - state.head.x) * headEase;
  state.head.y += (state.target.y - state.head.y) * headEase;
  p[0] = state.head.x;
  p[1] = state.head.y;
  for (let i = 1; i < MAX_POINTS; i++) {
    const px = p[i * 2] ?? 0;
    const py = p[i * 2 + 1] ?? 0;
    p[i * 2] = px + ((p[i * 2 - 2] ?? 0) - px) * chainEase;
    p[i * 2 + 1] = py + ((p[i * 2 - 1] ?? 0) - py) * chainEase;
  }
}

export function glowFadeTarget(
  state: Pick<GlowTrailState, "initialized" | "pointerInside" | "lastInputTime">,
  config: Pick<GlowConfig, "idleFade" | "idleTimeout" | "enabled">,
  now: number,
): number {
  const idleFor = now - state.lastInputTime;
  const shouldFade = config.idleFade && (!state.pointerInside || idleFor > config.idleTimeout);
  return state.initialized && config.enabled && !shouldFade ? 1 : 0;
}

export function advanceGlowFade(
  fade: number,
  fadeTarget: number,
  delta: number,
  fadeDuration: number,
): number {
  const fadeStep = (FRAME_MS * delta) / Math.max(fadeDuration, 16);
  return fade + (fadeTarget - fade) * Math.min(1, fadeStep * 7);
}

export function stepGlowFrame(state: GlowTrailState, config: GlowConfig, now: number): void {
  const delta = Math.min((now - state.lastFrameTime) / FRAME_MS, 3);
  state.lastFrameTime = now;
  if (state.initialized) advanceGlowTrail(state, config.followSpeed, delta);
  state.fadeTarget = glowFadeTarget(state, config, now);
  state.fade = advanceGlowFade(state.fade, state.fadeTarget, delta, config.fadeDuration);
}

export function glowShouldStop(state: Pick<GlowTrailState, "fade" | "fadeTarget">): boolean {
  return state.fadeTarget === 0 && state.fade < GLOW_FADE_EPSILON;
}

export interface GlowUniforms {
  uPointCount: number;
  uColor: [number, number, number];
  uSecondaryColor: [number, number, number];
  uTrailWidth: number;
  uTaper: number;
  uGlowIntensity: number;
  uGlowSpread: number;
  uHotspot: number;
  uBrightness: number;
  uOpacity: number;
  uPulseSpeed: number;
  uNoiseStrength: number;
  uNormalBlend: number;
  uTime: number;
  uFade: number;
}

export function resolveGlowUniforms(config: GlowConfig, fade: number, timeSec: number): GlowUniforms {
  return {
    uPointCount: clamp(Math.round(config.trailLength), 2, MAX_POINTS),
    uColor: hexToRgb(config.color),
    uSecondaryColor: hexToRgb(config.secondaryColor),
    uTrailWidth: Math.max(config.trailWidth, 0.1),
    uTaper: clamp(config.trailTaper, 0, 1),
    uGlowIntensity: Math.max(config.glowIntensity, 0),
    uGlowSpread: Math.max(config.glowSpread, 0),
    uHotspot: clamp(config.hotspot, 0, 1),
    uBrightness: Math.max(config.brightness, 0),
    uOpacity: clamp(config.opacity, 0, 1),
    uPulseSpeed: config.pulseSpeed,
    uNoiseStrength: clamp(config.noiseStrength, 0, 1),
    uNormalBlend: config.blendMode === "normal" ? 1 : 0,
    uTime: timeSec,
    uFade: fade,
  };
}

export type GlowRendererAction = "create-gl" | "draw-gl" | "draw-css";

export function glowRendererAction(s: {
  glBroken: boolean;
  hasGl: boolean;
  wantsFrame: boolean;
}): GlowRendererAction {
  if (s.glBroken) return "draw-css";
  if (s.hasGl) return "draw-gl";
  return s.wantsFrame ? "create-gl" : "draw-css";
}

export interface GlowGl {
  readonly canvas: HTMLCanvasElement;
  setSize(width: number, height: number): void;
  draw(state: GlowTrailState, config: GlowConfig, timeSec: number): void;
  clear(): void;
  dispose(): void;
}

const TRIANGLE = new Float32Array([-1, -1, 3, -1, -1, 3, 0, 0, 2, 0, 0, 2]);

function loseContext(gl: WebGLRenderingContext): void {
  gl.getExtension("WEBGL_lose_context")?.loseContext();
}

function compileShader(gl: WebGLRenderingContext, type: number, source: string): WebGLShader | null {
  const shader = gl.createShader(type);
  if (!shader) return null;
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    gl.deleteShader(shader);
    return null;
  }
  return shader;
}

function linkProgram(gl: WebGLRenderingContext): WebGLProgram | null {
  const vertex = compileShader(gl, gl.VERTEX_SHADER, VERTEX_SHADER);
  const fragment = compileShader(gl, gl.FRAGMENT_SHADER, FRAGMENT_SHADER);
  const program = gl.createProgram();
  if (!vertex || !fragment || !program) {
    if (vertex) gl.deleteShader(vertex);
    if (fragment) gl.deleteShader(fragment);
    if (program) gl.deleteProgram(program);
    return null;
  }
  gl.attachShader(program, vertex);
  gl.attachShader(program, fragment);
  gl.linkProgram(program);
  gl.deleteShader(vertex);
  gl.deleteShader(fragment);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    gl.deleteProgram(program);
    return null;
  }
  return program;
}

function acquireContext(
  makeCanvas: () => HTMLCanvasElement,
): { canvas: HTMLCanvasElement; gl: WebGLRenderingContext } | null {
  try {
    const canvas = makeCanvas();
    const gl = canvas.getContext("webgl", {
      alpha: true,
      depth: false,
      stencil: false,
      antialias: false,
      premultipliedAlpha: false,
      preserveDrawingBuffer: false,
      powerPreference: "low-power",
    });
    return gl ? { canvas, gl } : null;
  } catch {
    return null;
  }
}

function configurePipeline(gl: WebGLRenderingContext, program: WebGLProgram, buffer: WebGLBuffer): void {
  gl.useProgram(program);
  gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
  gl.bufferData(gl.ARRAY_BUFFER, TRIANGLE, gl.STATIC_DRAW);
  const positionLoc = gl.getAttribLocation(program, "position");
  const uvLoc = gl.getAttribLocation(program, "uv");
  gl.enableVertexAttribArray(positionLoc);
  gl.vertexAttribPointer(positionLoc, 2, gl.FLOAT, false, 0, 0);
  gl.enableVertexAttribArray(uvLoc);
  gl.vertexAttribPointer(uvLoc, 2, gl.FLOAT, false, 0, 6 * 4);
  gl.clearColor(0, 0, 0, 0);
  gl.disable(gl.DEPTH_TEST);
  gl.enable(gl.BLEND);
  gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
}

function uniformLocations(gl: WebGLRenderingContext, program: WebGLProgram) {
  const loc = (name: string) => gl.getUniformLocation(program, name);
  return {
    uResolution: loc("uResolution"),
    uPoints: loc("uPoints"),
    uPointCount: loc("uPointCount"),
    uColor: loc("uColor"),
    uSecondaryColor: loc("uSecondaryColor"),
    uTrailWidth: loc("uTrailWidth"),
    uTaper: loc("uTaper"),
    uGlowIntensity: loc("uGlowIntensity"),
    uGlowSpread: loc("uGlowSpread"),
    uHotspot: loc("uHotspot"),
    uBrightness: loc("uBrightness"),
    uOpacity: loc("uOpacity"),
    uPulseSpeed: loc("uPulseSpeed"),
    uNoiseStrength: loc("uNoiseStrength"),
    uNormalBlend: loc("uNormalBlend"),
    uTime: loc("uTime"),
    uFade: loc("uFade"),
  };
}

type UniformLocations = ReturnType<typeof uniformLocations>;

function uploadUniforms(
  gl: WebGLRenderingContext,
  L: UniformLocations,
  u: ReturnType<typeof resolveGlowUniforms>,
): void {
  gl.uniform1f(L.uPointCount, u.uPointCount);
  gl.uniform3fv(L.uColor, u.uColor);
  gl.uniform3fv(L.uSecondaryColor, u.uSecondaryColor);
  gl.uniform1f(L.uTrailWidth, u.uTrailWidth);
  gl.uniform1f(L.uTaper, u.uTaper);
  gl.uniform1f(L.uGlowIntensity, u.uGlowIntensity);
  gl.uniform1f(L.uGlowSpread, u.uGlowSpread);
  gl.uniform1f(L.uHotspot, u.uHotspot);
  gl.uniform1f(L.uBrightness, u.uBrightness);
  gl.uniform1f(L.uOpacity, u.uOpacity);
  gl.uniform1f(L.uPulseSpeed, u.uPulseSpeed);
  gl.uniform1f(L.uNoiseStrength, u.uNoiseStrength);
  gl.uniform1f(L.uNormalBlend, u.uNormalBlend);
  gl.uniform1f(L.uTime, u.uTime);
  gl.uniform1f(L.uFade, u.uFade);
}

interface GlowSurface {
  cssWidth: number;
  cssHeight: number;
  dpr: number;
}

function applySurfaceSize(
  canvas: HTMLCanvasElement,
  surface: GlowSurface,
  width: number,
  height: number,
): void {
  const w = Math.max(width, 1);
  const h = Math.max(height, 1);
  const nextDpr = Math.min(window.devicePixelRatio || 1, GLOW_DEFAULTS.maxDevicePixelRatio);
  if (w === surface.cssWidth && h === surface.cssHeight && nextDpr === surface.dpr) return;
  surface.cssWidth = w;
  surface.cssHeight = h;
  surface.dpr = nextDpr;
  canvas.width = Math.floor(w * nextDpr);
  canvas.height = Math.floor(h * nextDpr);
}

interface GlowDrawTarget {
  canvas: HTMLCanvasElement;
  gl: WebGLRenderingContext;
  L: UniformLocations;
  surface: GlowSurface;
  upload: Float32Array;
}

function drawGlowFrame(
  t: GlowDrawTarget,
  state: GlowTrailState,
  config: GlowConfig,
  timeSec: number,
): void {
  const { canvas, gl, L, surface, upload } = t;
  if (gl.isContextLost()) return;
  const u = resolveGlowUniforms(config, state.fade, timeSec);
  upload.set(state.points);
  gl.viewport(0, 0, canvas.width, canvas.height);
  gl.clear(gl.COLOR_BUFFER_BIT);
  gl.uniform2f(L.uResolution, surface.cssWidth, surface.cssHeight);
  gl.uniform2fv(L.uPoints, upload);
  uploadUniforms(gl, L, u);
  gl.drawArrays(gl.TRIANGLES, 0, 3);
}

export function createGlowGl(
  onLost: () => void,
  makeCanvas: () => HTMLCanvasElement = () => document.createElement("canvas"),
): GlowGl | null {
  const acquired = acquireContext(makeCanvas);
  if (!acquired) return null;
  const { canvas, gl } = acquired;

  const program = linkProgram(gl);
  const buffer = gl.createBuffer();
  if (!program || !buffer) {
    if (program) gl.deleteProgram(program);
    if (buffer) gl.deleteBuffer(buffer);
    loseContext(gl);
    return null;
  }

  configurePipeline(gl, program, buffer);

  canvas.className = "ghostmux-pointer-glow__canvas";
  canvas.setAttribute("aria-hidden", "true");
  canvas.style.mixBlendMode = GLOW_DEFAULTS.blendMode;
  canvas.addEventListener("webglcontextlost", onLost);

  const surface: GlowSurface = { cssWidth: 1, cssHeight: 1, dpr: 0 };
  const target: GlowDrawTarget = {
    canvas,
    gl,
    L: uniformLocations(gl, program),
    surface,
    upload: new Float32Array(MAX_POINTS * 2),
  };

  return {
    canvas,
    setSize: (width, height) => applySurfaceSize(canvas, surface, width, height),
    draw: (state, config, timeSec) => drawGlowFrame(target, state, config, timeSec),
    clear() {
      if (gl.isContextLost()) return;
      gl.clear(gl.COLOR_BUFFER_BIT);
    },
    dispose() {
      canvas.removeEventListener("webglcontextlost", onLost);
      if (!gl.isContextLost()) {
        gl.deleteProgram(program);
        gl.deleteBuffer(buffer);
      }
      loseContext(gl);
      canvas.remove();
    },
  };
}
