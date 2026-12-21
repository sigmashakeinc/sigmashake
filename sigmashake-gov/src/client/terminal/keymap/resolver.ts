import type {
  KeyBinding,
  KeymapMode,
  LayerManipulator,
  MuxAction,
  TerminalConfig,
  ModmapEntry,
  KeyCondition,
} from "./types";
import {
  parseChord,
  type NormChord,
} from "./chords";
import { physicalToLogical } from "./layouts";
import { resolveHomeRow } from "./homerow";
import { MUX_ACTION_SET } from "./capture";

export interface ResolverState {
  mode: KeymapMode;
  pendingSequence: string[];
  countPrefix: number | null;
  inPrefix: boolean;
  variables: Record<string, boolean | string | number>;
  lastKeyAt: number;
}

export function makeInitialResolverState(): ResolverState {
  return {
    mode: "insert",
    pendingSequence: [],
    countPrefix: null,
    inPrefix: false,
    variables: {},
    lastKeyAt: 0,
  };
}

export type ResolveResult =
  | { kind: "action";      action: MuxAction; count?: number; index?: number }
  | { kind: "passthrough"; chord: string }
  | { kind: "pending" }
  | { kind: "none" };

const PENDING_TIMEOUT_MS = 1000;

function evalCondition(
  cond: KeyCondition,
  state: ResolverState,
): boolean {
  if (cond.type === "mode") {
    return state.mode === cond.value;
  }
  if (cond.type === "variable") {
    return state.variables[cond.name] === cond.value;
  }
  return false;
}

function evalConditions(
  conditions: KeyCondition[] | undefined,
  state: ResolverState,
): boolean {
  if (!conditions || conditions.length === 0) return true;
  return conditions.every((c) => evalCondition(c, state));
}

function applyModmap(code: string, modmap: ModmapEntry[]): string {
  for (const entry of modmap) {
    if (entry.from === code) return entry.to;
  }
  return code;
}

function patchEventCode(evt: KeyboardEvent, newCode: string): KeyboardEvent {
  return {
    ...evt,
    code: newCode,
    key: evt.key,
  } as KeyboardEvent;
}

function eventToChordStr(evt: KeyboardEvent, config: TerminalConfig): string {
  const logical = physicalToLogical(evt.code, evt.key, config.layout);
  const parts: string[] = [];
  if (evt.ctrlKey)  parts.push("C");
  if (evt.altKey)   parts.push("M");
  const isLetter = logical.length === 1 && /[a-zA-Z]/.test(logical);
  const hasOtherMod = evt.ctrlKey || evt.altKey || evt.metaKey;
  if (evt.shiftKey && (!isLetter || hasOtherMod)) parts.push("S");
  if (evt.metaKey)  parts.push("D");
  const namedKey = logicalToNamedKey(logical, evt.key);
  parts.push(namedKey);
  return parts.join("-");
}

function logicalToNamedKey(logical: string, rawKey: string): string {
  const map: Record<string, string> = {
    "enter":     "<Enter>",
    "tab":       "<Tab>",
    "escape":    "<Esc>",
    "backspace": "<BS>",
    "delete":    "<Del>",
    "arrowup":   "<Up>",
    "arrowdown": "<Down>",
    "arrowleft": "<Left>",
    "arrowright":"<Right>",
    "home":      "<Home>",
    "end":       "<End>",
    "pageup":    "<PgUp>",
    "pagedown":  "<PgDn>",
    "insert":    "<Ins>",
    " ":         "<Space>",
  };
  const k = rawKey.toLowerCase();
  if (map[k]) return map[k];
  if (/^f\d+$/.test(k)) return `<${rawKey.toUpperCase()}>`;
  return logical;
}

type RuleVars = Record<string, boolean | string | number>;


function manipulatorMatches(
  manip: LayerManipulator,
  chordStr: string,
  config: TerminalConfig,
  state: ResolverState,
): boolean {
  if (!evalConditions(manip.conditions, state)) return false;
  const fromChord = parseChordForMatching(manip.from, undefined);
  if (!fromChord) return false;
  return normChordStr(fromChord) === normChordStrFromStr(chordStr, config);
}

function applyRules(
  chordStr: string,
  config: TerminalConfig,
  state: ResolverState,
): { matched: true; result: ResolveResult; newVars: RuleVars } | { matched: false } {
  for (const rule of config.rules) {
    const manip = rule.manipulators.find((m) => manipulatorMatches(m, chordStr, config, state));
    if (manip === undefined) continue;
    const newVars: RuleVars = manip.set ?? {};

    const action = toAsAction(manip.to);
    if (action) {
      return { matched: true, result: { kind: "action", action }, newVars };
    }
    return { matched: true, result: { kind: "passthrough", chord: manip.to as string }, newVars };
  }
  return { matched: false };
}

function parseChordForMatching(raw: string, leader: string | undefined): NormChord | null {
  return parseChord(raw, leader);
}

function normChordStr(c: NormChord): string {
  return `${c.ctrl?1:0}${c.alt?1:0}${c.shift?1:0}${c.meta?1:0}:${c.key}`;
}

function normChordStrFromStr(chordStr: string, _config: TerminalConfig): string {
  const c = parseChord(chordStr, undefined);
  if (!c) return "";
  return normChordStr(c);
}

function toAsAction(s: string | MuxAction): MuxAction | null {
  return MUX_ACTION_SET.has(s) ? (s as MuxAction) : null;
}


function isPrefixChord(prefix: string, chordStr: string): boolean {
  const prefixChord = parseChord(prefix, undefined);
  const thisChord = parseChord(chordStr, undefined);
  return !!prefixChord && !!thisChord && normChordStr(prefixChord) === normChordStr(thisChord);
}

function normSequence(seq: readonly string[], leader: string | undefined): string[] {
  return seq.map((s) => {
    const c = parseChord(s, leader);
    return c ? normChordStr(c) : s;
  });
}

function scanBindings(
  bindings: readonly KeyBinding[],
  pending: readonly string[],
  leader: string | undefined,
): { exactMatch: KeyBinding | undefined; hasPrefix: boolean } {
  let exactMatch: KeyBinding | undefined;
  let hasPrefix = false;
  const pendingNorm = normSequence(pending, leader);

  for (const binding of bindings) {
    const bindingNorm = normSequence(binding.sequence, leader);

    if (bindingNorm.length === pendingNorm.length) {
      if (bindingNorm.every((b, i) => b === pendingNorm[i])) {
        exactMatch = binding;
      }
    } else if (
      bindingNorm.length > pendingNorm.length &&
      pendingNorm.every((p, i) => p === bindingNorm[i])
    ) {
      hasPrefix = true;
    }
  }
  return { exactMatch, hasPrefix };
}

function exactMatchResult(exactMatch: KeyBinding, state: ResolverState): ResolveResult {
  const action = toAsAction(exactMatch.action);
  if (!action) return { kind: "passthrough", chord: exactMatch.action as string };
  const base: ResolveResult = state.countPrefix != null
    ? { kind: "action", action, count: state.countPrefix }
    : { kind: "action", action };
  return exactMatch.index !== undefined
    ? { ...base, index: exactMatch.index }
    : base;
}

function matchKeymaps(
  chordStr: string,
  config: TerminalConfig,
  state: ResolverState,
): ResolveResult {
  const effectiveMode: KeymapMode = state.inPrefix ? "prefix" : state.mode;

  const modeKeymap = config.keymaps.find((km) => km.mode === effectiveMode);
  if (!modeKeymap) return { kind: "none" };

  if (!state.inPrefix && modeKeymap.prefix && isPrefixChord(modeKeymap.prefix, chordStr)) {
    return { kind: "action", action: "command-palette" };
  }

  const pending = [...state.pendingSequence, chordStr];

  const { exactMatch, hasPrefix } = scanBindings(modeKeymap.bindings, pending, modeKeymap.leader);

  if (exactMatch) return exactMatchResult(exactMatch, state);
  return hasPrefix ? { kind: "pending" } : { kind: "none" };
}

const MODIFIER_ONLY_KEYS = new Set(["Control", "Alt", "Shift", "Meta", "CapsLock", "NumLock", "ScrollLock"]);

function countPrefixResult(evt: KeyboardEvent, state: ResolverState): ResolveResult | null {
  if (state.mode !== "normal" || state.inPrefix) return null;
  const digit = evt.key;
  if (/^[1-9]$/.test(digit) && !evt.ctrlKey && !evt.altKey) {
    state.countPrefix = (state.countPrefix ?? 0) * 10 + parseInt(digit, 10);
    return { kind: "pending" };
  }
  if (digit === "0" && state.countPrefix !== null) {
    state.countPrefix = state.countPrefix * 10;
    return { kind: "pending" };
  }
  return null;
}

function enterPrefixMode(chordStr: string, config: TerminalConfig, state: ResolverState): boolean {
  if (state.inPrefix) return false;
  const insertKM = config.keymaps.find((km) => km.mode === "insert");
  if (!insertKM?.prefix || !isPrefixChord(insertKM.prefix, chordStr)) return false;
  state.inPrefix = true;
  state.pendingSequence = [];
  return true;
}

function homeRowResult(
  evt: KeyboardEvent,
  config: TerminalConfig,
  state: ResolverState,
): ResolveResult | null {
  if (config.homeRowLayer !== true) return null;
  const hrChord = resolveHomeRow(evt);
  if (hrChord === null) return null;
  state.pendingSequence = [];
  state.countPrefix = null;
  state.inPrefix = false;
  return { kind: "passthrough", chord: hrChord };
}

function expirePending(state: ResolverState, now: number): void {
  if (state.pendingSequence.length > 0 && now - state.lastKeyAt > PENDING_TIMEOUT_MS) {
    state.pendingSequence = [];
    state.countPrefix = null;
  }
  state.lastKeyAt = now;
}

function settleMatch(result: ResolveResult, chordStr: string, state: ResolverState): ResolveResult {
  if (result.kind === "pending") {
    state.pendingSequence = [...state.pendingSequence, chordStr];
    return result;
  }

  if (result.kind === "action" || result.kind === "passthrough") {
    state.pendingSequence = [];
    state.countPrefix = null;
    state.inPrefix = false;
    return result;
  }

  if (state.pendingSequence.length > 0) {
    state.pendingSequence = [];
    state.inPrefix = false;
  }

  return { kind: "none" };
}

export function resolve(
  evt: KeyboardEvent,
  config: TerminalConfig,
  state: ResolverState,
): ResolveResult {
  if (MODIFIER_ONLY_KEYS.has(evt.key)) return { kind: "none" };

  expirePending(state, Date.now());

  const homeRow = homeRowResult(evt, config, state);
  if (homeRow !== null) return homeRow;

  const remappedCode = applyModmap(evt.code, config.modmap);
  const patchedEvt = remappedCode !== evt.code
    ? patchEventCode(evt, remappedCode)
    : evt;

  const chordStr = eventToChordStr(patchedEvt, config);

  const ruleResult = applyRules(chordStr, config, state);
  if (ruleResult.matched) {
    Object.assign(state.variables, ruleResult.newVars);
    state.pendingSequence = [];
    state.countPrefix = null;
    state.inPrefix = false;
    return ruleResult.result;
  }

  const counted = countPrefixResult(evt, state);
  if (counted !== null) return counted;

  if (enterPrefixMode(chordStr, config, state)) return { kind: "pending" };

  return settleMatch(matchKeymaps(chordStr, config, state), chordStr, state);
}

export function setMode(state: ResolverState, mode: KeymapMode): void {
  state.mode = mode;
  state.pendingSequence = [];
  state.countPrefix = null;
  state.inPrefix = false;
}
