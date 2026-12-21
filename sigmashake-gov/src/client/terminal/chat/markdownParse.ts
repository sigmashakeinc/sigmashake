export type MdInline =
  | { t: "text"; text: string }
  | { t: "code"; text: string }
  | { t: "strong"; children: MdInline[] }
  | { t: "em"; children: MdInline[] }
  | { t: "link"; href: string; children: MdInline[] };

export type MdTableAlign = "left" | "center" | "right" | null;

export type MdBlock =
  | { t: "heading"; level: 1 | 2 | 3 | 4 | 5 | 6; children: MdInline[] }
  | { t: "paragraph"; children: MdInline[] }
  | { t: "code"; lang: string; text: string }
  | { t: "list"; ordered: boolean; start: number; items: MdBlock[][] }
  | { t: "quote"; children: MdBlock[] }
  | { t: "table"; align: MdTableAlign[]; head: MdInline[][]; rows: MdInline[][][] }
  | { t: "rule" };

export const MARKDOWN_MAX_CHARS = 200_000;

const MAX_INLINE_DEPTH = 3;
const MAX_BLOCK_DEPTH = 6;
const NEST_INDENT = 2;
const URL_STOP = /[\s<>"'`]/;
const URL_TRAILING = ".,;:!?*_~)";

interface Heading {
  level: 1 | 2 | 3 | 4 | 5 | 6;
  content: string;
}

interface Item {
  ordered: boolean;
  number: number;
  width: number;
  content: string;
}

interface Fence {
  marker: string;
  size: number;
  info: string;
}

type Step = [MdBlock, number];
type Finder = (token: string, from: number) => number;

export function safeHref(raw: string): string | null {
  const href = raw.trim();
  try {
    const url = new URL(href);
    return url.protocol === "http:" || url.protocol === "https:" ? href : null;
  } catch {
    return null;
  }
}

export function parseMarkdown(text: string): MdBlock[] {
  if (text.length > MARKDOWN_MAX_CHARS) return [{ t: "paragraph", children: [{ t: "text", text }] }];
  return parseBlocks(text.split(/\r?\n/), 0);
}

function parseBlocks(lines: string[], depth: number): MdBlock[] {
  const blocks: MdBlock[] = [];
  let i = 0;
  while (i < lines.length) {
    if (isBlank(lineAt(lines, i))) {
      i++;
      continue;
    }
    const [block, next] = readBlock(lines, i, depth);
    blocks.push(block);
    i = next;
  }
  return blocks;
}

function lineAt(lines: string[], i: number): string {
  return lines[i] ?? "";
}

function isBlank(line: string): boolean {
  return line.trim() === "";
}

function isWordChar(ch: string): boolean {
  return /[A-Za-z0-9]/.test(ch);
}

function isSpace(ch: string): boolean {
  return /\s/.test(ch);
}

function fenceOf(line: string): Fence | null {
  const t = line.trimStart();
  const marker = t.charAt(0);
  if (marker !== "`" && marker !== "~") return null;
  let size = 0;
  while (t.charAt(size) === marker) size++;
  return size < 3 ? null : { marker, size, info: t.slice(size).trim() };
}

function headingOf(line: string): Heading | null {
  const t = line.trimStart();
  let n = 0;
  while (t.charAt(n) === "#") n++;
  if (n < 1 || n > 6 || t.charAt(n) !== " ") return null;
  return { level: n as Heading["level"], content: t.slice(n + 1).trim().replace(/\s#+$/, "").trim() };
}

function quoteOf(line: string): string | null {
  const t = line.trimStart();
  if (!t.startsWith(">")) return null;
  return t.slice(t.startsWith("> ") ? 2 : 1);
}

function itemOf(line: string): Item | null {
  const t = line.trimStart();
  const bullet = /^[-*+] +/.exec(t);
  if (bullet !== null) {
    return { ordered: false, number: 1, width: bullet[0].length, content: t.slice(bullet[0].length).trim() };
  }
  const m = /^([0-9]{1,9})[.)] +/.exec(t);
  if (m === null) return null;
  return { ordered: true, number: Number(m[1]), width: m[0].length, content: t.slice(m[0].length).trim() };
}

function indentOf(line: string): number {
  let n = 0;
  for (const ch of line) {
    if (ch === " ") n++;
    else if (ch === "\t") n += 4;
    else break;
  }
  return n;
}

function stripIndent(line: string, n: number): string {
  let width = 0;
  let k = 0;
  while (k < line.length && width < n) {
    const ch = line.charAt(k);
    if (ch === " ") width++;
    else if (ch === "\t") width += 4;
    else break;
    k++;
  }
  return line.slice(k);
}

function nextFilled(lines: string[], from: number): number {
  let j = from;
  while (j < lines.length && isBlank(lineAt(lines, j))) j++;
  return j;
}

function isRule(line: string): boolean {
  const t = line.replace(/[ \t]/g, "");
  return /^(-{3,}|\*{3,}|_{3,})$/.test(t);
}

function isSeparator(line: string): boolean {
  return /^[-:| \t]+$/.test(line) && line.includes("-");
}

function isTableStart(lines: string[], i: number): boolean {
  return lineAt(lines, i).includes("|") && isSeparator(lineAt(lines, i + 1));
}

function startsBlock(lines: string[], j: number): boolean {
  const line = lineAt(lines, j);
  return (
    fenceOf(line) !== null ||
    headingOf(line) !== null ||
    isRule(line) ||
    quoteOf(line) !== null ||
    itemOf(line) !== null ||
    isTableStart(lines, j)
  );
}

function cellsOf(line: string): string[] {
  const t = line.trim();
  const cells: string[] = [];
  let cell = "";
  let inCode = false;
  for (let k = 0; k < t.length; k++) {
    const ch = t.charAt(k);
    if (ch === "\\" && t.charAt(k + 1) === "|") {
      cell += "|";
      k++;
    } else if (ch === "`") {
      inCode = inCode || t.indexOf("`", k + 1) >= 0 ? !inCode : false;
      cell += ch;
    } else if (ch === "|" && !inCode) {
      cells.push(cell.trim());
      cell = "";
    } else {
      cell += ch;
    }
  }
  cells.push(cell.trim());
  if (t.startsWith("|")) cells.shift();
  if (t.endsWith("|") && !t.endsWith("\\|") && cells[cells.length - 1] === "") cells.pop();
  return cells;
}

function alignsOf(line: string): MdTableAlign[] {
  return cellsOf(line).map((cell) => {
    const left = cell.startsWith(":");
    const right = cell.endsWith(":");
    if (left && right) return "center";
    return right ? "right" : left ? "left" : null;
  });
}

function readBlock(lines: string[], i: number, depth: number): Step {
  const line = lineAt(lines, i);
  const fence = fenceOf(line);
  if (fence !== null) return readFence(lines, i, fence);
  const heading = headingOf(line);
  if (heading !== null) {
    return [{ t: "heading", level: heading.level, children: parseInline(heading.content) }, i + 1];
  }
  if (isRule(line)) return [{ t: "rule" }, i + 1];
  if (quoteOf(line) !== null) return readQuote(lines, i, depth);
  const item = itemOf(line);
  if (item !== null && depth < MAX_BLOCK_DEPTH) return readList(lines, i, item, depth);
  if (isTableStart(lines, i)) return readTable(lines, i);
  return readParagraph(lines, i);
}

function readFence(lines: string[], i: number, fence: Fence): Step {
  let j = i + 1;
  while (j < lines.length && !closesFence(lineAt(lines, j), fence)) j++;
  const lang = fence.info.split(/\s+/)[0] ?? "";
  const open = indentOf(lineAt(lines, i));
  const text = lines
    .slice(i + 1, j)
    .map((line) => stripIndent(line, open))
    .join("\n");
  return [{ t: "code", lang, text }, Math.min(j + 1, lines.length)];
}

function closesFence(line: string, fence: Fence): boolean {
  const t = line.trim();
  return t.length >= fence.size && t.split("").every((ch) => ch === fence.marker);
}

function readQuote(lines: string[], i: number, depth: number): Step {
  const parts: string[] = [];
  let j = i;
  for (let body = quoteOf(lineAt(lines, j)); body !== null; body = quoteOf(lineAt(lines, ++j))) {
    parts.push(body);
  }
  const children: MdBlock[] =
    depth < MAX_BLOCK_DEPTH
      ? parseBlocks(parts, depth + 1)
      : [{ t: "paragraph", children: parseInline(parts.join("\n")) }];
  return [{ t: "quote", children }, j];
}

function isSibling(line: string, ordered: boolean, base: number): boolean {
  const item = itemOf(line);
  return item !== null && item.ordered === ordered && !isRule(line) && indentOf(line) < base + NEST_INDENT;
}

function readList(lines: string[], i: number, first: Item, depth: number): Step {
  const base = indentOf(lineAt(lines, i));
  const items: MdBlock[][] = [];
  let j = i;
  while (isSibling(lineAt(lines, j), first.ordered, base)) {
    const item = itemOf(lineAt(lines, j));
    if (item === null) break;
    const [body, next] = readItemBody(lines, j, item, base);
    items.push(parseBlocks(body, depth + 1));
    j = nextFilled(lines, next);
  }
  return [{ t: "list", ordered: first.ordered, start: first.number, items }, j];
}

function readItemBody(lines: string[], i: number, item: Item, base: number): [string[], number] {
  const strip = base + item.width;
  const body = [item.content];
  let fence = fenceOf(item.content);
  let j = i + 1;
  while (j < lines.length) {
    const line = lineAt(lines, j);
    if (fence !== null) {
      if (closesFence(line, fence)) fence = null;
    } else if (isBlank(line)) {
      const k = nextFilled(lines, j);
      if (k >= lines.length || indentOf(lineAt(lines, k)) < base + NEST_INDENT) break;
      for (; j < k; j++) body.push("");
      continue;
    } else if (indentOf(line) < base + NEST_INDENT && startsBlock(lines, j)) {
      break;
    } else {
      fence = fenceOf(line);
    }
    body.push(stripIndent(line, strip));
    j++;
  }
  return [body, j];
}

function readTable(lines: string[], i: number): Step {
  const head = cellsOf(lineAt(lines, i)).map((cell) => parseInline(cell));
  const rows: MdInline[][][] = [];
  let j = i + 2;
  while (j < lines.length && !isBlank(lineAt(lines, j)) && lineAt(lines, j).includes("|")) {
    rows.push(cellsOf(lineAt(lines, j)).map((cell) => parseInline(cell)));
    j++;
  }
  return [{ t: "table", align: alignsOf(lineAt(lines, i + 1)), head, rows }, j];
}

function readParagraph(lines: string[], i: number): Step {
  const parts: string[] = [];
  let j = i;
  while (j < lines.length && !isBlank(lineAt(lines, j)) && (j === i || !startsBlock(lines, j))) {
    parts.push(lineAt(lines, j).trim());
    j++;
  }
  return [{ t: "paragraph", children: parseInline(parts.join("\n")) }, j];
}

function parseInline(text: string): MdInline[] {
  return inline(text, 0, false);
}

function finder(text: string): Finder {
  const memo = new Map<string, { from: number; at: number }>();
  return (token, from) => {
    const hit = memo.get(token);
    if (hit !== undefined && from >= hit.from && (hit.at < 0 || from <= hit.at)) return hit.at;
    const at = text.indexOf(token, from);
    memo.set(token, { from, at });
    return at;
  };
}

function opensEm(text: string, i: number): boolean {
  const c = text.charAt(i);
  const after = text.charAt(i + 1);
  if (after === "" || after === c || isSpace(after)) return false;
  return c === "*" || !isWordChar(text.charAt(i - 1));
}

function closesEm(text: string, c: string, j: number): boolean {
  const before = text.charAt(j - 1);
  const after = text.charAt(j + 1);
  if (before === c || isSpace(before) || after === c) return false;
  return c === "*" || !isWordChar(after);
}

function emCloser(text: string, c: string, from: number): number {
  for (let j = text.indexOf(c, from); j >= 0; j = text.indexOf(c, j + 1)) {
    if (closesEm(text, c, j)) return j;
  }
  return -1;
}

function urlEnd(text: string, start: number): number {
  let end = start;
  while (end < text.length && !URL_STOP.test(text.charAt(end))) end++;
  while (end > start && URL_TRAILING.includes(text.charAt(end - 1))) end--;
  return end;
}

interface Scan {
  text: string;
  depth: number;
  inLink: boolean;
  find: Finder;
  noCloser: Set<string>;
  out: MdInline[];
  buf: string;
}

type InlineStep = (s: Scan, i: number) => number;

const INLINE_STEPS: InlineStep[] = [codeSpan, strong, emphasis, link, bareUrl];

function inline(text: string, depth: number, inLink: boolean): MdInline[] {
  if (text === "") return [];
  if (depth > MAX_INLINE_DEPTH) return [{ t: "text", text }];
  const s: Scan = { text, depth, inLink, find: finder(text), noCloser: new Set<string>(), out: [], buf: "" };
  let i = 0;
  while (i < text.length) {
    const next = consume(s, i);
    if (next < 0) {
      s.buf += text.charAt(i);
      i++;
    } else {
      i = next;
    }
  }
  flush(s);
  return s.out;
}

function consume(s: Scan, i: number): number {
  for (const step of INLINE_STEPS) {
    const next = step(s, i);
    if (next >= 0) return next;
  }
  return -1;
}

function flush(s: Scan): void {
  if (s.buf !== "") s.out.push({ t: "text", text: s.buf });
  s.buf = "";
}

function emit(s: Scan, node: MdInline): void {
  flush(s);
  s.out.push(node);
}

function codeSpan(s: Scan, i: number): number {
  if (s.text.charAt(i) !== "`") return -1;
  const close = s.find("`", i + 1);
  if (close < 0) return -1;
  emit(s, { t: "code", text: s.text.slice(i + 1, close) });
  return close + 1;
}

function strong(s: Scan, i: number): number {
  if (s.text.slice(i, i + 2) !== "**") return -1;
  const close = s.find("**", i + 2);
  if (close <= i + 2) return -1;
  emit(s, { t: "strong", children: inline(s.text.slice(i + 2, close), s.depth + 1, s.inLink) });
  return close + 2;
}

function emphasis(s: Scan, i: number): number {
  const c = s.text.charAt(i);
  if ((c !== "*" && c !== "_") || s.noCloser.has(c) || !opensEm(s.text, i)) return -1;
  const close = emCloser(s.text, c, i + 2);
  if (close < 0) {
    s.noCloser.add(c);
    return -1;
  }
  emit(s, { t: "em", children: inline(s.text.slice(i + 1, close), s.depth + 1, s.inLink) });
  return close + 1;
}

function link(s: Scan, i: number): number {
  if (s.inLink || s.text.charAt(i) !== "[") return -1;
  const close = s.find("]", i + 1);
  const end = close >= 0 && s.text.charAt(close + 1) === "(" ? s.find(")", close + 2) : -1;
  if (end < 0) return -1;
  const label = s.text.slice(i + 1, close);
  const href = safeHref(s.text.slice(close + 2, end));
  if (href !== null) {
    emit(s, { t: "link", href, children: inline(label, s.depth + 1, true) });
  } else {
    flush(s);
    if (label !== "") s.out.push({ t: "text", text: label });
  }
  return end + 1;
}

function bareUrl(s: Scan, i: number): number {
  const isUrl = s.text.startsWith("http://", i) || s.text.startsWith("https://", i);
  if (s.inLink || !isUrl || isWordChar(s.text.charAt(i - 1))) return -1;
  const end = urlEnd(s.text, i);
  const url = s.text.slice(i, end);
  const href = safeHref(url);
  if (href === null) s.buf += url;
  else emit(s, { t: "link", href, children: [{ t: "text", text: url }] });
  return end;
}
