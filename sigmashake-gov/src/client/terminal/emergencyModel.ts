export const EMERGENCY_MAX = 2;
export const EMERGENCY_GRACE_MS = 15_000;

export interface EmergencySession {
  id: string;
  since: number;
  reason: string;
}

export interface EmergencyPause {
  active: boolean;
  since: number | null;
  until: number | null;
  reason: string;
}

export interface EmergencyState {
  sessions: readonly EmergencySession[];
  pause: EmergencyPause;
}

const NO_PAUSE: EmergencyPause = Object.freeze({ active: false, since: null, until: null, reason: "" });

export const NO_EMERGENCY: EmergencyState = Object.freeze({
  sessions: Object.freeze([]) as readonly EmergencySession[],
  pause: NO_PAUSE,
});

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function safeKey(k: string): boolean {
  return k !== "" && k !== "__proto__";
}

function timeOf(v: unknown): number | null {
  if (typeof v !== "string") return null;
  const t = Date.parse(v);
  return Number.isFinite(t) ? t : null;
}

function parseSession(raw: unknown): EmergencySession | null {
  if (!isRecord(raw)) return null;
  const { id, reason } = raw;
  const since = timeOf(raw["since"]);
  if (typeof id !== "string" || !safeKey(id) || since === null) return null;
  return { id, since, reason: typeof reason === "string" ? reason : "" };
}

function parseSessions(raw: unknown): EmergencySession[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: EmergencySession[] = [];
  for (const entry of raw) {
    const s = parseSession(entry);
    if (s === null || seen.has(s.id)) continue;
    seen.add(s.id);
    out.push(s);
  }
  out.sort((a, b) => a.since - b.since);
  return out.slice(0, EMERGENCY_MAX);
}

function parsePause(raw: unknown): EmergencyPause {
  if (!isRecord(raw) || raw["active"] !== true) return NO_PAUSE;
  return {
    active: true,
    since: timeOf(raw["since"]),
    until: timeOf(raw["until"]),
    reason: typeof raw["reason"] === "string" ? raw["reason"] : "",
  };
}

export function parseEmergency(raw: unknown): EmergencyState {
  if (!isRecord(raw) || raw["version"] !== 1) return NO_EMERGENCY;
  const sessions = parseSessions(raw["sessions"]);
  const pause = parsePause(raw["pause"]);
  if (sessions.length === 0 && !pause.active) return NO_EMERGENCY;
  return { sessions, pause };
}

export function emergencySinceBySession(state: EmergencyState): Record<string, number> {
  const out: Record<string, number> = {};
  for (const s of state.sessions) out[s.id] = s.since;
  return out;
}

export function emergencySinceOf(
  map: Readonly<Record<string, number>> | undefined,
  id: string,
): number | undefined {
  if (map === undefined || !safeKey(id) || !Object.hasOwn(map, id)) return undefined;
  const t = map[id];
  return typeof t === "number" && Number.isFinite(t) ? t : undefined;
}

export function oldestEmergencySince(
  map: Readonly<Record<string, number>> | undefined,
  ids: Iterable<string>,
): number | undefined {
  let best: number | undefined;
  for (const id of ids) {
    const t = emergencySinceOf(map, id);
    if (t !== undefined && (best === undefined || t < best)) best = t;
  }
  return best;
}

export function compareEmergencyFirst(a: number | undefined, b: number | undefined): number {
  if (a === undefined) return b === undefined ? 0 : 1;
  if (b === undefined) return -1;
  return a < b ? -1 : a > b ? 1 : 0;
}

export function rowPaused(state: EmergencyState, emergencySince: number | undefined): boolean {
  return state.pause.active && state.sessions.length > 0 && emergencySince === undefined;
}

export function emergencyAfterFailure(
  prev: EmergencyState,
  lastGoodAt: number | null,
  now: number,
): EmergencyState {
  if (lastGoodAt === null || now - lastGoodAt > EMERGENCY_GRACE_MS) return NO_EMERGENCY;
  return prev;
}

export interface HeldOption {
  digit: string;
  label: string;
  persistent: boolean;
}

export interface HeldDialog {
  sessionId: string;
  stateKey: string;
  dialogId: string;
  excerpt: string;
  command: string | null;
  declineOnly: boolean;
  options: readonly HeldOption[];
}

function parseOption(raw: unknown): HeldOption | null {
  if (!isRecord(raw)) return null;
  const { digit, label, persistent } = raw;
  if (typeof digit !== "string" || digit === "") return null;
  return { digit, label: typeof label === "string" ? label : "", persistent: persistent === true };
}

function parseHeldEntry(raw: unknown): HeldDialog | null {
  if (!isRecord(raw)) return null;
  const { sessionId, stateKey, dialogId, excerpt, command, declineOnly, options } = raw;
  if (typeof sessionId !== "string" || sessionId === "") return null;
  if (typeof stateKey !== "string" || stateKey === "") return null;
  const parsed = Array.isArray(options) ? options.map(parseOption) : [];
  return {
    sessionId,
    stateKey,
    dialogId: typeof dialogId === "string" ? dialogId : "",
    excerpt: typeof excerpt === "string" ? excerpt : "",
    command: typeof command === "string" ? command : null,
    declineOnly: declineOnly === true,
    options: parsed.filter((o): o is HeldOption => o !== null),
  };
}

export function parseHeld(raw: unknown): HeldDialog[] {
  if (!isRecord(raw) || !Array.isArray(raw["held"])) return [];
  return raw["held"].map(parseHeldEntry).filter((h): h is HeldDialog => h !== null);
}

export function plainYesDigit(held: HeldDialog): string | null {
  const hit = held.options.find((o) => !o.persistent && o.label.trim().toLowerCase() === "yes");
  return hit?.digit ?? null;
}

export type PromptMode = "answer" | "pane";

export interface PinnedPrompt {
  sessionId: string;
  since: number;
  held: HeldDialog | null;
  mode: PromptMode;
}

export function pinnedPrompts(
  state: EmergencyState,
  held: readonly HeldDialog[],
  needsYou: (sessionId: string) => boolean,
): PinnedPrompt[] {
  const out: PinnedPrompt[] = [];
  for (const s of state.sessions) {
    const h = held.find((d) => d.sessionId === s.id) ?? null;
    if (h !== null) out.push({ sessionId: s.id, since: s.since, held: h, mode: "answer" });
    else if (needsYou(s.id)) out.push({ sessionId: s.id, since: s.since, held: null, mode: "pane" });
  }
  return out;
}
