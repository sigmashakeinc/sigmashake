import { after } from "../lib/timers";
import {
  Component,
  type CSSProperties,
  type ErrorInfo,
  type LazyExoticComponent,
  type ComponentType,
  type ReactNode,
  type RefObject,
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import {
  linuxHostAnimationThrottled,
  subscribeUnthrottled,
} from "../components/graph/raf-coordinator";
import {
  type TerminalBackground,
  canonicalizeYouTubePlaylistUrl,
  clampCanvasBacking,
  framesToSkip,
  isLayerBackground,
  parseYouTubePlaylistId,
  resolveBackgroundLayerStyle,
} from "./background";
import { type AstroScratch, drawAstro, makeAstroScratch } from "./backgrounds/astroTorus";
import { type ReactBitsBackgroundId } from "./backgrounds/catalog";
import {
  type AnimateFailure,
  type BackdropCaps,
  type BackdropRuntimeProps,
  REACT_BITS_LOADERS,
  SIZE_ONCE_BACKGROUNDS,
  TRANSPARENT_BACKGROUND_NAMES,
  WEBGPU_BACKGROUNDS,
  type WebGlCaps,
  backgroundNeedsWebGl,
  backgroundSupported,
  loadReactBitsBackground,
  probeWebGl,
  probeWebGpu,
} from "./backgrounds/reactbits";
import { trackBackdropContexts } from "./backgrounds/releaseContexts";
import {
  getChromeMotionHost,
  subscribeChromeMotionHost,
} from "./chrome/borderGlow";
import {
  isTerminalOutputStreaming,
  subscribeTerminalOutput,
} from "./outputActivity";

function canvas2d(
  canvasEl: HTMLCanvasElement | null,
): { cv: HTMLCanvasElement; cx: CanvasRenderingContext2D } | null {
  if (!canvasEl) return null;
  const context = canvasEl.getContext("2d");
  if (!context) return null;
  return { cv: canvasEl, cx: context };
}

function attachCanvasLifecycle(
  cv: HTMLCanvasElement,
  refs: { raf: { current: number | null }; paused: { current: boolean } },
  tick: () => void,
  resize: (w: number, h: number) => void,
  startLoop: boolean,
  resume: () => void,
): () => void {
  if (startLoop) refs.raf.current = requestAnimationFrame(tick);

  function onVisibility(): void {
    refs.paused.current = document.hidden;
    if (!document.hidden) resume();
  }
  document.addEventListener("visibilitychange", onVisibility);

  const observer = new ResizeObserver((entries) => {
    for (const entry of entries) {
      const { width: w, height: h } = entry.contentRect;
      if (w > 0 && h > 0) resize(Math.floor(w), Math.floor(h));
    }
  });
  observer.observe(cv);
  const unsubscribe = subscribeUnthrottled(resume);

  return () => {
    unsubscribe();
    if (refs.raf.current !== null) cancelAnimationFrame(refs.raf.current);
    document.removeEventListener("visibilitychange", onVisibility);
    observer.disconnect();
  };
}

const FILL_STYLE: CSSProperties = {
  position: "absolute",
  inset: 0,
  width: "100%",
  height: "100%",
};

function drawMatrix(
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  drops: number[],
  fontSize: number,
): void {
  ctx.fillStyle = "rgba(0, 0, 0, 0.05)";
  ctx.fillRect(0, 0, width, height);

  ctx.fillStyle = "#0f0";
  ctx.font = `${fontSize}px monospace`;

  const cols = Math.floor(width / fontSize);
  for (let i = 0; i < cols; i++) {
    const char = String.fromCharCode(0x30a0 + Math.floor(Math.random() * 96));
    const x = i * fontSize;
    const y = (drops[i] ?? 1) * fontSize;
    ctx.fillText(char, x, y);

    if (y > height && Math.random() > 0.975) {
      drops[i] = 0;
    } else {
      drops[i] = (drops[i] ?? 0) + 1;
    }
  }
}

const MATRIX_FONT_SIZE = 14;

interface MatrixLoop {
  cv: HTMLCanvasElement;
  cx: CanvasRenderingContext2D;
  drops: { current: number[] };
  width: number;
  height: number;
  skipFrames: number;
}

function resizeMatrix(loop: MatrixLoop, w: number, h: number): void {
  const clamped = clampCanvasBacking(w, h);
  loop.cv.width = clamped.width;
  loop.cv.height = clamped.height;
  loop.width = clamped.width;
  loop.height = clamped.height;
  const cols = Math.floor(loop.width / MATRIX_FONT_SIZE);
  loop.drops.current = Array.from({ length: cols }, () =>
    Math.floor(Math.random() * 20),
  );
  loop.cx.clearRect(0, 0, loop.width, loop.height);
}

function stepMatrix(
  loop: MatrixLoop,
  paused: { current: boolean },
  prefersReduced: MediaQueryList,
): void {
  if (paused.current || document.hidden || prefersReduced.matches) return;
  if (loop.skipFrames > 0) {
    loop.skipFrames--;
    return;
  }
  const startedAt = performance.now();
  drawMatrix(loop.cx, loop.width, loop.height, loop.drops.current, MATRIX_FONT_SIZE);
  loop.skipFrames = framesToSkip(performance.now() - startedAt);
}

function startMatrixLoop(
  cv: HTMLCanvasElement,
  cx: CanvasRenderingContext2D,
  refs: {
    drops: { current: number[] };
    raf: { current: number | null };
    paused: { current: boolean };
  },
): () => void {
  const loop: MatrixLoop = {
    cv,
    cx,
    drops: refs.drops,
    width: cv.clientWidth,
    height: cv.clientHeight,
    skipFrames: 0,
  };
  resizeMatrix(loop, loop.width || cv.offsetWidth, loop.height || cv.offsetHeight);

  const prefersReduced = window.matchMedia("(prefers-reduced-motion: reduce)");
  const throttled = linuxHostAnimationThrottled();
  let stopped = throttled;

  function tick(): void {
    stepMatrix(loop, refs.paused, prefersReduced);
    if (linuxHostAnimationThrottled()) {
      stopped = true;
      return;
    }
    refs.raf.current = requestAnimationFrame(tick);
  }

  function resume(): void {
    if (!stopped || linuxHostAnimationThrottled()) return;
    stopped = false;
    refs.raf.current = requestAnimationFrame(tick);
  }

  if (prefersReduced.matches || throttled) {
    drawMatrix(cx, loop.width, loop.height, refs.drops.current, MATRIX_FONT_SIZE);
  }

  return attachCanvasLifecycle(
    cv,
    refs,
    tick,
    (w, h) => {
      resizeMatrix(loop, w, h);
      resume();
      if (stopped) {
        drawMatrix(cx, loop.width, loop.height, refs.drops.current, MATRIX_FONT_SIZE);
      }
    },
    !throttled,
    resume,
  );
}

function MatrixCanvas() {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const dropsRef = useRef<number[]>([]);
  const rafRef = useRef<number | null>(null);
  const pausedRef = useRef(false);

  useEffect(() => {
    const target = canvas2d(canvasRef.current);
    if (!target) return;
    return startMatrixLoop(target.cv, target.cx, {
      drops: dropsRef,
      raf: rafRef,
      paused: pausedRef,
    });
  }, []);

  return <canvas ref={canvasRef} style={FILL_STYLE} />;
}

interface AstroLoop {
  cv: HTMLCanvasElement;
  ctx: CanvasRenderingContext2D;
  scratch: AstroScratch;
  skipFrames: number;
}

function resizeAstro(loop: AstroLoop, w: number, h: number): void {
  const clamped = clampCanvasBacking(w, h);
  if (clamped.width === loop.scratch.width && clamped.height === loop.scratch.height) {
    return;
  }
  loop.cv.width = clamped.width;
  loop.cv.height = clamped.height;
  loop.scratch = makeAstroScratch(clamped.width, clamped.height);
}

interface AstroRefs {
  raf: { current: number | null };
  paused: { current: boolean };
  flood: { current: boolean };
  angles: { current: { A: number; B: number } };
}

function stepAstro(loop: AstroLoop, refs: AstroRefs, prefersReduced: MediaQueryList): void {
  if (refs.paused.current || refs.flood.current || document.hidden) return;
  if (loop.skipFrames > 0) {
    loop.skipFrames--;
    return;
  }
  const angles = refs.angles.current;
  if (!prefersReduced.matches) {
    angles.A += 0.008;
    angles.B += 0.003;
  }
  const startedAt = performance.now();
  drawAstro(loop.ctx, loop.scratch, angles.A, angles.B);
  loop.skipFrames = framesToSkip(performance.now() - startedAt);
}

function startAstroLoop(
  cv: HTMLCanvasElement,
  ctx: CanvasRenderingContext2D,
  refs: AstroRefs,
): () => void {
  const initial = clampCanvasBacking(cv.offsetWidth || 800, cv.offsetHeight || 600);
  const loop: AstroLoop = {
    cv,
    ctx,
    scratch: makeAstroScratch(initial.width, initial.height),
    skipFrames: 0,
  };
  cv.width = loop.scratch.width;
  cv.height = loop.scratch.height;

  const prefersReduced = window.matchMedia("(prefers-reduced-motion: reduce)");
  const throttled = linuxHostAnimationThrottled();
  let stopped = throttled;

  drawAstro(ctx, loop.scratch, refs.angles.current.A, refs.angles.current.B);

  function tick(): void {
    stepAstro(loop, refs, prefersReduced);
    if (linuxHostAnimationThrottled()) {
      stopped = true;
      return;
    }
    refs.raf.current = requestAnimationFrame(tick);
  }

  function resume(): void {
    if (!stopped || linuxHostAnimationThrottled()) return;
    stopped = false;
    refs.raf.current = requestAnimationFrame(tick);
  }

  return attachCanvasLifecycle(
    cv,
    refs,
    tick,
    (w, h) => {
      resizeAstro(loop, w, h);
      resume();
      if (stopped) {
        drawAstro(ctx, loop.scratch, refs.angles.current.A, refs.angles.current.B);
      }
    },
    !throttled,
    resume,
  );
}

function AstroCanvas() {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const rafRef    = useRef<number | null>(null);
  const pausedRef = useRef(false);
  const flooded = useBackdropPaused();
  const floodRef = useRef(flooded);
  useEffect(() => {
    floodRef.current = flooded;
  }, [flooded]);
  const anglesRef = useRef({ A: 1.0, B: 0.5 });

  useEffect(() => {
    const target = canvas2d(canvasRef.current);
    if (!target) return;
    return startAstroLoop(target.cv, target.cx, {
      raf: rafRef,
      paused: pausedRef,
      flood: floodRef,
      angles: anglesRef,
    });
  }, []);

  return <canvas ref={canvasRef} style={FILL_STYLE} />;
}

const SOLID_BACKDROP_STYLE: CSSProperties = {
  position: "absolute",
  inset: 0,
  width: "100%",
  height: "100%",
  background: "var(--color-surface-0)",
};

const CLEAR_BACKDROP_STYLE: CSSProperties = {
  ...SOLID_BACKDROP_STYLE,
  background: "transparent",
};

function SolidBackdrop({ clear = false }: { clear?: boolean }) {
  return <div aria-hidden="true" style={clear ? CLEAR_BACKDROP_STYLE : SOLID_BACKDROP_STYLE} />;
}

function AstroFallback() {
  return (
    <div
      data-bg-fallback="astro"
      style={{ position: "absolute", inset: 0, width: "100%", height: "100%" }}
    >
      <AstroCanvas />
    </div>
  );
}

function isReactBitsKind(kind: string): kind is ReactBitsBackgroundId {
  return Object.prototype.hasOwnProperty.call(REACT_BITS_LOADERS, kind);
}

const REDUCED_MOTION_QUERY = "(prefers-reduced-motion: reduce)";

function subscribeReducedMotion(onChange: () => void): () => void {
  const query = window.matchMedia(REDUCED_MOTION_QUERY);
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}

function prefersReducedMotion(): boolean {
  return window.matchMedia(REDUCED_MOTION_QUERY).matches;
}

export interface OutputSignal {
  subscribe: (listener: () => void) => () => void;
  isStreaming: () => boolean;
}

export const backdropDeps: {
  load: (
    kind: ReactBitsBackgroundId,
  ) => Promise<{ default: ComponentType<BackdropRuntimeProps> }>;
  probeWebGpu: () => Promise<boolean>;
  probeWebGl: () => Promise<WebGlCaps>;
  output: OutputSignal;
} = {
  load: loadReactBitsBackground,
  probeWebGpu,
  probeWebGl: () => Promise.resolve(probeWebGl()),
  output: {
    subscribe: subscribeTerminalOutput,
    isStreaming: isTerminalOutputStreaming,
  },
};

let webGpuProbe: Promise<boolean> | null = null;

function webGpuAvailable(): Promise<boolean> {
  webGpuProbe ??= backdropDeps.probeWebGpu();
  return webGpuProbe;
}

let webGlProbe: Promise<WebGlCaps> | null = null;

function webGlAvailable(): Promise<WebGlCaps> {
  webGlProbe ??= backdropDeps.probeWebGl();
  return webGlProbe;
}

let knownCaps: BackdropCaps | null = null;
const capsListeners = new Set<() => void>();

export async function ensureBackdropCaps(): Promise<BackdropCaps> {
  const [webgpu, gl] = await Promise.all([webGpuAvailable(), webGlAvailable()]);
  if (knownCaps === null) {
    knownCaps = { webgpu, webgl1: gl.webgl1, webgl2: gl.webgl2 };
    for (const listener of [...capsListeners]) listener();
  }
  return knownCaps;
}

function subscribeCaps(onChange: () => void): () => void {
  capsListeners.add(onChange);
  return () => {
    capsListeners.delete(onChange);
  };
}

function readCaps(): BackdropCaps | null {
  return knownCaps;
}

export function useBackdropCaps(): BackdropCaps | null {
  const caps = useSyncExternalStore(subscribeCaps, readCaps, readCaps);
  useEffect(() => {
    void ensureBackdropCaps();
  }, []);
  return caps;
}

type SupportState = "pending" | "ready" | "missing";

function useBackdropSupport(kind: ReactBitsBackgroundId, skipProbe: boolean): SupportState {
  const needsGpu = WEBGPU_BACKGROUNDS.has(kind);
  const needsGl = backgroundNeedsWebGl(kind);
  const needed = !skipProbe && (needsGpu || needsGl);
  const [state, setState] = useState<SupportState>("pending");
  useEffect(() => {
    if (!needed) return;
    let active = true;
    void Promise.all([
      needsGpu ? webGpuAvailable() : Promise.resolve(true),
      needsGl
        ? webGlAvailable()
        : Promise.resolve({ webgl1: true, webgl2: true }),
    ]).then(([webgpu, gl]) => {
      if (!active) return;
      const caps: BackdropCaps = {
        webgpu,
        webgl1: gl.webgl1,
        webgl2: gl.webgl2,
      };
      setState(backgroundSupported(kind, caps) ? "ready" : "missing");
    });
    return () => {
      active = false;
    };
  }, [kind, needed, needsGpu, needsGl]);
  return needed ? state : "ready";
}

export const RESIZE_SETTLE_MS = 400;
export const RESIZE_REMOUNT_RATIO = 0.02;

interface StageSize {
  width: number;
  height: number;
}

function sizeChanged(from: StageSize, to: StageSize): boolean {
  return (
    Math.abs(to.width - from.width) > from.width * RESIZE_REMOUNT_RATIO ||
    Math.abs(to.height - from.height) > from.height * RESIZE_REMOUNT_RATIO
  );
}

function ContextScope({ children }: { children: ReactNode }) {
  const scopeRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const scope = scopeRef.current;
    if (scope === null) return;
    return trackBackdropContexts(scope);
  }, []);
  return (
    <div ref={scopeRef} style={FILL_STYLE}>
      {children}
    </div>
  );
}

function visibleStageSize(entries: readonly ResizeObserverEntry[]): StageSize | null {
  const entry = entries[entries.length - 1];
  if (entry === undefined) return null;
  const { width, height } = entry.contentRect;
  return width > 0 && height > 0 ? { width, height } : null;
}

function observeStageSize(
  stage: HTMLDivElement,
  sizeOnce: boolean,
  onFirst: () => void,
  onSettled: () => void,
): () => void {
  let mounted: StageSize | null = null;
  let timer: (() => void) | null = null;
  const cancelTimer = (): void => {
    if (timer !== null) timer();
    timer = null;
  };
  const observer = new ResizeObserver((entries) => {
    const next = visibleStageSize(entries);
    if (next === null) return;
    if (mounted === null) {
      mounted = next;
      onFirst();
      return;
    }
    if (!sizeOnce) return;
    cancelTimer();
    if (!sizeChanged(mounted, next)) return;
    timer = after(RESIZE_SETTLE_MS, () => {
      timer = null;
      mounted = next;
      onSettled();
    });
  });
  observer.observe(stage);
  return () => {
    cancelTimer();
    observer.disconnect();
  };
}

function useStageSize(
  stageRef: RefObject<HTMLDivElement | null>,
  sizeOnce: boolean,
): { ready: boolean; generation: number } {
  const [ready, setReady] = useState(false);
  const [generation, setGeneration] = useState(0);

  useEffect(() => {
    const stage = stageRef.current;
    if (stage === null) return;
    return observeStageSize(
      stage,
      sizeOnce,
      () => setReady(true),
      () => setGeneration((value) => value + 1),
    );
  }, [sizeOnce, stageRef]);

  return { ready, generation };
}

function ReactBitsStage({
  kind,
  clear,
  children,
}: {
  kind: ReactBitsBackgroundId;
  clear: boolean;
  children: ReactNode;
}) {
  const stageRef = useRef<HTMLDivElement>(null);
  const sizeOnce = SIZE_ONCE_BACKGROUNDS.has(kind);
  const { ready, generation } = useStageSize(stageRef, sizeOnce);

  return (
    <div ref={stageRef} style={FILL_STYLE}>
      {ready ? (
        <ContextScope key={generation}>{children}</ContextScope>
      ) : (
        <SolidBackdrop clear={clear} />
      )}
    </div>
  );
}

const lazyBackdrops = new Map<
  ReactBitsBackgroundId,
  LazyExoticComponent<ComponentType<BackdropRuntimeProps>>
>();

export function resetBackdropCaches(): void {
  lazyBackdrops.clear();
  webGpuProbe = null;
  webGlProbe = null;
  knownCaps = null;
}

function lazyBackdrop(
  kind: ReactBitsBackgroundId,
): LazyExoticComponent<ComponentType<BackdropRuntimeProps>> {
  let component = lazyBackdrops.get(kind);
  if (component === undefined) {
    component = lazy(() =>
      backdropDeps.load(kind).catch((error: unknown) => {
        lazyBackdrops.delete(kind);
        throw error;
      }),
    );
    lazyBackdrops.set(kind, component);
  }
  return component;
}

class BackdropErrorBoundary extends Component<
  { kind: string; clear: boolean; children: ReactNode },
  { failed: boolean }
> {
  override state = { failed: false };

  static getDerivedStateFromError(): { failed: boolean } {
    return { failed: true };
  }

  override componentDidCatch(error: Error, _info: ErrorInfo): void {
    console.warn(
      `[ghostmux] background "${this.props.kind}" failed. Showing astro.`,
      error,
    );
  }

  override render(): ReactNode {
    if (!this.state.failed) return this.props.children;
    return this.props.clear ? <SolidBackdrop clear /> : <AstroFallback />;
  }
}

function subscribeOutputSignal(listener: () => void): () => void {
  return backdropDeps.output.subscribe(listener);
}

function readOutputStreaming(): boolean {
  return backdropDeps.output.isStreaming();
}

function useBackdropPaused(): boolean {
  return useSyncExternalStore(
    subscribeOutputSignal,
    readOutputStreaming,
    () => false,
  );
}

function subscribeHostMotion(onChange: () => void): () => void {
  return subscribeChromeMotionHost(() => onChange());
}

function readHostHoldsMotion(): boolean {
  return getChromeMotionHost() === "linux";
}

function supportsTransparentMode(kind: ReactBitsBackgroundId): boolean {
  return TRANSPARENT_BACKGROUND_NAMES.has(REACT_BITS_LOADERS[kind].name);
}

interface BackdropMotion {
  mediaReduced: boolean;
  hostHoldsMotion: boolean;
  paused: boolean;
  transparentMode: boolean;
  heldHost: boolean;
  animateFailed: AnimateFailure | null;
  still: boolean;
  support: SupportState;
  stillFailed: boolean;
  onStillUnavailable: () => void;
  onAnimateUnavailable: (reason: AnimateFailure) => void;
}

function useBackdropMotion(kind: ReactBitsBackgroundId, glass: boolean): BackdropMotion {
  const mediaReduced = useSyncExternalStore(
    subscribeReducedMotion,
    prefersReducedMotion,
    () => false,
  );
  const hostHoldsMotion = useSyncExternalStore(
    subscribeHostMotion,
    readHostHoldsMotion,
    () => false,
  );
  const paused = useBackdropPaused();
  const transparentMode = glass && supportsTransparentMode(kind);
  const heldHost = transparentMode && hostHoldsMotion;
  const [animateFailure, setAnimateFailure] = useState<{
    kind: string;
    reason: AnimateFailure;
  } | null>(null);
  const onAnimateUnavailable = useCallback(
    (reason: AnimateFailure) => setAnimateFailure({ kind, reason }),
    [kind],
  );
  const animateFailed = animateFailure?.kind === kind ? animateFailure.reason : null;
  const still = heldHost && (mediaReduced || animateFailed === "create");
  const support = useBackdropSupport(kind, heldHost);
  const [stillFailedKind, setStillFailedKind] = useState<string | null>(null);
  if (!still && stillFailedKind !== null) setStillFailedKind(null);
  const onStillUnavailable = useCallback(() => setStillFailedKind(kind), [kind]);
  return {
    mediaReduced,
    hostHoldsMotion,
    paused,
    transparentMode,
    heldHost,
    animateFailed,
    still,
    support,
    stillFailed: stillFailedKind === kind,
    onStillUnavailable,
    onAnimateUnavailable,
  };
}

function failedBackdrop(glass: boolean): ReactNode {
  return glass ? <SolidBackdrop clear /> : <AstroFallback />;
}

function motionHeld(m: BackdropMotion): boolean {
  if (m.transparentMode) return false;
  return m.mediaReduced || m.hostHoldsMotion;
}

function animationAbandoned(m: BackdropMotion): boolean {
  if (m.animateFailed === "lost") return true;
  return m.animateFailed !== null && !m.heldHost;
}

function backdropFallback(m: BackdropMotion, glass: boolean): ReactNode | null {
  if (motionHeld(m) || m.support === "pending") return <SolidBackdrop clear={glass} />;
  if (m.support === "missing") return failedBackdrop(glass);
  if (m.still && m.stillFailed) return <SolidBackdrop clear />;
  if (animationAbandoned(m)) return failedBackdrop(glass);
  return null;
}

function ReactBitsBackdrop({
  kind,
  glass,
}: {
  kind: ReactBitsBackgroundId;
  glass: boolean;
}) {
  const motion = useBackdropMotion(kind, glass);
  const fallback = backdropFallback(motion, glass);
  if (fallback !== null) return fallback;

  const Backdrop = lazyBackdrop(kind);
  return (
    <ReactBitsStage kind={kind} clear={glass}>
      <BackdropErrorBoundary kind={kind} clear={glass}>
        <Suspense fallback={<SolidBackdrop clear={glass} />}>
          <Backdrop
            paused={motion.paused || motion.still}
            transparent={motion.transparentMode}
            still={motion.still}
            onStillUnavailable={motion.onStillUnavailable}
            onAnimateUnavailable={motion.onAnimateUnavailable}
          />
        </Suspense>
      </BackdropErrorBoundary>
    </ReactBitsStage>
  );
}

const LAYER_BASE: CSSProperties = {
  position: "absolute",
  inset: 0,
  width: "100%",
  height: "100%",
  zIndex: 0,
  overflow: "hidden",
  pointerEvents: "none",
};

const MUTE_BUTTON_STYLE: CSSProperties = {
  position: "absolute",
  right: 8,
  bottom: 8,
  zIndex: 1,
  pointerEvents: "auto",
  border: "1px solid var(--color-line-1)",
  borderRadius: 6,
  padding: "4px 8px",
  fontSize: 11,
  lineHeight: 1.2,
  color: "var(--color-fg-1, #fff)",
  background: "var(--color-surface-1, rgba(0,0,0,0.55))",
  cursor: "pointer",
};

const IFRAME_STYLE: CSSProperties = {
  border: 0,
  width: "100%",
  height: "100%",
  pointerEvents: "none",
};

function solidLayer(background: TerminalBackground): ReactNode {
  const bgStyle = background.color
    ? resolveBackgroundLayerStyle(background)
    : { background: "var(--color-surface-0)" };
  return <div className="ghostmux-bg-layer" style={{ ...LAYER_BASE, ...bgStyle }} />;
}

function imageLayer(background: TerminalBackground): ReactNode {
  const bgStyle = resolveBackgroundLayerStyle(background);
  return <div className="ghostmux-bg-layer" style={{ ...LAYER_BASE, ...bgStyle }} />;
}

function muteButton(
  currentlyMuted: boolean,
  onBackgroundPatch: ((patch: { muted: boolean }) => void) | undefined,
): ReactNode {
  return (
    <button
      type="button"
      aria-label={currentlyMuted ? "Unmute playlist" : "Mute playlist"}
      onClick={() => onBackgroundPatch?.({ muted: !currentlyMuted })}
      style={MUTE_BUTTON_STYLE}
    >
      {currentlyMuted ? "Unmute" : "Mute"}
    </button>
  );
}

function iframeLayer(
  url: string,
  background: TerminalBackground,
  onBackgroundPatch: ((patch: { muted: boolean }) => void) | undefined,
  preview: boolean,
): ReactNode {
  const isYouTubePlaylist = parseYouTubePlaylistId(url) != null;
  const currentlyMuted = preview || background.muted !== false;
  const iframeSrc = isYouTubePlaylist
    ? (canonicalizeYouTubePlaylistUrl(url, {
        muted: currentlyMuted,
      }) ?? url)
    : url;
  return (
    <div className="ghostmux-bg-layer" style={LAYER_BASE}>
      <iframe
        src={iframeSrc}
        sandbox={
          preview && !isYouTubePlaylist
            ? ""
            : "allow-scripts allow-same-origin"
        }
        {...(isYouTubePlaylist
          ? {
              allow: "autoplay; encrypted-media; picture-in-picture",
              title: "YouTube playlist background",
            }
          : { title: "Terminal background" })}
        style={IFRAME_STYLE}
        tabIndex={-1}
        aria-hidden="true"
      />
      {isYouTubePlaylist && !preview && muteButton(currentlyMuted, onBackgroundPatch)}
    </div>
  );
}

function canvasLayer(canvas: ReactNode): ReactNode {
  return (
    <div className="ghostmux-bg-layer" style={LAYER_BASE}>
      {canvas}
    </div>
  );
}

function reactBitsLayer(kind: ReactBitsBackgroundId, glass: boolean): ReactNode {
  return (
    <div
      className="ghostmux-bg-layer"
      style={LAYER_BASE}
      aria-hidden="true"
    >
      <ReactBitsBackdrop key={kind} kind={kind} glass={glass} />
    </div>
  );
}

export function BackgroundLayer({
  background,
  onBackgroundPatch,
  preview = false,
  glass = false,
}: {
  background: TerminalBackground;
  onBackgroundPatch?: (patch: { muted: boolean }) => void;
  preview?: boolean;
  glass?: boolean;
}) {
  if (!isLayerBackground(background.kind)) {
    return null;
  }

  switch (background.kind) {
    case "solid":
      return solidLayer(background);
    case "image":
      return imageLayer(background);
    case "iframe":
      if (!background.url) return null;
      return iframeLayer(background.url, background, onBackgroundPatch, preview);
    case "matrix":
      return canvasLayer(<MatrixCanvas />);
    case "astro":
      return canvasLayer(<AstroCanvas />);
    default:
      return isReactBitsKind(background.kind) ? reactBitsLayer(background.kind, glass) : null;
  }
}
