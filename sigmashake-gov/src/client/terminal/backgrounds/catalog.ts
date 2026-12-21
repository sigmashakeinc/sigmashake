export interface BackgroundCatalogEntry {
  id: ReactBitsBackgroundId;
  label: string;
}

const REACT_BITS_ENTRIES = [
  { id: "acid-squares", label: "Acid Squares" },
  { id: "aero-shards", label: "Aero Shards" },
  { id: "aurora", label: "Aurora" },
  { id: "balatro", label: "Balatro" },
  { id: "ballpit", label: "Ballpit" },
  { id: "beams", label: "Beams" },
  { id: "color-bends", label: "Color Bends" },
  { id: "crt-warp", label: "CRT Warp" },
  { id: "dark-veil", label: "Dark Veil" },
  { id: "dither", label: "Dither" },
  { id: "dot-field", label: "Dot Field" },
  { id: "dot-grid", label: "Dot Grid" },
  { id: "evil-eye", label: "Evil Eye" },
  { id: "faulty-terminal", label: "Faulty Terminal" },
  { id: "ferrofluid", label: "Ferrofluid" },
  { id: "floating-lines", label: "Floating Lines" },
  { id: "galaxy", label: "Galaxy" },
  { id: "ghost-fibers", label: "Ghost Fibers" },
  { id: "gradient-blinds", label: "Gradient Blinds" },
  { id: "gradient-waves", label: "Gradient Waves" },
  { id: "grainient", label: "Grainient" },
  { id: "grid-distortion", label: "Grid Distortion" },
  { id: "grid-motion", label: "Grid Motion" },
  { id: "grid-scan", label: "Grid Scan" },
  { id: "hyperspeed", label: "Hyperspeed" },
  { id: "iridescence", label: "Iridescence" },
  { id: "letter-glitch", label: "Letter Glitch" },
  { id: "light-pillar", label: "Light Pillar" },
  { id: "light-rays", label: "Light Rays" },
  { id: "light-tunnel", label: "Light Tunnel" },
  { id: "lightfall", label: "Lightfall" },
  { id: "lightning", label: "Lightning" },
  { id: "line-waves", label: "Line Waves" },
  { id: "liquid-chrome", label: "Liquid Chrome" },
  { id: "liquid-ether", label: "Liquid Ether" },
  { id: "micro-slats", label: "Micro Slats" },
  { id: "molten-metal", label: "Molten Metal" },
  { id: "orb", label: "Orb" },
  { id: "particles", label: "Particles" },
  { id: "pattern-waves", label: "Pattern Waves" },
  { id: "pixel-blast", label: "Pixel Blast" },
  { id: "pixel-snow", label: "Pixel Snow" },
  { id: "plasma", label: "Plasma" },
  { id: "plasma-wave", label: "Plasma Wave" },
  { id: "prism", label: "Prism" },
  { id: "prismatic-burst", label: "Prismatic Burst" },
  { id: "radar", label: "Radar" },
  { id: "ripple-grid", label: "Ripple Grid" },
  { id: "scanner", label: "Scanner" },
  { id: "shape-grid", label: "Shape Grid" },
  { id: "shape-waves", label: "Shape Waves" },
  { id: "side-rays", label: "Side Rays" },
  { id: "silk", label: "Silk" },
  { id: "sliced-waves", label: "Sliced Waves" },
  { id: "soft-aurora", label: "Soft Aurora" },
  { id: "threads", label: "Threads" },
  { id: "topography", label: "Topography" },
  { id: "waves", label: "Waves" },
  { id: "web-threads", label: "Web Threads" },
] as const;

export type ReactBitsBackgroundId = (typeof REACT_BITS_ENTRIES)[number]["id"];

export const BACKGROUND_CATALOG: readonly BackgroundCatalogEntry[] =
  REACT_BITS_ENTRIES;

export const REACT_BITS_CREDIT =
  "Backgrounds: React Bits by David Haz (MIT + Commons Clause), https://github.com/DavidHDev/react-bits";
