import type { MuxAction } from "./types";
import type { LayoutName } from "./layouts";
import { physicalToLogical } from "./layouts";
import { parseChord, type NormChord } from "./chords";

export function chordFromEvent(evt: KeyboardEvent, layout: LayoutName): string {
  const logical = physicalToLogical(evt.code, evt.key, layout);

  const parts: string[] = [];
  if (evt.ctrlKey)  parts.push("C");
  if (evt.altKey)   parts.push("M");

  const isLetter = logical.length === 1 && /[a-zA-Z]/.test(logical);
  const hasOtherMod = evt.ctrlKey || evt.altKey || evt.metaKey;
  if (evt.shiftKey && (!isLetter || hasOtherMod)) parts.push("S");

  if (evt.metaKey) parts.push("D");

  parts.push(logicalToNamedKey(logical, evt.key));
  return parts.join("-");
}

function logicalToNamedKey(logical: string, rawKey: string): string {
  const map: Record<string, string> = {
    "enter":      "<Enter>",
    "tab":        "<Tab>",
    "escape":     "<Esc>",
    "backspace":  "<BS>",
    "delete":     "<Del>",
    "arrowup":    "<Up>",
    "arrowdown":  "<Down>",
    "arrowleft":  "<Left>",
    "arrowright": "<Right>",
    "home":       "<Home>",
    "end":        "<End>",
    "pageup":     "<PgUp>",
    "pagedown":   "<PgDn>",
    "insert":     "<Ins>",
    " ":          "<Space>",
  };
  const k = rawKey.toLowerCase();
  if (map[k]) return map[k];
  if (/^f\d+$/.test(k)) return `<${rawKey.toUpperCase()}>`;
  return logical;
}

export function isBareInsertDangerous(chord: string): boolean {
  const hasModifier = /^[CMSD]-/.test(chord);
  if (hasModifier) return false;
  const dangerousNamed = new Set(["<Enter>", "<Tab>", "<BS>", "<Esc>"]);
  if (dangerousNamed.has(chord)) return true;
  if (chord.length === 1) return true;
  return false;
}

const CTRL_DANGER_KEYS = new Set(["w", "t", "n", "q"]);
const TAB_SWITCH_DIGITS = new Set(["1", "2", "3", "4", "5", "6", "7", "8", "9", "0"]);

function isCtrlReserved(p: NormChord): boolean {
  if (!p.ctrl || p.alt || p.meta) return false;
  if (p.key === "tab") return true;
  if (CTRL_DANGER_KEYS.has(p.key)) return true;
  return !p.shift && TAB_SWITCH_DIGITS.has(p.key);
}

function isMetaReserved(p: NormChord): boolean {
  return p.meta && !p.ctrl && !p.alt && CTRL_DANGER_KEYS.has(p.key);
}

export function isBrowserReservedChord(chord: string): boolean {
  const parsed = parseChord(chord);
  if (parsed === null) return false;
  return isCtrlReserved(parsed) || isMetaReserved(parsed);
}

const MUX_ACTION_LABEL_MAP: Record<MuxAction, string> = {
  "new-window":      "New window / tab",
  "close-window":    "Close window / tab",
  "next-window":     "Next window",
  "prev-window":     "Previous window",
  "rename-window":   "Rename window",
  "split-h":         "Split pane (vertical)",
  "split-v":         "Split pane (horizontal)",
  "pane-left":       "Focus pane left",
  "pane-right":      "Focus pane right",
  "pane-up":         "Focus pane above",
  "pane-down":       "Focus pane below",
  "zoom-pane":       "Toggle pane zoom",
  "cycle-pane-view": "Cycle pane view (Terminal, Chat, Browser)",
  "close-pane":      "Close pane",
  "swap-pane":       "Swap pane",
  "copy-mode":       "Enter copy mode",
  "copy-selection":  "Copy selection",
  "select-all":      "Select all",
  "cancel":          "Cancel / exit mode",
  "session-list":    "List sessions",
  "choose-tree":     "Choose tree",
  "find-window":     "Find window",
  "detach":          "Detach session",
  "run-checks":      "Run workspace checks",
  "search":          "Search scrollback",
  "clear":           "Clear screen",
  "command-palette": "Command palette",
  "resize-left":     "Resize pane left",
  "resize-right":    "Resize pane right",
  "resize-up":       "Resize pane up",
  "resize-down":     "Resize pane down",
  "last-window":     "Last window",
  "redraw":          "Redraw / force resize",
  "show-help":       "Show keybinding cheat sheet",
  "grid":            "Show session grid",
  "new-claude":      "New Claude Code session",
  "select-window":   "Select window N",
  "next-waiting":    "Jump to the next session that needs input",
};

export const MUX_ACTION_LABELS: { value: MuxAction; label: string }[] = (
  Object.keys(MUX_ACTION_LABEL_MAP) as MuxAction[]
).map((value) => ({ value, label: MUX_ACTION_LABEL_MAP[value] }));

export const MUX_ACTION_SET = new Set<string>(MUX_ACTION_LABELS.map((a) => a.value));
