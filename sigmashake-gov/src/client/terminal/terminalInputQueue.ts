export const INPUT_QUEUE_MAX_BYTES = 64 * 1024;
export const INPUT_QUEUE_TTL_MS = 10_000;
export const INPUT_QUEUE_TEXT_TTL_MS = 60_000;

const encoder = new TextEncoder();

let heldTotal = 0;

export function heldInputCount(): number {
  return heldTotal;
}

export function isPrintableText(data: string): boolean {
  for (const ch of data) {
    const cp = ch.codePointAt(0) ?? 0;
    if (cp < 0x20 || (cp >= 0x7f && cp <= 0x9f)) return false;
  }
  return true;
}

export function keyCount(data: string): number {
  let n = 0;
  for (const _ of data) n += 1;
  return n;
}

function ttlOf(control: boolean): number {
  return control ? INPUT_QUEUE_TTL_MS : INPUT_QUEUE_TEXT_TTL_MS;
}

export class InputQueue {
  private entries: string[] = [];
  private bytes = 0;
  private firstAtMs = 0;
  private overflowed = false;
  private hasControl = false;
  private dropped = 0;

  get length(): number {
    return this.entries.length;
  }

  get refusing(): boolean {
    return this.overflowed;
  }

  push(data: string, nowMs: number): boolean {
    if (data === "") return true;
    if (this.overflowed) {
      this.dropped += keyCount(data);
      return false;
    }
    const control = this.hasControl || !isPrintableText(data);
    if (this.entries.length > 0 && nowMs - this.firstAtMs > ttlOf(control)) {
      this.dropAll(data);
      return false;
    }
    const size = encoder.encode(data).length;
    if (this.bytes + size > INPUT_QUEUE_MAX_BYTES) {
      this.dropAll(data);
      return false;
    }
    if (this.entries.length === 0) this.firstAtMs = nowMs;
    this.entries.push(data);
    heldTotal += 1;
    this.bytes += size;
    this.hasControl = control;
    return true;
  }

  drain(nowMs: number): string[] {
    const expired =
      this.entries.length > 0 && nowMs - this.firstAtMs > ttlOf(this.hasControl);
    if (expired) this.countHeld();
    const out = this.overflowed || expired ? [] : this.entries;
    this.reset();
    return out;
  }

  takeDropped(): number {
    const n = this.dropped;
    this.dropped = 0;
    return n;
  }

  clear(): void {
    this.reset();
    this.dropped = 0;
  }

  private reset(): void {
    heldTotal -= this.entries.length;
    this.entries = [];
    this.bytes = 0;
    this.firstAtMs = 0;
    this.overflowed = false;
    this.hasControl = false;
  }

  private countHeld(): void {
    for (const held of this.entries) this.dropped += keyCount(held);
  }

  private dropAll(refused: string): void {
    this.countHeld();
    this.dropped += keyCount(refused);
    this.reset();
    this.overflowed = true;
  }
}
