import type { ITheme } from "@xterm/xterm";

export const THEME_GHOSTTY: ITheme = {
  background: "#181818",
  foreground: "#f8f8f2",
  cursor: "#f8f8f2",
  cursorAccent: "#181818",
  selectionBackground: "#44475a",
  selectionForeground: "#f8f8f2",
  selectionInactiveBackground: "#2a2a2a",

  black: "#181818",
  red: "#fa023c",
  green: "#a7ed1a",
  yellow: "#e6db74",
  blue: "#66d9ef",
  magenta: "#ae81ff",
  cyan: "#66d9ef",
  white: "#f8f8f2",

  brightBlack: "#6272a4",
  brightRed: "#ff5555",
  brightGreen: "#b6f729",
  brightYellow: "#f1fa8c",
  brightBlue: "#8be9fd",
  brightMagenta: "#bd93f9",
  brightCyan: "#8be9fd",
  brightWhite: "#ffffff",
};

export const THEME_DARK: ITheme = {
  background: "#1a1b1e",
  foreground: "#c5c8c6",
  cursor: "#c5c8c6",
  cursorAccent: "#1a1b1e",
  selectionBackground: "#3a3d4a",
  selectionForeground: "#e8e9ed",
  selectionInactiveBackground: "#2c2e38",

  black: "#1a1b1e",
  red: "#cc6666",
  green: "#8abe8a",
  yellow: "#f0c674",
  blue: "#81a2be",
  magenta: "#b294bb",
  cyan: "#8abeb7",
  white: "#c5c8c6",

  brightBlack: "#858894",
  brightRed: "#d96c6c",
  brightGreen: "#9ecd94",
  brightYellow: "#f5d27a",
  brightBlue: "#96b8d0",
  brightMagenta: "#c4a0ce",
  brightCyan: "#96cac2",
  brightWhite: "#e8e9ed",
};

export const THEME_LIGHT: ITheme = {
  background: "#f5f5f7",
  foreground: "#1d1d1f",
  cursor: "#1d1d1f",
  cursorAccent: "#f5f5f7",
  selectionBackground: "#b3d4f5",
  selectionForeground: "#1d1d1f",
  selectionInactiveBackground: "#d0dff0",

  black: "#2c2c2e",
  red: "#c9373c",
  green: "#1a6c28",
  yellow: "#8a6200",
  blue: "#0251c6",
  magenta: "#7b3b94",
  cyan: "#0c6f6f",
  white: "#636366",

  brightBlack: "#595959",
  brightRed: "#cc3238",
  brightGreen: "#247a33",
  brightYellow: "#8f6500",
  brightBlue: "#1560d8",
  brightMagenta: "#8e45a8",
  brightCyan: "#0c7272",
  brightWhite: "#1d1d1f",
};

export const THEME_HIGH_CONTRAST: ITheme = {
  background: "#000000",
  foreground: "#ffffff",
  cursor: "#ffff00",
  cursorAccent: "#000000",
  selectionBackground: "#ffffff",
  selectionForeground: "#000000",
  selectionInactiveBackground: "#555555",

  black: "#000000",
  red: "#ff6b6b",
  green: "#69ff47",
  yellow: "#ffe66d",
  blue: "#4da6ff",
  magenta: "#ee66ff",
  cyan: "#18ffff",
  white: "#ffffff",

  brightBlack: "#9e9e9e",
  brightRed: "#ff9999",
  brightGreen: "#98ff76",
  brightYellow: "#fff59d",
  brightBlue: "#80c8ff",
  brightMagenta: "#ea80fc",
  brightCyan: "#80ffff",
  brightWhite: "#ffffff",
};

export type TerminalThemeName = "ghostty" | "dark" | "light" | "high-contrast";

export const THEMES: Record<TerminalThemeName, ITheme> = {
  ghostty: THEME_GHOSTTY,
  dark: THEME_DARK,
  light: THEME_LIGHT,
  "high-contrast": THEME_HIGH_CONTRAST,
};

export type ConsolePresetName =
  | "dark"
  | "ash"
  | "onyx"
  | "light"
  | "light-dark-sidebar"
  | "contrast";

type AnsiHues = Pick<
  ITheme,
  | "red" | "green" | "yellow" | "blue" | "magenta" | "cyan" | "white"
  | "brightBlack" | "brightRed" | "brightGreen" | "brightYellow"
  | "brightBlue" | "brightMagenta" | "brightCyan" | "brightWhite"
>;

interface PresetRoles {
  bgMain: string;
  textNormal: string;
  bgSelected: string;
  inactiveSelection: string;
}

const HUES_DARK: AnsiHues = {
  red: "#cc6666",
  green: "#8abe8a",
  yellow: "#f0c674",
  blue: "#81a2be",
  magenta: "#b294bb",
  cyan: "#8abeb7",
  white: "#c5c8c6",
  brightBlack: "#858894",
  brightRed: "#d96c6c",
  brightGreen: "#9ecd94",
  brightYellow: "#f5d27a",
  brightBlue: "#96b8d0",
  brightMagenta: "#c4a0ce",
  brightCyan: "#96cac2",
  brightWhite: "#e8e9ed",
};

const HUES_DARK_LIFTED: AnsiHues = {
  ...HUES_DARK,
  red: "#e68585",
  brightBlack: "#a0a6b3",
  brightRed: "#f09595",
};

const HUES_LIGHT: AnsiHues = {
  red: "#c9373c",
  green: "#1a6c28",
  yellow: "#8a6200",
  blue: "#0251c6",
  magenta: "#7b3b94",
  cyan: "#0c6f6f",
  white: "#636366",
  brightBlack: "#595959",
  brightRed: "#cc3238",
  brightGreen: "#247a33",
  brightYellow: "#8f6500",
  brightBlue: "#1560d8",
  brightMagenta: "#8e45a8",
  brightCyan: "#0c7272",
  brightWhite: "#1d1d1f",
};

const HUES_HIGH_CONTRAST: AnsiHues = {
  red: "#ff6b6b",
  green: "#69ff47",
  yellow: "#ffe66d",
  blue: "#4da6ff",
  magenta: "#ee66ff",
  cyan: "#18ffff",
  white: "#ffffff",
  brightBlack: "#9e9e9e",
  brightRed: "#ff9999",
  brightGreen: "#98ff76",
  brightYellow: "#fff59d",
  brightBlue: "#80c8ff",
  brightMagenta: "#ea80fc",
  brightCyan: "#80ffff",
  brightWhite: "#ffffff",
};

function presetTheme(roles: PresetRoles, hues: AnsiHues): ITheme {
  return {
    background: roles.bgMain,
    foreground: roles.textNormal,
    cursor: roles.textNormal,
    cursorAccent: roles.bgMain,
    selectionBackground: roles.bgSelected,
    selectionForeground: roles.textNormal,
    selectionInactiveBackground: roles.inactiveSelection,
    black: roles.bgMain,
    ...hues,
  };
}

export const PRESET_THEMES: Record<ConsolePresetName, ITheme> = {
  dark: presetTheme(
    { bgMain: "#12161c", textNormal: "#e6edf3", bgSelected: "#262c36", inactiveSelection: "#1f242c" },
    HUES_DARK,
  ),
  ash: presetTheme(
    { bgMain: "#2d333b", textNormal: "#e6edf3", bgSelected: "#3a414b", inactiveSelection: "#353c45" },
    HUES_DARK_LIFTED,
  ),
  onyx: presetTheme(
    { bgMain: "#010409", textNormal: "#e6edf3", bgSelected: "#1c2129", inactiveSelection: "#12161c" },
    HUES_DARK,
  ),
  light: presetTheme(
    { bgMain: "#ffffff", textNormal: "#1f2328", bgSelected: "#eef1f4", inactiveSelection: "#f6f8fa" },
    HUES_LIGHT,
  ),
  "light-dark-sidebar": presetTheme(
    { bgMain: "#ffffff", textNormal: "#1f2328", bgSelected: "#eef1f4", inactiveSelection: "#f6f8fa" },
    HUES_LIGHT,
  ),
  contrast: presetTheme(
    { bgMain: "#000000", textNormal: "#ffffff", bgSelected: "#333333", inactiveSelection: "#1a1a1a" },
    HUES_HIGH_CONTRAST,
  ),
};

export function themeForPreset(preset: string | null | undefined): ITheme {
  const table: Record<string, ITheme> = PRESET_THEMES;
  return (preset ? table[preset] : undefined) ?? PRESET_THEMES.dark;
}

export function resolveTheme(name: TerminalThemeName): ITheme {
  return THEMES[name];
}

export function resolveEffectiveTheme(
  theme: TerminalThemeName | "system",
  prefersDark: boolean,
): TerminalThemeName {
  if (theme === "system") {
    return prefersDark ? "dark" : "light";
  }
  return theme;
}

function hexChannels(stripped: string): [number, number, number] | null {
  if (stripped.length === 3) {
    const parts3 = stripped.split("");
    const rc = parts3[0] ?? "";
    const gc = parts3[1] ?? "";
    const bc = parts3[2] ?? "";
    return [parseInt(rc + rc, 16), parseInt(gc + gc, 16), parseInt(bc + bc, 16)];
  }
  if (stripped.length === 6) {
    return [
      parseInt(stripped.slice(0, 2), 16),
      parseInt(stripped.slice(2, 4), 16),
      parseInt(stripped.slice(4, 6), 16),
    ];
  }
  return null;
}

export function hexToRgba(hex: string, alpha: number): string {
  if (typeof hex !== "string") return String(hex);
  const stripped = hex.startsWith("#") ? hex.slice(1) : hex;
  const channels = hexChannels(stripped);
  if (channels === null) return hex;
  const [r, g, b] = channels;
  if (isNaN(r) || isNaN(g) || isNaN(b)) return hex;
  const a = Math.min(1, Math.max(0, alpha));
  return `rgba(${r}, ${g}, ${b}, ${a})`;
}

export function applyThemeOpacity(theme: ITheme, opacity: number): ITheme {
  if (!isFinite(opacity) || opacity >= 1) {
    return { ...theme };
  }
  return {
    ...theme,
    background: hexToRgba(theme.background ?? "", opacity),
  };
}

export function paneCellOpacity(opacity: number): number {
  return !isFinite(opacity) || opacity >= 1 ? 1 : 0;
}

export function applyPaneTheme(theme: ITheme | undefined, opacity: number): ITheme {
  return applyThemeOpacity(theme ?? {}, paneCellOpacity(opacity));
}

export function paneFillColor(theme: ITheme | undefined, opacity: number): string | undefined {
  const fill = applyThemeOpacity(theme ?? {}, opacity).background;
  return fill || undefined;
}

export const MIN_CONTRAST_RATIO_DEFAULT = 4.5;
export const MIN_CONTRAST_RATIO_HIGH = 7;

function sameHex(a: string | undefined, b: string | undefined): boolean {
  return a !== undefined && b !== undefined && a.toLowerCase() === b.toLowerCase();
}

export function isHighContrastTheme(theme: ITheme | undefined): boolean {
  if (!theme) return false;
  return (
    theme === THEME_HIGH_CONTRAST ||
    (sameHex(theme.background, THEME_HIGH_CONTRAST.background) &&
      sameHex(theme.foreground, THEME_HIGH_CONTRAST.foreground))
  );
}

export function minimumContrastForTheme(theme: ITheme | undefined): number {
  return isHighContrastTheme(theme) ? MIN_CONTRAST_RATIO_HIGH : MIN_CONTRAST_RATIO_DEFAULT;
}

export function themeForSpaTheme(
  theme: ITheme | undefined,
  spaTheme: string | null | undefined,
): ITheme | undefined {
  if (spaTheme !== "contrast") return theme;
  if (theme === THEME_DARK || theme === THEME_GHOSTTY) return THEME_HIGH_CONTRAST;
  return theme;
}

const ESC = 0x1b;
const CSI_INTRO = 0x5b;
const SGR_FINAL = 0x6d;
const SEMICOLON = 0x3b;
const COLON = 0x3a;
const SGR_ENCODER = new TextEncoder();
const SGR_DECODER = new TextDecoder();
const MAX_HELD_BYTES = 64;

export interface DimSgrRewriter {
  rewrite(chunk: Uint8Array): Uint8Array;
  flush(): Uint8Array;
  reset(): void;
}

function isSgrParamByte(b: number): boolean {
  return (b >= 0x30 && b <= 0x39) || b === 0x3b || b === 0x3a;
}

function isCsiParamOrIntermediate(b: number): boolean {
  return b >= 0x20 && b <= 0x3f;
}

interface ColourState {
  explicit: boolean;
  grey: boolean;
}

function isPlainSgr(input: Uint8Array, from: number, to: number): boolean {
  if (input[to] !== SGR_FINAL) return false;
  for (let q = from; q < to; q++) {
    if (!isSgrParamByte(input[q] ?? 0)) return false;
  }
  return true;
}

function joinParts(parts: Uint8Array[]): Uint8Array {
  let total = 0;
  for (const p of parts) total += p.length;
  const out = new Uint8Array(total);
  let at = 0;
  for (const p of parts) {
    out.set(p, at);
    at += p.length;
  }
  return out;
}

interface SgrToken {
  end: number;
  n: number;
  colonAt: number;
}
const TOKEN: SgrToken = { end: 0, n: 0, colonAt: -1 };

function readSgrToken(input: Uint8Array, pos: number, to: number): void {
  let end = pos;
  let n = 0;
  let colonAt = -1;
  while (end < to) {
    const b = input[end] ?? 0;
    if (b === SEMICOLON) break;
    if (b !== COLON) n = n * 10 + (b - 0x30);
    else if (colonAt < 0) colonAt = end;
    end++;
  }
  TOKEN.end = end;
  TOKEN.n = n;
  TOKEN.colonAt = colonAt;
}

function applyColonToken(input: Uint8Array, pos: number, colonAt: number, st: ColourState): void {
  if (colonAt !== pos + 2 || input[pos] !== 0x33 || input[pos + 1] !== 0x38) return;
  st.explicit = true;
  st.grey = false;
}

function applyColourCode(n: number, st: ColourState): void {
  if (n === 0 || n === 39) {
    st.explicit = false;
    st.grey = false;
  } else if ((n >= 30 && n <= 37) || (n >= 90 && n <= 97) || n === 38) {
    st.explicit = true;
    st.grey = false;
  }
}

function colourArgCount(input: Uint8Array, end: number, to: number): number {
  if (end >= to) return 0;
  const kindAt = end + 1;
  if (kindAt + 1 < to && input[kindAt + 1] !== SEMICOLON) return 0;
  const kind = input[kindAt];
  if (kind === 0x35) return 2;
  return kind === 0x32 ? 4 : 0;
}

function scanSgrRun(input: Uint8Array, from: number, to: number, st: ColourState): boolean {
  const explicit0 = st.explicit;
  const grey0 = st.grey;
  let skip = 0;
  let pos = from;
  for (;;) {
    readSgrToken(input, pos, to);
    const { end, n, colonAt } = TOKEN;
    if (skip > 0) {
      skip--;
    } else if (colonAt >= 0) {
      applyColonToken(input, pos, colonAt, st);
    } else if (n === 2 || n === 22) {
      st.explicit = explicit0;
      st.grey = grey0;
      return true;
    } else {
      applyColourCode(n, st);
      if (n === 38 || n === 48 || n === 58) skip = colourArgCount(input, end, to);
    }
    if (end >= to) return false;
    pos = end + 1;
  }
}

const SUBCOLOUR_LENGTH: Record<string, number> = { "5": 2, "2": 4 };

function resetColour(colour: ColourState): void {
  colour.explicit = false;
  colour.grey = false;
}

function rewriteColourToken(
  tokens: string[],
  k: number,
  tok: string,
  n: number,
  colour: ColourState,
  out: string[],
): number {
  if (n === 38) {
    colour.explicit = true;
    colour.grey = false;
  }
  out.push(tok);
  const kind = tokens[k + 1];
  const extra = kind === undefined ? 0 : (SUBCOLOUR_LENGTH[kind] ?? 0);
  for (let e = 1; e <= extra && k + e < tokens.length; e++) {
    out.push(tokens[k + e] ?? "");
  }
  return extra > 0 ? k + Math.min(extra, tokens.length - 1 - k) : k;
}

function rewriteDimToken(colour: ColourState, out: string[]): void {
  if (colour.explicit || colour.grey) return;
  out.push("90");
  colour.grey = true;
}

function rewriteNormalIntensity(tok: string, colour: ColourState, out: string[]): void {
  out.push(tok);
  if (colour.grey) {
    out.push("39");
    colour.grey = false;
  }
}

function isForegroundCode(n: number): boolean {
  return (n >= 30 && n <= 37) || (n >= 90 && n <= 97);
}

function keepToken(tok: string, n: number, colour: ColourState, out: string[]): void {
  if (n === 0 || n === 39) {
    resetColour(colour);
  } else if (isForegroundCode(n)) {
    colour.explicit = true;
    colour.grey = false;
  }
  out.push(tok);
}

function rewriteNumericToken(
  tokens: string[],
  k: number,
  tok: string,
  n: number,
  colour: ColourState,
  out: string[],
): number {
  if (n === 2) {
    rewriteDimToken(colour, out);
  } else if (n === 22) {
    rewriteNormalIntensity(tok, colour, out);
  } else if (n === 38 || n === 48 || n === 58) {
    return rewriteColourToken(tokens, k, tok, n, colour, out);
  } else {
    keepToken(tok, n, colour, out);
  }
  return k;
}

function rewriteToken(tokens: string[], k: number, colour: ColourState, out: string[]): number {
  const tok = tokens[k] ?? "";
  if (tok.includes(":")) {
    if (tok.split(":")[0] === "38") {
      colour.explicit = true;
      colour.grey = false;
    }
    out.push(tok);
    return k;
  }
  const n = tok === "" ? 0 : Number.parseInt(tok, 10);
  if (Number.isNaN(n)) {
    out.push(tok);
    return k;
  }
  return rewriteNumericToken(tokens, k, tok, n, colour, out);
}

function rewriteParams(text: string, colour: ColourState): string | null {
  const tokens = text.split(";");
  const out: string[] = [];
  for (let k = 0; k < tokens.length; k++) {
    k = rewriteToken(tokens, k, colour, out);
  }
  return out.length === 0 ? null : out.join(";");
}

const SCAN_DONE = 0;
const SCAN_HOLD = 1;
const SCAN_SKIP = 2;
const SCAN_SGR = 3;
const SCAN: { at: number; stop: number } = { at: 0, stop: 0 };

function scanCsi(input: Uint8Array, e: number, colour: ColourState): number {
  let j = e + 2;
  while (j < input.length && isCsiParamOrIntermediate(input[j] ?? 0)) j++;
  if (j >= input.length) {
    if (input.length - e <= MAX_HELD_BYTES) return SCAN_HOLD;
    SCAN.at = e + 2;
    return SCAN_SKIP;
  }
  if (!isPlainSgr(input, e + 2, j) || !scanSgrRun(input, e + 2, j, colour)) {
    SCAN.at = j + 1;
    return SCAN_SKIP;
  }
  SCAN.stop = j;
  return SCAN_SGR;
}

function scanNextSequence(input: Uint8Array, from: number, colour: ColourState): number {
  const e = input.indexOf(ESC, from);
  if (e === -1) return SCAN_DONE;
  SCAN.at = e;
  if (e + 1 >= input.length) return SCAN_HOLD;
  if (input[e + 1] !== CSI_INTRO) {
    SCAN.at = e + 1;
    return SCAN_SKIP;
  }
  return scanCsi(input, e, colour);
}

interface RewriterState {
  colour: ColourState;
  held: Uint8Array;
}

function pushRewrittenSgr(
  parts: Uint8Array[],
  input: Uint8Array,
  e: number,
  j: number,
  colour: ColourState,
): void {
  const text = SGR_DECODER.decode(input.subarray(e + 2, j));
  const next = rewriteParams(text, colour);
  if (next !== null) {
    parts.push(SGR_ENCODER.encode(`\x1b[${next}m`));
  }
}

function rewriteChunk(st: RewriterState, chunk: Uint8Array): Uint8Array {
  let input = chunk;
  if (st.held.length > 0) {
    input = joinParts([st.held, chunk]);
    st.held = new Uint8Array(0);
  }
  if (input.indexOf(ESC) === -1) return input;

  const parts: Uint8Array[] = [];
  let copyFrom = 0;
  let end = input.length;
  let i = 0;
  while (i < input.length) {
    const found = scanNextSequence(input, i, st.colour);
    if (found === SCAN_DONE) break;
    if (found === SCAN_HOLD) {
      st.held = input.slice(SCAN.at);
      end = SCAN.at;
      break;
    }
    if (found === SCAN_SKIP) {
      i = SCAN.at;
      continue;
    }
    const e = SCAN.at;
    const j = SCAN.stop;
    parts.push(input.subarray(copyFrom, e));
    pushRewrittenSgr(parts, input, e, j, st.colour);
    copyFrom = j + 1;
    i = j + 1;
  }
  if (parts.length === 0 && copyFrom === 0 && end === input.length) return input;
  parts.push(input.subarray(copyFrom, end));
  return joinParts(parts);
}

export function createDimSgrRewriter(): DimSgrRewriter {
  const st: RewriterState = {
    colour: { explicit: false, grey: false },
    held: new Uint8Array(0),
  };

  return {
    rewrite: (chunk) => rewriteChunk(st, chunk),
    flush(): Uint8Array {
      const out = st.held;
      st.held = new Uint8Array(0);
      return out;
    },
    reset(): void {
      resetColour(st.colour);
      st.held = new Uint8Array(0);
    },
  };
}
