const PAGE_ID_LENGTH = 8;
const ALPHABET = "0123456789abcdefghijklmnopqrstuvwxyz";

export function randomTag(length: number = PAGE_ID_LENGTH): string {
  const bytes = new Uint8Array(length);
  const c = (globalThis as { crypto?: { getRandomValues?: (a: Uint8Array) => Uint8Array } }).crypto;
  if (c?.getRandomValues) {
    c.getRandomValues(bytes);
  } else {
    for (let i = 0; i < length; i++) bytes[i] = Math.floor(Math.random() * 256);
  }
  let out = "";
  for (const b of bytes) out += ALPHABET[b % ALPHABET.length];
  return out;
}

export const PAGE_ID = randomTag();

let mountSeq = 0;

export function nextMountInstance(): number {
  mountSeq += 1;
  return mountSeq;
}

const mountOfTerminal = new WeakMap<object, number>();

export function attachMountQueryOf(term: object | null): string {
  if (term === null) return "";
  let inst = mountOfTerminal.get(term);
  if (inst === undefined) {
    inst = nextMountInstance();
    mountOfTerminal.set(term, inst);
  }
  return attachMountQuery(inst);
}

export function attachMountQuery(inst: number, page: string = PAGE_ID): string {
  if (!Number.isInteger(inst) || inst < 1) return "";
  if (!/^[a-z0-9]{1,12}$/.test(page)) return "";
  return `&pg=${page}&inst=${inst}`;
}
