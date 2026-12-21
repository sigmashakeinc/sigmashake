export type LayoutName = "qwerty" | "colemak" | "dvorak" | "azerty" | "workman";

export type LayoutMap = Record<string, string>;

export const QWERTY: LayoutMap = {
  KeyQ: "q", KeyW: "w", KeyE: "e", KeyR: "r", KeyT: "t",
  KeyY: "y", KeyU: "u", KeyI: "i", KeyO: "o", KeyP: "p",
  KeyA: "a", KeyS: "s", KeyD: "d", KeyF: "f", KeyG: "g",
  KeyH: "h", KeyJ: "j", KeyK: "k", KeyL: "l",
  KeyZ: "z", KeyX: "x", KeyC: "c", KeyV: "v", KeyB: "b",
  KeyN: "n", KeyM: "m",
  Semicolon: ";", Quote: "'", BracketLeft: "[", BracketRight: "]",
  Backslash: "\\", Comma: ",", Period: ".", Slash: "/",
  Minus: "-", Equal: "=", Backquote: "`",
};

export const COLEMAK: LayoutMap = {
  KeyQ: "q", KeyW: "w", KeyE: "f", KeyR: "p", KeyT: "g",
  KeyY: "j", KeyU: "l", KeyI: "u", KeyO: "y", KeyP: ";",
  KeyA: "a", KeyS: "r", KeyD: "s", KeyF: "t", KeyG: "d",
  KeyH: "h", KeyJ: "n", KeyK: "e", KeyL: "i",
  KeyZ: "z", KeyX: "x", KeyC: "c", KeyV: "v", KeyB: "b",
  KeyN: "k", KeyM: "m",
  Semicolon: "o", Quote: "'", BracketLeft: "[", BracketRight: "]",
  Backslash: "\\", Comma: ",", Period: ".", Slash: "/",
  Minus: "-", Equal: "=", Backquote: "`",
};

export const DVORAK: LayoutMap = {
  KeyQ: "'", KeyW: ",", KeyE: ".", KeyR: "p", KeyT: "y",
  KeyY: "f", KeyU: "g", KeyI: "c", KeyO: "r", KeyP: "l",
  KeyA: "a", KeyS: "o", KeyD: "e", KeyF: "u", KeyG: "i",
  KeyH: "d", KeyJ: "h", KeyK: "t", KeyL: "n",
  KeyZ: ";", KeyX: "q", KeyC: "j", KeyV: "k", KeyB: "x",
  KeyN: "b", KeyM: "m",
  Semicolon: "s", Quote: "-", BracketLeft: "/", BracketRight: "=",
  Backslash: "\\", Comma: "w", Period: "v", Slash: "z",
  Minus: "[", Equal: "]", Backquote: "`",
};

export const AZERTY: LayoutMap = {
  KeyQ: "a", KeyW: "z", KeyE: "e", KeyR: "r", KeyT: "t",
  KeyY: "y", KeyU: "u", KeyI: "i", KeyO: "o", KeyP: "p",
  KeyA: "q", KeyS: "s", KeyD: "d", KeyF: "f", KeyG: "g",
  KeyH: "h", KeyJ: "j", KeyK: "k", KeyL: "l",
  KeyZ: "w", KeyX: "x", KeyC: "c", KeyV: "v", KeyB: "b",
  KeyN: "n", KeyM: ",",
  Semicolon: "m", Quote: "ù", BracketLeft: "^", BracketRight: "$",
  Backslash: "*", Comma: ";", Period: ":", Slash: "!",
  Minus: ")", Equal: "=", Backquote: "²",
};

export const WORKMAN: LayoutMap = {
  KeyQ: "q", KeyW: "d", KeyE: "r", KeyR: "w", KeyT: "b",
  KeyY: "j", KeyU: "f", KeyI: "u", KeyO: "p", KeyP: ";",
  KeyA: "a", KeyS: "s", KeyD: "h", KeyF: "t", KeyG: "g",
  KeyH: "y", KeyJ: "n", KeyK: "e", KeyL: "o",
  KeyZ: "z", KeyX: "x", KeyC: "m", KeyV: "c", KeyB: "v",
  KeyN: "k", KeyM: "l",
  Semicolon: "i", Quote: "'", BracketLeft: "[", BracketRight: "]",
  Backslash: "\\", Comma: ",", Period: ".", Slash: "/",
  Minus: "-", Equal: "=", Backquote: "`",
};

export const LAYOUT_MAPS: Record<LayoutName, LayoutMap> = {
  qwerty: QWERTY,
  colemak: COLEMAK,
  dvorak: DVORAK,
  azerty: AZERTY,
  workman: WORKMAN,
};

export function physicalToLogical(
  code: string,
  key: string,
  layout: LayoutName,
): string {
  return LAYOUT_MAPS[layout][code] ?? key;
}
