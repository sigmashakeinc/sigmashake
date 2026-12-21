/// <reference path="../../reactbits-modules.d.ts" />

import { type ComponentType, createElement } from "react";
import type { ReactBitsBackgroundId } from "./catalog";
import { after } from "../../lib/timers";
import { releaseWebglContext } from "./releaseContexts";

export type ReactBitsComponent = ComponentType<Record<string, unknown>>;

export interface ReactBitsModule {
  readonly default?: ReactBitsComponent;
  readonly [exportName: string]: unknown;
}

interface ReactBitsLoader {
  name: string;
  load: () => Promise<ReactBitsModule>;
}

function isComponent(value: unknown): value is ReactBitsComponent {
  return (
    typeof value === "function" || (typeof value === "object" && value !== null)
  );
}

export function resolveReactBitsComponent(
  mod: ReactBitsModule,
  name: string,
): ReactBitsComponent {
  const component = mod.default ?? mod[name];
  if (!isComponent(component)) {
    throw new Error(`React Bits module "${name}" has no component export.`);
  }
  return component;
}

export const REACT_BITS_LOADERS: Readonly<
  Record<ReactBitsBackgroundId, ReactBitsLoader>
> = {
  "acid-squares": {
    name: "AcidSquares",
    load: () => import("@reactbits/backgrounds/AcidSquares/AcidSquares.jsx"),
  },
  "aero-shards": {
    name: "AeroShards",
    load: () => import("@reactbits/backgrounds/AeroShards/AeroShards.jsx"),
  },
  "aurora": {
    name: "Aurora",
    load: () => import("@reactbits/backgrounds/Aurora/Aurora.jsx"),
  },
  "balatro": {
    name: "Balatro",
    load: () => import("@reactbits/backgrounds/Balatro/Balatro.jsx"),
  },
  "ballpit": {
    name: "Ballpit",
    load: () => import("@reactbits/backgrounds/Ballpit/Ballpit.jsx"),
  },
  "beams": {
    name: "Beams",
    load: () => import("@reactbits/backgrounds/Beams/Beams.jsx"),
  },
  "color-bends": {
    name: "ColorBends",
    load: () => import("@reactbits/backgrounds/ColorBends/ColorBends.jsx"),
  },
  "crt-warp": {
    name: "CRTWarp",
    load: () => import("@reactbits/backgrounds/CRTWarp/CRTWarp.jsx"),
  },
  "dark-veil": {
    name: "DarkVeil",
    load: () => import("@reactbits/backgrounds/DarkVeil/DarkVeil.jsx"),
  },
  "dither": {
    name: "Dither",
    load: () => import("@reactbits/backgrounds/Dither/Dither.jsx"),
  },
  "dot-field": {
    name: "DotField",
    load: () => import("@reactbits/backgrounds/DotField/DotField.jsx"),
  },
  "dot-grid": {
    name: "DotGrid",
    load: () => import("@reactbits/backgrounds/DotGrid/DotGrid.jsx"),
  },
  "evil-eye": {
    name: "EvilEye",
    load: () => import("@reactbits/backgrounds/EvilEye/EvilEye.jsx"),
  },
  "faulty-terminal": {
    name: "FaultyTerminal",
    load: () => import("@reactbits/backgrounds/FaultyTerminal/FaultyTerminal.jsx"),
  },
  "ferrofluid": {
    name: "Ferrofluid",
    load: () => import("@reactbits/backgrounds/Ferrofluid/Ferrofluid.jsx"),
  },
  "floating-lines": {
    name: "FloatingLines",
    load: () => import("@reactbits/backgrounds/FloatingLines/FloatingLines.jsx"),
  },
  "galaxy": {
    name: "Galaxy",
    load: () => import("@reactbits/backgrounds/Galaxy/Galaxy.jsx"),
  },
  "ghost-fibers": {
    name: "GhostFibers",
    load: () => import("@reactbits/backgrounds/GhostFibers/GhostFibers.jsx"),
  },
  "gradient-blinds": {
    name: "GradientBlinds",
    load: () => import("@reactbits/backgrounds/GradientBlinds/GradientBlinds.jsx"),
  },
  "gradient-waves": {
    name: "GradientWaves",
    load: () => import("@reactbits/backgrounds/GradientWaves/GradientWaves.jsx"),
  },
  "grainient": {
    name: "Grainient",
    load: () => import("@reactbits/backgrounds/Grainient/Grainient.jsx"),
  },
  "grid-distortion": {
    name: "GridDistortion",
    load: () => import("@reactbits/backgrounds/GridDistortion/GridDistortion.jsx"),
  },
  "grid-motion": {
    name: "GridMotion",
    load: () => import("@reactbits/backgrounds/GridMotion/GridMotion.jsx"),
  },
  "grid-scan": {
    name: "GridScan",
    load: () => import("@reactbits/backgrounds/GridScan/GridScan.jsx"),
  },
  "hyperspeed": {
    name: "Hyperspeed",
    load: () => import("@reactbits/backgrounds/Hyperspeed/Hyperspeed.jsx"),
  },
  "iridescence": {
    name: "Iridescence",
    load: () => import("@reactbits/backgrounds/Iridescence/Iridescence.jsx"),
  },
  "letter-glitch": {
    name: "LetterGlitch",
    load: () => import("@reactbits/backgrounds/LetterGlitch/LetterGlitch.jsx"),
  },
  "light-pillar": {
    name: "LightPillar",
    load: () => import("@reactbits/backgrounds/LightPillar/LightPillar.jsx"),
  },
  "light-rays": {
    name: "LightRays",
    load: () => import("@reactbits/backgrounds/LightRays/LightRays.jsx"),
  },
  "light-tunnel": {
    name: "LightTunnel",
    load: () => import("@reactbits/backgrounds/LightTunnel/LightTunnel.jsx"),
  },
  "lightfall": {
    name: "Lightfall",
    load: () => import("@reactbits/backgrounds/Lightfall/Lightfall.jsx"),
  },
  "lightning": {
    name: "Lightning",
    load: () => import("@reactbits/backgrounds/Lightning/Lightning.jsx"),
  },
  "line-waves": {
    name: "LineWaves",
    load: () => import("@reactbits/backgrounds/LineWaves/LineWaves.jsx"),
  },
  "liquid-chrome": {
    name: "LiquidChrome",
    load: () => import("@reactbits/backgrounds/LiquidChrome/LiquidChrome.jsx"),
  },
  "liquid-ether": {
    name: "LiquidEther",
    load: () => import("@reactbits/backgrounds/LiquidEther/LiquidEther.jsx"),
  },
  "micro-slats": {
    name: "MicroSlats",
    load: () => import("@reactbits/backgrounds/MicroSlats/MicroSlats.jsx"),
  },
  "molten-metal": {
    name: "MoltenMetal",
    load: () => import("@reactbits/backgrounds/MoltenMetal/MoltenMetal.jsx"),
  },
  "orb": {
    name: "Orb",
    load: () => import("@reactbits/backgrounds/Orb/Orb.jsx"),
  },
  "particles": {
    name: "Particles",
    load: () => import("@reactbits/backgrounds/Particles/Particles.jsx"),
  },
  "pattern-waves": {
    name: "PatternWaves",
    load: () => import("@reactbits/backgrounds/PatternWaves/PatternWaves.jsx"),
  },
  "pixel-blast": {
    name: "PixelBlast",
    load: () => import("@reactbits/backgrounds/PixelBlast/PixelBlast.jsx"),
  },
  "pixel-snow": {
    name: "PixelSnow",
    load: () => import("@reactbits/backgrounds/PixelSnow/PixelSnow.jsx"),
  },
  "plasma": {
    name: "Plasma",
    load: () => import("@reactbits/backgrounds/Plasma/Plasma.jsx"),
  },
  "plasma-wave": {
    name: "PlasmaWave",
    load: () => import("@reactbits/backgrounds/PlasmaWave/PlasmaWave.jsx"),
  },
  "prism": {
    name: "Prism",
    load: () => import("@reactbits/backgrounds/Prism/Prism.jsx"),
  },
  "prismatic-burst": {
    name: "PrismaticBurst",
    load: () => import("@reactbits/backgrounds/PrismaticBurst/PrismaticBurst.jsx"),
  },
  "radar": {
    name: "Radar",
    load: () => import("@reactbits/backgrounds/Radar/Radar.jsx"),
  },
  "ripple-grid": {
    name: "RippleGrid",
    load: () => import("@reactbits/backgrounds/RippleGrid/RippleGrid.jsx"),
  },
  "scanner": {
    name: "Scanner",
    load: () => import("@reactbits/backgrounds/Scanner/Scanner.jsx"),
  },
  "shape-grid": {
    name: "ShapeGrid",
    load: () => import("@reactbits/backgrounds/ShapeGrid/ShapeGrid.jsx"),
  },
  "shape-waves": {
    name: "ShapeWaves",
    load: () => import("@reactbits/backgrounds/ShapeWaves/ShapeWaves.jsx"),
  },
  "side-rays": {
    name: "SideRays",
    load: () => import("@reactbits/backgrounds/SideRays/SideRays.jsx"),
  },
  "silk": {
    name: "Silk",
    load: () => import("@reactbits/backgrounds/Silk/Silk.jsx"),
  },
  "sliced-waves": {
    name: "SlicedWaves",
    load: () => import("@reactbits/backgrounds/SlicedWaves/SlicedWaves.jsx"),
  },
  "soft-aurora": {
    name: "SoftAurora",
    load: () => import("@reactbits/backgrounds/SoftAurora/SoftAurora.jsx"),
  },
  "threads": {
    name: "Threads",
    load: () => import("@reactbits/backgrounds/Threads/Threads.jsx"),
  },
  "topography": {
    name: "Topography",
    load: () => import("@reactbits/backgrounds/Topography/Topography.jsx"),
  },
  "waves": {
    name: "Waves",
    load: () => import("@reactbits/backgrounds/Waves/Waves.jsx"),
  },
  "web-threads": {
    name: "WebThreads",
    load: () => import("@reactbits/backgrounds/WebThreads/WebThreads.jsx"),
  },
};

export const WEBGPU_BACKGROUNDS: ReadonlySet<ReactBitsBackgroundId> = new Set<
  ReactBitsBackgroundId
>(["aero-shards", "shape-waves"]);

export const WEBGL2_BACKGROUNDS: ReadonlySet<ReactBitsBackgroundId> = new Set<
  ReactBitsBackgroundId
>([
  "acid-squares",
  "aurora",
  "ghost-fibers",
  "gradient-waves",
  "grainient",
  "light-tunnel",
  "micro-slats",
  "molten-metal",
  "pattern-waves",
  "plasma",
  "prismatic-burst",
  "scanner",
  "sliced-waves",
  "topography",
  "web-threads",
  "grid-distortion",
  "ballpit",
  "beams",
  "color-bends",
  "crt-warp",
  "dither",
  "floating-lines",
  "grid-scan",
  "hyperspeed",
  "light-pillar",
  "liquid-ether",
  "pixel-blast",
  "pixel-snow",
  "silk",
]);

export const WEBGL1_BACKGROUNDS: ReadonlySet<ReactBitsBackgroundId> = new Set<
  ReactBitsBackgroundId
>([
  "balatro",
  "dark-veil",
  "evil-eye",
  "faulty-terminal",
  "ferrofluid",
  "galaxy",
  "gradient-blinds",
  "iridescence",
  "lightfall",
  "light-rays",
  "lightning",
  "line-waves",
  "liquid-chrome",
  "orb",
  "particles",
  "plasma-wave",
  "prism",
  "radar",
  "ripple-grid",
  "side-rays",
  "soft-aurora",
  "threads",
]);

export const SIZE_ONCE_BACKGROUNDS: ReadonlySet<ReactBitsBackgroundId> = new Set<
  ReactBitsBackgroundId
>([
  "aurora",
  "balatro",
  "dark-veil",
  "dot-field",
  "evil-eye",
  "galaxy",
  "grid-scan",
  "iridescence",
  "letter-glitch",
  "light-pillar",
  "light-rays",
  "lightning",
  "line-waves",
  "liquid-chrome",
  "orb",
  "particles",
  "pixel-snow",
  "radar",
  "ripple-grid",
  "shape-grid",
  "side-rays",
  "soft-aurora",
  "waves",
]);

export interface BackdropCaps {
  webgpu: boolean;
  webgl1: boolean;
  webgl2: boolean;
}

export interface WebGlCaps {
  webgl1: boolean;
  webgl2: boolean;
}

export function backgroundSupported(kind: string, caps: BackdropCaps): boolean {
  if (WEBGPU_BACKGROUNDS.has(kind as ReactBitsBackgroundId)) return caps.webgpu;
  if (WEBGL2_BACKGROUNDS.has(kind as ReactBitsBackgroundId)) return caps.webgl2;
  if (WEBGL1_BACKGROUNDS.has(kind as ReactBitsBackgroundId)) return caps.webgl1;
  return true;
}

export function backgroundNeedsWebGl(kind: string): boolean {
  return (
    WEBGL2_BACKGROUNDS.has(kind as ReactBitsBackgroundId) ||
    WEBGL1_BACKGROUNDS.has(kind as ReactBitsBackgroundId)
  );
}

export interface SelectableBackground {
  id: ReactBitsBackgroundId;
  label: string;
  unsupported: boolean;
}

export function selectableBackgrounds(
  catalog: readonly { id: ReactBitsBackgroundId; label: string }[],
  caps: BackdropCaps | null,
  savedKind: string,
): SelectableBackground[] {
  const out: SelectableBackground[] = [];
  for (const entry of catalog) {
    const supported = caps === null || backgroundSupported(entry.id, caps);
    if (supported || entry.id === savedKind) {
      out.push({ id: entry.id, label: entry.label, unsupported: !supported });
    }
  }
  return out;
}

export const WEBGPU_PROBE_TIMEOUT_MS = 3000;

function webGpuAdapterRequest(nav: unknown): (() => unknown) | null {
  if (typeof nav !== "object" || nav === null) return null;
  const gpu: unknown = Reflect.get(nav, "gpu");
  if (typeof gpu !== "object" || gpu === null) return null;
  const requestAdapter: unknown = Reflect.get(gpu, "requestAdapter");
  if (typeof requestAdapter !== "function") return null;
  return (): unknown => Reflect.apply(requestAdapter, gpu, []);
}

function isAdapterAnswer(adapter: unknown): boolean {
  return adapter !== null && adapter !== undefined && adapter !== false;
}

async function withTimeout(
  work: () => Promise<unknown>,
  ms: number,
  fallback: unknown,
): Promise<unknown> {
  const timer: { cancel?: () => void } = {};
  const timeout = new Promise<unknown>((resolve) => {
    timer.cancel = after(ms, () => resolve(fallback));
  });
  try {
    return await Promise.race([work(), timeout]);
  } finally {
    if (timer.cancel !== undefined) timer.cancel();
  }
}

export async function probeWebGpu(
  nav: unknown = typeof navigator === "undefined" ? undefined : navigator,
  timeoutMs: number = WEBGPU_PROBE_TIMEOUT_MS,
): Promise<boolean> {
  const request = webGpuAdapterRequest(nav);
  if (request === null) return false;
  try {
    const adapter: unknown = await withTimeout(
      () => Promise.resolve(request()),
      timeoutMs,
      false,
    );
    return isAdapterAnswer(adapter);
  } catch {
    return false;
  }
}

export interface ProbeCanvas {
  getContext(type: string): unknown;
}

function createProbeCanvas(): ProbeCanvas {
  return document.createElement("canvas");
}

function probeContext(
  type: "webgl2" | "webgl",
  createCanvas: () => ProbeCanvas,
): boolean {
  try {
    const canvas = createCanvas();
    const gl: unknown = canvas.getContext(type);
    if (gl === null || gl === undefined) return false;
    releaseWebglContext(canvas);
    return true;
  } catch {
    return false;
  }
}

export function probeWebGl(
  createCanvas: () => ProbeCanvas = createProbeCanvas,
): WebGlCaps {
  const webgl2 = probeContext("webgl2", createCanvas);
  const webgl1 = webgl2 || probeContext("webgl", createCanvas);
  return { webgl1, webgl2 };
}

const GRID_MOTION_WORDS: readonly string[] = [
  "Motion",
  "Type",
  "Color",
  "Light",
  "Grid",
  "Depth",
  "Form",
  "Rhythm",
  "Space",
  "Texture",
  "Contrast",
  "Balance",
  "Flow",
  "Scale",
  "Detail",
  "Craft",
];

export const GRID_MOTION_WORDS_PRESET: Readonly<Record<string, number>> = {
  aspectRatio: 2.2,
  rows: 6,
  gap: 12,
  radius: 999,
  angle: -8,
  dim: 0.25,
};

export const DOT_FIELD_IDLE_PROPS: Readonly<Record<string, unknown>> = {
  waveAmplitude: 6,
  sparkle: true,
};

export const DOT_GRID_IDLE_PROPS: Readonly<Record<string, unknown>> = {
  baseColor: "#6B5E8C",
};

export const LIGHT_TUNNEL_VISIBLE_PROPS: Readonly<Record<string, unknown>> = {
  tunnelOpacity: 0.5,
  speed: 0.3,
};

const EXTRA_PROPS: Partial<
  Record<ReactBitsBackgroundId, () => Promise<Record<string, unknown>>>
> = {
  "dot-field": async () => ({ ...DOT_FIELD_IDLE_PROPS }),
  "dot-grid": async () => ({ ...DOT_GRID_IDLE_PROPS }),
  "grid-distortion": async () => ({
    imageSrc: (
      await import("@reactbits/assets/demo/night-landscape.webp")
    ).default,
  }),
  "grid-motion": async () => ({
    ...GRID_MOTION_WORDS_PRESET,
    items: [...GRID_MOTION_WORDS],
  }),
  "light-tunnel": async () => ({ ...LIGHT_TUNNEL_VISIBLE_PROPS }),
};

export const PAUSABLE_BACKGROUND_NAMES: ReadonlySet<string> = new Set([
  "AeroShards",
  "CRTWarp",
  "GhostFibers",
  "MicroSlats",
  "PatternWaves",
  "PrismaticBurst",
  "ShapeWaves",
]);

export const TEARDOWN_ON_PAUSE_NAMES: ReadonlySet<string> = new Set([
  "Ferrofluid",
  "GradientBlinds",
  "Lightfall",
]);

export const TRANSPARENT_BACKGROUND_NAMES: ReadonlySet<string> = new Set([
  "GhostFibers",
]);

export type AnimateFailure = "create" | "lost";

export interface BackdropRuntimeProps {
  paused?: boolean;
  transparent?: boolean;
  still?: boolean;
  onStillUnavailable?: () => void;
  onAnimateUnavailable?: (reason: AnimateFailure) => void;
}

export function backdropElementProps(
  name: string,
  base: Record<string, unknown>,
  runtime: BackdropRuntimeProps,
): Record<string, unknown> {
  const props: Record<string, unknown> = { ...base };
  if (PAUSABLE_BACKGROUND_NAMES.has(name) && runtime.paused !== undefined) {
    props["paused"] = runtime.paused;
  }
  if (TRANSPARENT_BACKGROUND_NAMES.has(name) && runtime.transparent !== undefined) {
    props["transparent"] = runtime.transparent;
    if (runtime.still !== undefined) props["still"] = runtime.still;
    if (runtime.onStillUnavailable !== undefined) {
      props["onStillUnavailable"] = runtime.onStillUnavailable;
    }
    if (runtime.onAnimateUnavailable !== undefined) {
      props["onAnimateUnavailable"] = runtime.onAnimateUnavailable;
    }
  }
  return props;
}

export async function loadReactBitsBackground(
  id: ReactBitsBackgroundId,
): Promise<{ default: ComponentType<BackdropRuntimeProps> }> {
  const loader = REACT_BITS_LOADERS[id];
  const [mod, demo, extra] = await Promise.all([
    loader.load(),
    import("@reactbits/backgrounds/demo-props.json"),
    EXTRA_PROPS[id]?.() ?? Promise.resolve({}),
  ]);
  const props: Record<string, unknown> = {
    ...demo.default.props[loader.name],
    ...extra,
  };
  const Component = resolveReactBitsComponent(mod, loader.name);
  return {
    default: (runtime) =>
      createElement(Component, backdropElementProps(loader.name, props, runtime)),
  };
}
