import { parseChord } from "./chords";

const NAMED_TO_ANSI: Record<string, string> = {
  arrowup:    "\x1b[A",
  arrowdown:  "\x1b[B",
  arrowright: "\x1b[C",
  arrowleft:  "\x1b[D",
  enter:      "\r",
  tab:        "\t",
  escape:     "\x1b",
  backspace:  "\x7f",
  delete:     "\x1b[3~",
  home:       "\x1b[H",
  end:        "\x1b[F",
  pageup:     "\x1b[5~",
  pagedown:   "\x1b[6~",
  " ":        " ",
  insert:     "\x1b[2~",
};

function isLowerLetter(key: string): boolean {
  return key >= "a" && key <= "z";
}

function ctrlByte(key: string): string | null {
  if (key.length === 1 && isLowerLetter(key)) {
    return String.fromCharCode(key.charCodeAt(0) - 96);
  }
  return null;
}

function altByte(key: string, shift: boolean): string | null {
  if (key.length !== 1) return null;
  const ch = shift && isLowerLetter(key) ? key.toUpperCase() : key;
  return "\x1b" + ch;
}

function plainByte(key: string, shift: boolean): string | null {
  if (key.length !== 1) return null;
  return shift && isLowerLetter(key) ? key.toUpperCase() : key;
}

export function chordToBytes(chord: string): string | null {
  const nc = parseChord(chord, undefined);
  if (!nc) return null;

  const { ctrl, alt, shift, meta, key } = nc;

  if (meta) return null;

  const ansi = NAMED_TO_ANSI[key];
  if (ansi !== undefined) {
    if (ctrl) return null;
    return alt ? "\x1b" + ansi : ansi;
  }

  if (ctrl) return alt ? null : ctrlByte(key);
  if (alt) return altByte(key, shift);
  return plainByte(key, shift);
}

export const WORD_RUBOUT_BYTES = "\x17";

export function isShiftBackspaceWordDelete(ev: {
  type: string;
  key: string;
  shiftKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  metaKey: boolean;
}): boolean {
  return (
    ev.type === "keydown" &&
    ev.key === "Backspace" &&
    ev.shiftKey &&
    !ev.ctrlKey &&
    !ev.altKey &&
    !ev.metaKey
  );
}
