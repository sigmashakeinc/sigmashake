export interface NormChord {
  ctrl: boolean;
  alt: boolean;
  shift: boolean;
  meta: boolean;
  key: string;
}

const NAMED_KEYS: Record<string, string> = {
  "<enter>": "enter",
  "<return>": "enter",
  "<cr>": "enter",
  "<space>": " ",
  "<tab>": "tab",
  "<esc>": "escape",
  "<escape>": "escape",
  "<bs>": "backspace",
  "<backspace>": "backspace",
  "<del>": "delete",
  "<delete>": "delete",
  "<up>": "arrowup",
  "<down>": "arrowdown",
  "<left>": "arrowleft",
  "<right>": "arrowright",
  "<home>": "home",
  "<end>": "end",
  "<pgup>": "pageup",
  "<pageup>": "pageup",
  "<pgdn>": "pagedown",
  "<pagedown>": "pagedown",
  "<ins>": "insert",
  "<insert>": "insert",
  "<f1>": "f1", "<f2>": "f2", "<f3>": "f3", "<f4>": "f4",
  "<f5>": "f5", "<f6>": "f6", "<f7>": "f7", "<f8>": "f8",
  "<f9>": "f9", "<f10>": "f10", "<f11>": "f11", "<f12>": "f12",
};

const MODIFIER_PREFIXES = new Map<string, "ctrl" | "alt" | "shift" | "meta">([
  ["c-", "ctrl"],
  ["m-", "alt"],
  ["a-", "alt"],
  ["s-", "shift"],
  ["d-", "meta"],
]);

function expandLeader(raw: string, leaderKey: string | undefined): string | null {
  if (!raw.toLowerCase().startsWith("<leader>")) return raw;
  if (!leaderKey) return null;
  return leaderKey + raw.slice("<leader>".length);
}

function stripModifiers(s: string): { flags: Record<"ctrl" | "alt" | "shift" | "meta", boolean>; rest: string } {
  const flags = { ctrl: false, alt: false, shift: false, meta: false };
  let rest = s;
  for (;;) {
    const mod = MODIFIER_PREFIXES.get(rest.slice(0, 2).toLowerCase());
    if (mod === undefined) break;
    flags[mod] = true;
    rest = rest.slice(2);
  }
  return { flags, rest };
}

export function parseChord(raw: string, leaderKey?: string): NormChord | null {
  const s = expandLeader(raw, leaderKey);
  if (s === null) return null;
  if (s.toLowerCase().startsWith("<prefix>")) {
    return null;
  }

  const { flags, rest } = stripModifiers(s);
  const { ctrl, alt, shift, meta } = flags;

  const named = NAMED_KEYS[rest.toLowerCase()];
  if (named !== undefined) {
    return { ctrl, alt, shift, meta, key: named };
  }

  if (rest.length === 1) {
    const lo = rest.toLowerCase();
    if (rest !== lo && !shift) {
      return { ctrl, alt, shift: true, meta, key: lo };
    }
    return { ctrl, alt, shift, meta, key: lo };
  }

  return { ctrl, alt, shift, meta, key: rest.toLowerCase() };
}

export function chordToString(c: NormChord): string {
  const parts: string[] = [];
  if (c.ctrl)  parts.push("C");
  if (c.alt)   parts.push("M");
  if (c.shift) parts.push("S");
  if (c.meta)  parts.push("D");
  parts.push(c.key);
  return parts.join("-");
}

export function chordMatches(chord: NormChord, evt: KeyboardEvent): boolean {
  if (chord.ctrl  !== evt.ctrlKey)  return false;
  if (chord.alt   !== evt.altKey)   return false;
  if (chord.meta  !== evt.metaKey)  return false;
  const evtKey = evt.key.toLowerCase();
  if (evtKey === chord.key) {
    if (chord.shift !== evt.shiftKey) return false;
    return true;
  }
  return false;
}

export function splitSequence(seq: string): string[] {
  return seq.trim().split(/\s+/).filter(Boolean);
}
