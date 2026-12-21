export type ReplaySegment =
  | { bytes: Uint8Array }
  | { resize: { cols: number; rows: number } };

export interface SizeMarkerScanner {
  push(chunk: Uint8Array | string): ReplaySegment[];
  flush(): ReplaySegment[];
}

type Size = { cols: number; rows: number };

type Match =
  | { kind: "none" }
  | { kind: "partial" }
  | { kind: "marker"; end: number; size: Size | null };

type PrefixState = "match" | "none" | "partial";

interface ScanResult {
  out: ReplaySegment[];
  carry: Uint8Array | null;
}

const ESC = 0x1b;
const BEL = 0x07;
const PREFIX = new TextEncoder().encode("\x1b]5522;ssg-size;");
const MAX_BODY = 16;
const MIN_COLS = 2;
const MAX_COLS = 1000;
const MIN_ROWS = 1;
const MAX_ROWS = 500;

function byteAt(buf: Uint8Array, i: number): number {
  return buf[i] ?? -1;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function parseBody(body: string): Size | null {
  const m = /^(\d{1,6});(\d{1,6})$/.exec(body);
  if (!m) return null;
  return {
    cols: clamp(Number(m[1]), MIN_COLS, MAX_COLS),
    rows: clamp(Number(m[2]), MIN_ROWS, MAX_ROWS),
  };
}

function isControl(c: number): boolean {
  return c < 0x20 || c === 0x7f;
}

function matchPrefix(buf: Uint8Array, at: number): PrefixState {
  for (let k = 0; k < PREFIX.length; k += 1) {
    if (at + k >= buf.length) return "partial";
    if (byteAt(buf, at + k) !== PREFIX[k]) return "none";
  }
  return "match";
}

function matchBody(buf: Uint8Array, bodyStart: number): Match {
  for (let j = bodyStart; j - bodyStart <= MAX_BODY; j += 1) {
    if (j >= buf.length) return { kind: "partial" };
    const c = byteAt(buf, j);
    if (c === BEL) {
      const body = new TextDecoder().decode(buf.subarray(bodyStart, j));
      return { kind: "marker", end: j + 1, size: parseBody(body) };
    }
    if (isControl(c)) return { kind: "none" };
  }
  return { kind: "none" };
}

function matchMarker(buf: Uint8Array, at: number): Match {
  const prefix = matchPrefix(buf, at);
  if (prefix === "none") return { kind: "none" };
  if (prefix === "partial") return { kind: "partial" };
  return matchBody(buf, at + PREFIX.length);
}

function join(carry: Uint8Array | null, chunk: Uint8Array): Uint8Array {
  if (carry === null) return chunk;
  const out = new Uint8Array(carry.length + chunk.length);
  out.set(carry, 0);
  out.set(chunk, carry.length);
  return out;
}

function toBytes(chunk: Uint8Array | string): Uint8Array {
  return typeof chunk === "string" ? new TextEncoder().encode(chunk) : chunk;
}

function pushResize(out: ReplaySegment[], size: Size): void {
  const last = out[out.length - 1];
  if (last !== undefined && "resize" in last) out[out.length - 1] = { resize: size };
  else out.push({ resize: size });
}

function pushBytes(out: ReplaySegment[], buf: Uint8Array, from: number, to: number): void {
  if (to > from) out.push({ bytes: buf.subarray(from, to) });
}

function scanBuffer(buf: Uint8Array): ScanResult {
  const out: ReplaySegment[] = [];
  let start = 0;
  let esc = buf.indexOf(ESC);
  while (esc >= 0) {
    const m = matchMarker(buf, esc);
    if (m.kind === "partial") {
      pushBytes(out, buf, start, esc);
      return { out, carry: buf.slice(esc) };
    }
    if (m.kind === "none") {
      esc = buf.indexOf(ESC, esc + 1);
    } else {
      pushBytes(out, buf, start, esc);
      if (m.size !== null) pushResize(out, m.size);
      start = m.end;
      esc = buf.indexOf(ESC, start);
    }
  }
  pushBytes(out, buf, start, buf.length);
  return { out, carry: null };
}

export function createSizeMarkerScanner(): SizeMarkerScanner {
  let carry: Uint8Array | null = null;

  function push(chunk: Uint8Array | string): ReplaySegment[] {
    const result = scanBuffer(join(carry, toBytes(chunk)));
    carry = result.carry;
    return result.out;
  }

  function flush(): ReplaySegment[] {
    const held = carry;
    carry = null;
    if (held !== null && held.length < PREFIX.length) return [{ bytes: held }];
    return [];
  }

  return { push, flush };
}
