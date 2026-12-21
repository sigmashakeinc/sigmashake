export const HOME_ROW_DIGITS: Record<string, string> = {
  KeyA:      "1",
  KeyS:      "2",
  KeyD:      "3",
  KeyF:      "4",
  KeyG:      "5",
  KeyH:      "6",
  KeyJ:      "7",
  KeyK:      "8",
  KeyL:      "9",
  Semicolon: "0",
};

export const PROG_SYMBOLS: Record<string, string> = {
  KeyF:      "(",
  KeyJ:      ")",
  KeyD:      "{",
  KeyK:      "}",
  KeyS:      "[",
  KeyL:      "]",
  KeyG:      "=",
  KeyA:      "+",
  KeyH:      "-",
  Semicolon: "_",
};

export const ARROW_LAYER: Record<string, string> = {
  KeyH: "<Left>",
  KeyJ: "<Down>",
  KeyK: "<Up>",
  KeyL: "<Right>",
};

type HomeRowEvent = {
  code: string;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  metaKey: boolean;
};

function layerFor(evt: HomeRowEvent): Record<string, string | undefined> | null {
  const { ctrlKey, altKey, shiftKey, metaKey } = evt;
  if (altKey) return null;
  if (ctrlKey && metaKey) return PROG_SYMBOLS;
  if (shiftKey && metaKey && !ctrlKey) return ARROW_LAYER;
  if (ctrlKey && !metaKey && !shiftKey) return HOME_ROW_DIGITS;
  return null;
}

export function resolveHomeRow(evt: HomeRowEvent): string | null {
  return layerFor(evt)?.[evt.code] ?? null;
}
