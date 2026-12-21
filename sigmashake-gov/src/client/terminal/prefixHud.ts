import type { TerminalConfig } from "./keymap/types";

export type HudPhase = "idle" | "armed" | "firing";

export interface HudState {
  armed: boolean;
  chips: string[];
  phase: HudPhase;
  suppressTimeout: boolean;
}

export const IDLE_HUD: HudState = { armed: false, chips: [], phase: "idle", suppressTimeout: false };

export function getLeaderChord(config: TerminalConfig): string | null {
  const insertKm = config.keymaps.find((km) => km.mode === "insert");
  return insertKm?.prefix ?? null;
}

const NAMED_KEY_LABELS = new Map<string, string>([
  ["<Space>",  "Space"],
  ["<Enter>",  "Enter"],
  ["<Tab>",    "Tab"],
  ["<Esc>",    "Esc"],
  ["<BS>",     "BS"],
  ["<Del>",    "Del"],
  ["<Up>",     "Up"],
  ["<Down>",   "Down"],
  ["<Left>",   "Left"],
  ["<Right>",  "Right"],
  ["<Home>",   "Home"],
  ["<End>",    "End"],
  ["<PgUp>",   "PgUp"],
  ["<PgDn>",   "PgDn"],
  ["<F1>",     "F1"],
  ["<F2>",     "F2"],
  ["<F3>",     "F3"],
  ["<F4>",     "F4"],
  ["<F5>",     "F5"],
  ["<F6>",     "F6"],
  ["<F7>",     "F7"],
  ["<F8>",     "F8"],
  ["<F9>",     "F9"],
  ["<F10>",    "F10"],
  ["<F11>",    "F11"],
  ["<F12>",    "F12"],
]);

const MODIFIER_LABELS = new Map<string, string>([
  ["C", "Ctrl"],
  ["M", "Alt"],
  ["S", "Shift"],
  ["D", "Meta"],
]);

function splitModifiers(chord: string): { modifiers: string[]; rest: string } {
  const modifiers: string[] = [];
  let rest = chord;
  while (rest.length >= 2 && rest[1] === "-") {
    const mod = rest[0] ?? "";
    const label = MODIFIER_LABELS.get(mod);
    if (label === undefined) break;
    modifiers.push(label);
    rest = rest.slice(2);
  }
  return { modifiers, rest };
}

function keyLabelOf(rest: string): string {
  const namedLabel = NAMED_KEY_LABELS.get(rest);
  if (namedLabel !== undefined) return namedLabel;
  if (rest.startsWith("<") && rest.endsWith(">") && rest.length > 2) return rest.slice(1, -1);
  return rest;
}

export function prettyChord(chord: string): string {
  if (!chord) return chord;

  const { modifiers, rest } = splitModifiers(chord);

  const keyLabel = keyLabelOf(rest);

  return modifiers.length > 0
    ? [...modifiers, keyLabel].join("+")
    : keyLabel;
}

export function actionShortcut(cfg: TerminalConfig, action: string): string | null {
  const leader = getLeaderChord(cfg);
  if (leader === null) return null;

  const prefixKm = cfg.keymaps.find((km) => km.mode === "prefix");
  if (prefixKm === undefined) return null;

  const binding = prefixKm.bindings.find((b) => b.action === action);
  if (binding === undefined || binding.sequence.length === 0) return null;

  const seq0 = binding.sequence[0];
  if (seq0 === undefined) return null;
  const keyDisplay = prettyChord(seq0);
  return `${prettyChord(leader)} then ${keyDisplay}`;
}

export function actionSequences(cfg: TerminalConfig, action: string): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const km of cfg.keymaps) {
    for (const binding of km.bindings) {
      if (binding.action !== action) continue;
      if (binding.sequence.length === 0) continue;
      const keys = binding.sequence.map(prettyChord).join(" ");
      const display = km.prefix ? `${prettyChord(km.prefix)} then ${keys}` : keys;
      if (seen.has(display)) continue;
      seen.add(display);
      out.push(display);
    }
  }
  return out;
}

export interface HudInput {
  inPrefix: boolean;
  pendingSequence: string[];
  firedKeyDisplay?: string | null;
  leaderDisplay: string | null;
}

export function nextHudState(
  _prev: HudState,
  input: HudInput,
): HudState {
  const { inPrefix, pendingSequence, firedKeyDisplay, leaderDisplay } = input;
  const leader = leaderDisplay ?? "?";

  if (firedKeyDisplay != null && firedKeyDisplay !== "") {
    return {
      armed: false,
      chips: [leader, firedKeyDisplay],
      phase: "firing",
      suppressTimeout: false,
    };
  }

  if (inPrefix) {
    const seqChips = pendingSequence.map((c) => prettyChord(c));
    return {
      armed: true,
      chips: [leader, ...seqChips],
      phase: "armed",
      suppressTimeout: true,
    };
  }

  if (pendingSequence.length > 0) {
    const seqChips = pendingSequence.map((c) => prettyChord(c));
    return {
      armed: true,
      chips: [leader, ...seqChips],
      phase: "armed",
      suppressTimeout: true,
    };
  }

  return IDLE_HUD;
}
