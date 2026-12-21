export type OverflowRule = "fixed-width-text" | "grid-minmax-too-small" | "nowrap-without-overflow";

export interface OverflowFinding {
  rule: OverflowRule;
  selector: string;
  line: number;
  detail: string;
}

interface Decl {
  prop: string;
  value: string;
  line: number;
}

interface Rule {
  selector: string;
  decls: Decl[];
  context?: Decl[];
}

interface Block {
  head: string;
  open: number;
  close: number;
  headStart: number;
}

const TEXT_SELECTOR = /label|value|name|text|title|cell/i;
const TEXT_PROP = /^(font(-.+)?|line-height|letter-spacing|text-.+|white-space|word-.+)$/;
const PX = /^(\d+(?:\.\d+)?)px$/i;
const FUNC = /^(min|max|clamp)\((.*)\)$/i;
const OVERFLOW_PROP = /^overflow(-x|-y)?$/;
const OVERFLOW_CLIP = /^(hidden|clip|auto|scroll)$/;

const squash = (text: string): string => text.replace(/\s+/g, " ").trim();

function blankComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, " "));
}

function lineFinder(text: string): (offset: number) => number {
  const breaks: number[] = [];
  for (let i = 0; i < text.length; i++) {
    if (text[i] === "\n") breaks.push(i);
  }
  return (offset: number): number => {
    let lo = 0;
    let hi = breaks.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      const at = breaks[mid] ?? Infinity;
      if (at < offset) lo = mid + 1;
      else hi = mid;
    }
    return lo + 1;
  };
}

function closingBrace(text: string, open: number, end: number): number {
  let depth = 0;
  for (let i = open; i < end; i++) {
    if (text[i] === "{") depth++;
    else if (text[i] === "}") {
      depth--;
      if (depth === 0) return i;
    }
  }
  return -1;
}

function blocksIn(text: string, start: number, end: number): Block[] {
  const blocks: Block[] = [];
  let cursor = start;
  while (cursor < end) {
    const open = text.indexOf("{", cursor);
    if (open < 0 || open >= end) break;
    const close = closingBrace(text, open, end);
    if (close < 0) break;
    const lead = text.slice(cursor, open);
    const headStart = cursor + Math.max(lead.lastIndexOf(";"), lead.lastIndexOf("}")) + 1;
    blocks.push({ head: squash(text.slice(headStart, open)), open, close, headStart });
    cursor = close + 1;
  }
  return blocks;
}

function maskNested(text: string, start: number, end: number, children: Block[]): string {
  let body = text.slice(start, end);
  for (const child of children) {
    const from = child.headStart - start;
    const to = child.close + 1 - start;
    body = body.slice(0, from) + body.slice(from, to).replace(/[^\n]/g, " ") + body.slice(to);
  }
  return body;
}

function parseDecls(body: string, base: number, lineOf: (offset: number) => number): Decl[] {
  const decls: Decl[] = [];
  let pos = 0;
  for (const part of body.split(";")) {
    const colon = part.indexOf(":");
    const lead = part.search(/\S/);
    if (colon > 0 && lead >= 0 && lead < colon) {
      const prop = part.slice(lead, colon).trim().toLowerCase();
      if (/^[a-z-]+$/.test(prop)) {
        const value = squash(part.slice(colon + 1)).replace(/\s*!important$/i, "");
        decls.push({ prop, value, line: lineOf(base + pos + lead) });
      }
    }
    pos += part.length + 1;
  }
  return decls;
}

function combine(parent: string, child: string): string {
  if (parent === "") return child;
  if (child === "") return parent;
  if (child.includes("&")) return child.split("&").join(parent);
  return `${parent} ${child}`;
}

function walk(
  text: string,
  start: number,
  end: number,
  lineOf: (offset: number) => number,
  out: Rule[],
  parent?: string,
  scope: Decl[] = [],
): void {
  for (const block of blocksIn(text, start, end)) {
    if (block.head.startsWith("@")) {
      if (parent !== undefined && parent !== "") {
        const children = blocksIn(text, block.open + 1, block.close);
        const body = maskNested(text, block.open + 1, block.close, children);
        const decls = parseDecls(body, block.open + 1, lineOf);
        out.push({ selector: parent, decls, context: scope });
        walk(text, block.open + 1, block.close, lineOf, out, parent, [...scope, ...decls]);
      } else {
        walk(text, block.open + 1, block.close, lineOf, out, parent, scope);
      }
      continue;
    }
    const selector = parent === undefined ? block.head : combine(parent, block.head);
    const children = blocksIn(text, block.open + 1, block.close);
    const body = maskNested(text, block.open + 1, block.close, children);
    const decls = parseDecls(body, block.open + 1, lineOf);
    if (selector !== "") out.push({ selector, decls });
    walk(text, block.open + 1, block.close, lineOf, out, selector, decls);
  }
}

function splitArgs(body: string): string[] {
  const args: string[] = [];
  let depth = 0;
  let current = "";
  for (const ch of body) {
    if (ch === "(") depth++;
    else if (ch === ")") depth--;
    if (ch === "," && depth === 0) {
      args.push(current.trim());
      current = "";
    } else {
      current += ch;
    }
  }
  args.push(current.trim());
  return args;
}

function callBody(text: string, open: number): string | undefined {
  let depth = 1;
  for (let i = open; i < text.length; i++) {
    if (text[i] === "(") depth++;
    else if (text[i] === ")") {
      depth--;
      if (depth === 0) return text.slice(open, i);
    }
  }
  return undefined;
}

function leadingPx(arg: string): number | undefined {
  const px = PX.exec(arg);
  if (px) return Number(px[1]);
  const fn = FUNC.exec(arg);
  if (!fn) return undefined;
  for (const inner of splitArgs(fn[2] ?? "")) {
    const found = leadingPx(inner);
    if (found !== undefined) return found;
  }
  return undefined;
}

function minmaxMinimums(columns: string): string[] {
  const out: string[] = [];
  for (const m of columns.matchAll(/minmax\(/gi)) {
    const body = callBody(columns, (m.index ?? 0) + m[0].length);
    if (body !== undefined) out.push(splitArgs(body)[0] ?? "");
  }
  return out;
}

function columnsOf(decl: Decl): string | undefined {
  if (decl.prop === "grid-template-columns") return decl.value;
  if (decl.prop !== "grid-template") return undefined;
  let depth = 0;
  for (let i = 0; i < decl.value.length; i++) {
    const ch = decl.value[i];
    if (ch === "(") depth++;
    else if (ch === ")") depth--;
    else if (ch === "/" && depth === 0) return decl.value.slice(i + 1);
  }
  return undefined;
}

function undersizedTrack(first: string, minTrackPx: number): boolean {
  const px = leadingPx(first);
  return px !== undefined && px < minTrackPx;
}

function gridTrackFindings(d: Decl, selector: string, minTrackPx: number): OverflowFinding[] {
  const columns = columnsOf(d);
  if (columns === undefined) return [];
  const found: OverflowFinding[] = [];
  for (const first of minmaxMinimums(columns)) {
    if (undersizedTrack(first, minTrackPx)) {
      found.push({
        rule: "grid-minmax-too-small",
        selector,
        line: d.line,
        detail: `minmax(${first}, ...) is below ${minTrackPx}px`,
      });
    }
  }
  return found;
}

function checkGridTracks(rule: Rule, minTrackPx: number): OverflowFinding[] {
  const found: OverflowFinding[] = [];
  for (const d of rule.decls) {
    found.push(...gridTrackFindings(d, rule.selector, minTrackPx));
  }
  return found;
}

function isNowrap(d: Decl): boolean {
  return d.prop === "white-space" && d.value.toLowerCase() === "nowrap";
}

function isClipToken(token: string): boolean {
  return OVERFLOW_CLIP.test(token);
}

function isClipping(d: Decl): boolean {
  if (d.prop === "text-overflow") return true;
  return OVERFLOW_PROP.test(d.prop) && d.value.toLowerCase().split(/\s+/).some(isClipToken);
}

function checkNowrap(rule: Rule): OverflowFinding[] {
  const bounded = [...rule.decls, ...(rule.context ?? [])].some(isClipping);
  if (bounded) return [];
  return rule.decls.filter(isNowrap).map(
    (d): OverflowFinding => ({
      rule: "nowrap-without-overflow",
      selector: rule.selector,
      line: d.line,
      detail: "white-space: nowrap has no overflow hidden, clip, auto or scroll and no text-overflow",
    }),
  );
}

function isTextProp(d: Decl): boolean {
  return TEXT_PROP.test(d.prop);
}

function isTextual(rule: Rule): boolean {
  return TEXT_SELECTOR.test(rule.selector) || rule.decls.some(isTextProp);
}

function isFixedWidth(d: Decl): boolean {
  if (d.prop !== "width") return false;
  const px = PX.exec(d.value);
  return px !== null && Number(px[1]) > 0;
}

function checkFixedWidth(rule: Rule): OverflowFinding[] {
  if (!isTextual(rule)) return [];
  return rule.decls.filter(isFixedWidth).map(
    (d): OverflowFinding => ({
      rule: "fixed-width-text",
      selector: rule.selector,
      line: d.line,
      detail: `width: ${d.value} fixes a text element to a px width`,
    }),
  );
}

function checkRule(rule: Rule, minTrackPx: number): OverflowFinding[] {
  return [...checkGridTracks(rule, minTrackPx), ...checkNowrap(rule), ...checkFixedWidth(rule)];
}

export function findOverflowRisks(
  css: string,
  opts: { selectorPrefix?: string | readonly string[]; minTrackPx?: number } = {},
): OverflowFinding[] {
  const text = blankComments(css);
  const rules: Rule[] = [];
  walk(text, 0, text.length, lineFinder(text), rules);

  const given = opts.selectorPrefix;
  const prefixes = given === undefined ? [] : typeof given === "string" ? [given] : [...given];
  const minTrackPx = opts.minTrackPx ?? 240;

  const findings: OverflowFinding[] = [];
  for (const rule of rules) {
    if (prefixes.length > 0 && !prefixes.some((p) => rule.selector.includes(p))) continue;
    findings.push(...checkRule(rule, minTrackPx));
  }
  return findings;
}
