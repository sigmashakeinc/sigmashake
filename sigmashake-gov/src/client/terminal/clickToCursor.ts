export interface ClickCursorCell {
  getWidth(): number;
  getChars(): string;
}

export interface ClickCursorLine {
  readonly isWrapped: boolean;
  readonly length: number;
  getCell(x: number): ClickCursorCell | undefined;
}

export interface ClickCursorTerminal {
  readonly cols: number;
  readonly modes: {
    readonly mouseTrackingMode: string;
    readonly applicationCursorKeysMode: boolean;
  };
  readonly buffer: {
    readonly active: {
      readonly type: string;
      readonly cursorX: number;
      readonly cursorY: number;
      readonly baseY: number;
      getLine(y: number): ClickCursorLine | undefined;
    };
  };
}

export interface ClickInputStart {
  readonly absRow: number;
  readonly col: number;
}

type ClickBuffer = ClickCursorTerminal["buffer"]["active"];

function logicalLineRows(buf: ClickBuffer, cursorRow: number): { startRow: number; endRow: number } {
  let startRow = cursorRow;
  while (startRow > 0 && buf.getLine(startRow)?.isWrapped) startRow--;
  let endRow = cursorRow;
  while (buf.getLine(endRow + 1)?.isWrapped) endRow++;
  return { startRow, endRow };
}

function leadColumn(buf: ClickBuffer, absRow: number, col: number): number {
  const clicked = buf.getLine(absRow)?.getCell(col);
  return clicked && clicked.getWidth() === 0 && col > 0 ? col - 1 : col;
}

interface ScanTarget {
  cursorRow: number;
  cursorX: number;
  absRow: number;
  targetCol: number;
  inputStart: ClickInputStart | null | undefined;
}

interface LineScan {
  index: number;
  cursorIdx: number;
  targetIdx: number;
  startIdx: number;
  contentEnd: number;
}

function markCell(scan: LineScan, t: ScanTarget, x: number, y: number): void {
  if (y === t.cursorRow && x === t.cursorX) scan.cursorIdx = scan.index;
  if (y === t.absRow && x === t.targetCol) scan.targetIdx = scan.index;
  if (t.inputStart && y === t.inputStart.absRow && x === t.inputStart.col) {
    scan.startIdx = scan.index;
  }
}

function countCell(scan: LineScan, cell: ClickCursorCell | undefined): void {
  if (!cell || cell.getWidth() === 0) return;
  scan.index++;
  const chars = cell.getChars();
  if (chars !== "" && chars !== " ") scan.contentEnd = scan.index;
}

function scanRow(scan: LineScan, t: ScanTarget, line: ClickCursorLine, y: number, cols: number): void {
  const width = Math.min(line.length, cols);
  for (let x = 0; x < width; x++) {
    markCell(scan, t, x, y);
    countCell(scan, line.getCell(x));
  }
  if (y === t.cursorRow && scan.cursorIdx < 0) scan.cursorIdx = scan.index;
  if (y === t.absRow && scan.targetIdx < 0) scan.targetIdx = scan.index;
  if (t.inputStart && y === t.inputStart.absRow && scan.startIdx < 0) {
    scan.startIdx = scan.index;
  }
}

function scanLogicalLine(
  term: ClickCursorTerminal,
  rows: { startRow: number; endRow: number },
  t: ScanTarget,
): LineScan | null {
  const scan: LineScan = { index: 0, cursorIdx: -1, targetIdx: -1, startIdx: -1, contentEnd: 0 };
  for (let y = rows.startRow; y <= rows.endRow; y++) {
    const line = term.buffer.active.getLine(y);
    if (!line) return null;
    scanRow(scan, t, line, y, term.cols);
  }
  return scan;
}

export function clickToCursorKeys(
  term: ClickCursorTerminal,
  col: number,
  absRow: number,
  inputStart?: ClickInputStart | null,
): string | null {
  const buf = term.buffer.active;
  if (buf.type !== "normal") return null;
  if (term.modes.mouseTrackingMode !== "none") return null;

  const cursorRow = buf.baseY + buf.cursorY;
  const block = hardWrapBlock(term, cursorRow, absRow);
  if (block) return hardWrapKeys(term, block, col, absRow, inputStart);
  const rows = logicalLineRows(buf, cursorRow);
  if (absRow < rows.startRow || absRow > rows.endRow) return null;

  const targetCol = leadColumn(buf, absRow, col);
  const scan = scanLogicalLine(term, rows, {
    cursorRow,
    cursorX: buf.cursorX,
    absRow,
    targetCol,
    inputStart,
  });
  if (scan === null) return null;
  const { cursorIdx, targetIdx, startIdx, contentEnd } = scan;
  if (cursorIdx < 0 || targetIdx < 0) return null;

  const boundedTarget = Math.max(targetIdx, startIdx);
  const clamped = Math.min(boundedTarget, Math.max(cursorIdx, contentEnd));
  const delta = clamped - cursorIdx;
  if (delta === 0) return null;
  return arrowKeys(delta, term.modes.applicationCursorKeysMode);
}

function arrowKeys(delta: number, app: boolean): string {
  const right = app ? "\x1bOC" : "\x1b[C";
  const left = app ? "\x1bOD" : "\x1b[D";
  return (delta > 0 ? right : left).repeat(Math.abs(delta));
}

interface HardCell {
  width: number;
  text: string;
}

interface HardRow {
  cells: HardCell[];
  wrapped: boolean;
  blank: boolean;
  rule: boolean;
  contentEnd: number;
}

interface HardScan {
  top: number;
  end: number;
  gutter: number;
  rows: HardRow[];
}

const BOX_CHAR = /^[─-╿]$/;
const MAX_BLOCK_UP_ROWS = 200;

function isInk(cell: HardCell | undefined): boolean {
  return !!cell && cell.text !== "" && cell.text !== " ";
}

function readCells(term: ClickCursorTerminal, line: ClickCursorLine): HardCell[] {
  const cells: HardCell[] = [];
  for (let x = 0; x < Math.min(line.length, term.cols); x++) {
    const cell = line.getCell(x);
    cells.push({ width: cell?.getWidth() ?? 1, text: cell?.getChars() ?? "" });
  }
  return cells;
}

function readHardRow(term: ClickCursorTerminal, y: number): HardRow | null {
  const line = y < 0 ? undefined : term.buffer.active.getLine(y);
  if (!line) return null;
  const cells = readCells(term, line);
  const inks = cells.flatMap((c, x) => (isInk(c) ? [x] : []));
  return {
    cells,
    wrapped: line.isWrapped,
    blank: inks.length === 0,
    rule: inks.length > 0 && inks.every((x) => BOX_CHAR.test(cells[x]?.text ?? "")),
    contentEnd: inks.length > 0 ? Math.max(...inks) + 1 : 0,
  };
}

function headGutter(row: HardRow | undefined): number | null {
  const glyph = row?.cells[0];
  if (!row || row.rule || !isInk(glyph)) return null;
  const width = Math.max(glyph?.width ?? 1, 1);
  const after = row.cells[width];
  return after && !isInk(after) ? width + 1 : null;
}

function gutterBlank(row: HardRow, gutter: number): boolean {
  return !row.cells.slice(0, gutter).some(isInk);
}

function scanUp(term: ClickCursorTerminal, cursorRow: number, cursor: HardRow): HardRow[] | null {
  const up: HardRow[] = [];
  let top = cursor;
  let y = cursorRow;
  while (!isInk(top.cells[0])) {
    if (up.length >= MAX_BLOCK_UP_ROWS) return null;
    y--;
    const row = readHardRow(term, y);
    if (!row) return null;
    up.push(top);
    top = row;
  }
  up.push(top);
  return up.reverse();
}

function scanDown(term: ClickCursorTerminal, cursorRow: number, gutter: number): HardRow[] {
  const down: HardRow[] = [];
  let y = cursorRow + 1;
  let row = readHardRow(term, y);
  while (row && !row.blank && gutterBlank(row, gutter)) {
    down.push(row);
    y++;
    row = readHardRow(term, y);
  }
  return down;
}

function blockGutter(up: HardRow[], cursorX: number): number | null {
  const gutter = headGutter(up[0]);
  if (gutter === null || cursorX < gutter) return null;
  return up.slice(1).every((row) => gutterBlank(row, gutter)) ? gutter : null;
}

function hardWrapBlock(term: ClickCursorTerminal, cursorRow: number, absRow: number): HardScan | null {
  const cursor = readHardRow(term, cursorRow);
  const up = cursor ? scanUp(term, cursorRow, cursor) : null;
  if (!up) return null;
  const gutter = blockGutter(up, term.buffer.active.cursorX);
  if (gutter === null) return null;
  const rows = [...up, ...scanDown(term, cursorRow, gutter)];
  const top = cursorRow - (up.length - 1);
  const end = top + rows.length - 1;
  const valid = absRow >= top && absRow <= end && rows.length >= 2 && !rows.some((r) => r.wrapped);
  return valid ? { top, end, gutter, rows } : null;
}

function positionCount(row: HardRow, from: number, to: number): number {
  let n = 0;
  for (let x = from; x < to; x++) {
    if ((row.cells[x]?.width ?? 1) !== 0) n++;
  }
  return n;
}

function prefixOffset(block: HardScan, y: number): number {
  let offset = 0;
  block.rows.forEach((row, i) => {
    if (block.top + i < y) offset += positionCount(row, block.gutter, row.contentEnd) + 1;
  });
  return offset;
}

function clickOffset(block: HardScan, y: number, col: number, cursorRow: number, cursorX: number): number {
  const row = block.rows[y - block.top];
  const limit = y === cursorRow ? Math.max(row.contentEnd, cursorX) : row.contentEnd;
  return prefixOffset(block, y) + positionCount(row, block.gutter, Math.min(col, limit));
}

function cursorOffset(block: HardScan, cursorRow: number, cursorX: number): number {
  const row = block.rows[cursorRow - block.top];
  return prefixOffset(block, cursorRow) + positionCount(row, block.gutter, cursorX);
}

function hardWrapKeys(
  term: ClickCursorTerminal,
  block: HardScan,
  col: number,
  absRow: number,
  inputStart?: ClickInputStart | null,
): string | null {
  const buf = term.buffer.active;
  const cursorRow = buf.baseY + buf.cursorY;
  const cursorX = buf.cursorX;
  let target = clickOffset(block, absRow, leadColumn(buf, absRow, col), cursorRow, cursorX);
  if (inputStart && inputStart.absRow >= block.top && inputStart.absRow <= block.end) {
    target = Math.max(target, clickOffset(block, inputStart.absRow, inputStart.col, cursorRow, cursorX));
  }
  const delta = target - cursorOffset(block, cursorRow, cursorX);
  if (delta === 0) return null;
  return arrowKeys(delta, term.modes.applicationCursorKeysMode);
}

export interface PlainClickInput {
  readonly button: number;
  readonly detail: number;
  readonly altKey: boolean;
  readonly ctrlKey: boolean;
  readonly metaKey: boolean;
  readonly shiftKey: boolean;
  readonly downX: number;
  readonly downY: number;
  readonly upX: number;
  readonly upY: number;
  readonly hasSelection: boolean;
  readonly overLink: boolean;
}

export const CLICK_MOVE_THRESHOLD_PX = 4;

export function isPlainClick(i: PlainClickInput): boolean {
  if (i.button !== 0 || i.detail !== 1) return false;
  if (i.altKey || i.ctrlKey || i.metaKey || i.shiftKey) return false;
  if (
    Math.abs(i.upX - i.downX) >= CLICK_MOVE_THRESHOLD_PX ||
    Math.abs(i.upY - i.downY) >= CLICK_MOVE_THRESHOLD_PX
  ) {
    return false;
  }
  return !i.hasSelection && !i.overLink;
}
