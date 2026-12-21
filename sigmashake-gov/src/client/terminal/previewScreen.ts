import type { IBuffer, IBufferCell, IBufferLine } from "@xterm/xterm";

export interface ScreenSnapshot {
  data: string;
  cols: number;
  rows: number;
}

const CM_P16 = 0x1000000;
const CM_P256 = 0x2000000;
const CM_RGB = 0x3000000;

const ESC = "\x1b[";

function colorParams(mode: number, color: number, base: number): string[] {
  if (mode === CM_P16) {
    return [String(color < 8 ? base + color : base + 60 + (color - 8))];
  }
  if (mode === CM_P256) return [String(base + 8), "5", String(color)];
  if (mode === CM_RGB) {
    return [
      String(base + 8),
      "2",
      String((color >> 16) & 0xff),
      String((color >> 8) & 0xff),
      String(color & 0xff),
    ];
  }
  return [];
}

function sgrOf(cell: IBufferCell): string {
  const params = ["0"];
  if (cell.isBold()) params.push("1");
  if (cell.isDim()) params.push("2");
  if (cell.isItalic()) params.push("3");
  if (cell.isUnderline()) params.push("4");
  if (cell.isBlink()) params.push("5");
  if (cell.isInverse()) params.push("7");
  if (cell.isInvisible()) params.push("8");
  if (cell.isStrikethrough()) params.push("9");
  if (cell.isOverline()) params.push("53");
  params.push(...colorParams(cell.getFgColorMode(), cell.getFgColor(), 30));
  params.push(...colorParams(cell.getBgColorMode(), cell.getBgColor(), 40));
  return `${ESC}${params.join(";")}m`;
}

function blankIsVisible(cell: IBufferCell): boolean {
  return (
    cell.getBgColorMode() !== 0 ||
    cell.isInverse() !== 0 ||
    cell.isUnderline() !== 0 ||
    cell.isStrikethrough() !== 0 ||
    cell.isOverline() !== 0
  );
}

function lastVisibleColumn(line: IBufferLine, cols: number): number {
  let cell: IBufferCell | undefined;
  for (let x = cols - 1; x >= 0; x--) {
    const c = line.getCell(x, cell);
    if (c === undefined) continue;
    cell = c;
    const chars = c.getChars();
    if ((chars !== "" && chars !== " ") || blankIsVisible(c)) return x;
  }
  return -1;
}

function serializeLine(line: IBufferLine, last: number): string {
  let out = "";
  let cell: IBufferCell | undefined;
  let current = `${ESC}0m`;
  for (let x = 0; x <= last; x++) {
    const c = line.getCell(x, cell);
    if (c === undefined) break;
    cell = c;
    if (c.getWidth() === 0) continue;
    const sgr = sgrOf(c);
    if (sgr !== current) {
      out += sgr;
      current = sgr;
    }
    out += c.getChars() || " ";
  }
  return out;
}

export function serializeScreen(buffer: IBuffer, cols: number, rows: number): string {
  let out = `${ESC}0m${ESC}?25l`;
  for (let y = 0; y < rows; y++) {
    out += `${ESC}${y + 1};1H${ESC}0m${ESC}2K`;
    const line = buffer.getLine(buffer.baseY + y);
    if (line === undefined) continue;
    out += serializeLine(line, lastVisibleColumn(line, cols));
  }
  return `${out}${ESC}0m`;
}

export interface PreviewRepaintGate {
  take(sessionId: string, eligible: boolean): boolean;
}

export function createPreviewRepaintGate(): PreviewRepaintGate {
  const done = new Set<string>();
  return {
    take(sessionId, eligible) {
      if (!eligible || done.has(sessionId)) return false;
      done.add(sessionId);
      return true;
    },
  };
}
