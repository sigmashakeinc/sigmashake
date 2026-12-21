import {NA} from './format';
import {isRecord, numOrNull} from './parseUtil';

export const SCION_SCHEMA_PREFIX = 'scion.status.';
export const SCION_PLUGIN_HREF = '/plugins/sigmashake-scion/';
export const SCION_RECENT_SHOWN = 10;
const ERR_SHOWN = 60;

export type ScionHealth = 'ok' | 'degraded' | 'down';
export type ScionLevel = 'ok' | 'warn' | 'crit' | 'off';

export interface ScionDaemon {
  up: boolean | null;
  addr: string;
  version: string;
}

export interface ScionQueue {
  depth: number | null;
  oldestWaitS: number | null;
}

export interface ScionActive {
  change: string;
  phase: string;
  since: string;
  elapsedS: number | null;
  pid: number | null;
}

export interface ScionRecent {
  change: string;
  result: string;
  exit: number | null;
  end: string;
  totalMs: number | null;
  err: string;
}

export interface ScionWindow {
  hours: number | null;
  landed: number | null;
  failed: number | null;
  deferred: number | null;
  conflict: number | null;
  p50Ms: number | null;
  p95Ms: number | null;
}

export interface ScionStatus {
  generatedAt: string;
  host: string;
  health: ScionHealth;
  reasons: string[];
  daemon: ScionDaemon;
  queue: ScionQueue;
  active: ScionActive[];
  recent: ScionRecent[];
  window: ScionWindow;
  lastFailure: ScionRecent | null;
}

export type ScionView =
  | {available: false; reason: string}
  | {available: true; status: ScionStatus};

export interface ScionChipText {
  value: string;
  level: ScionLevel;
  aria: string;
  title: string;
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function bool(v: unknown): boolean | null {
  return typeof v === 'boolean' ? v : null;
}

function strList(v: unknown): string[] {
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
}

function list<T>(v: unknown, one: (x: unknown) => T | null): T[] {
  return Array.isArray(v)
    ? v.flatMap(x => {
        const item = one(x);
        return item === null ? [] : [item];
      })
    : [];
}

function parseHealth(v: unknown): ScionHealth | null {
  return v === 'ok' || v === 'degraded' || v === 'down' ? v : null;
}

function parseActive(v: unknown): ScionActive | null {
  if (!isRecord(v) || typeof v.change !== 'string') return null;
  return {
    change: v.change,
    phase: str(v.phase),
    since: str(v.since),
    elapsedS: numOrNull(v.elapsed_s),
    pid: numOrNull(v.pid),
  };
}

function parseRecent(v: unknown): ScionRecent | null {
  if (!isRecord(v) || typeof v.change !== 'string' || typeof v.result !== 'string') return null;
  return {
    change: v.change,
    result: v.result,
    exit: numOrNull(v.exit),
    end: str(v.end),
    totalMs: numOrNull(v.total_ms),
    err: str(v.err),
  };
}

function parseDaemon(v: Record<string, unknown>): ScionDaemon {
  return {up: bool(v.up), addr: str(v.addr), version: str(v.version)};
}

function parseQueue(v: Record<string, unknown>): ScionQueue {
  return {depth: numOrNull(v.depth), oldestWaitS: numOrNull(v.oldest_wait_s)};
}

function parseWindow(v: Record<string, unknown>): ScionWindow {
  return {
    hours: numOrNull(v.hours),
    landed: numOrNull(v.landed),
    failed: numOrNull(v.failed),
    deferred: numOrNull(v.deferred),
    conflict: numOrNull(v.conflict),
    p50Ms: numOrNull(v.p50_ms),
    p95Ms: numOrNull(v.p95_ms),
  };
}

function parseStatus(raw: unknown): ScionStatus | null {
  if (!isRecord(raw) || typeof raw.schema !== 'string' || !raw.schema.startsWith(SCION_SCHEMA_PREFIX)) return null;
  const health = parseHealth(raw.health);
  const daemon = raw.daemon;
  const queue = raw.queue;
  const windowRec = raw.window;
  if (health === null || !isRecord(daemon) || !isRecord(queue) || !isRecord(windowRec)) {
    return null;
  }
  return {
    generatedAt: str(raw.generated_at),
    host: str(raw.host),
    health,
    reasons: strList(raw.reasons),
    daemon: parseDaemon(daemon),
    queue: parseQueue(queue),
    active: list(raw.active, parseActive),
    recent: list(raw.recent, parseRecent),
    window: parseWindow(windowRec),
    lastFailure: parseRecent(raw.last_failure),
  };
}

export function parseScion(raw: unknown): ScionView | null {
  if (!isRecord(raw)) return null;
  if (raw.available === false) return {available: false, reason: str(raw.reason)};
  if (raw.available !== true) return null;
  const status = parseStatus(raw.status);
  return status === null ? null : {available: true, status};
}

export function healthWord(h: ScionHealth): string {
  return {ok: 'healthy', degraded: 'degraded', down: 'down'}[h];
}

const RESULT: Record<string, {glyph: string; word: string}> = {
  landed: {glyph: '✓', word: 'landed'},
  conflict: {glyph: '⚠', word: 'conflict'},
  verify_failed: {glyph: '✕', word: 'verify failed'},
  deferred: {glyph: '⏸', word: 'deferred'},
  failed: {glyph: '✕', word: 'failed'},
};

export function resultGlyph(result: string): string {
  return RESULT[result]?.glyph ?? '•';
}

export function resultWord(result: string): string {
  return RESULT[result]?.word ?? result;
}

export function mmss(sec: number | null): string {
  if (sec === null) return NA;
  const s = Math.max(0, Math.floor(sec));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

export function secText(ms: number | null): string {
  return ms === null ? NA : `${(ms / 1000).toFixed(1)} s`;
}

export function truncateErr(text: string): string {
  return text.length > ERR_SHOWN ? `${text.slice(0, ERR_SHOWN - 1)}…` : text;
}

export function oldestActive(active: readonly ScionActive[]): ScionActive | null {
  let best: ScionActive | null = null;
  for (const a of active) {
    if (best === null || (a.elapsedS ?? -1) > (best.elapsedS ?? -1)) best = a;
  }
  return best;
}

function failureCount(w: ScionWindow): number {
  return (w.failed ?? 0) + (w.conflict ?? 0);
}

function hoursWords(h: number | null): string {
  if (h === null) return '';
  return h === 1 ? ' in 1 hour' : ` in ${h} hours`;
}

const OFF_LEVEL: ScionLevel = 'off';

function offChip(value: string, aria: string, title: string): ScionChipText {
  return {value, level: OFF_LEVEL, aria, title};
}

function levelOf(h: ScionHealth): ScionLevel {
  if (h === 'ok') return 'ok';
  return h === 'degraded' ? 'warn' : 'crit';
}

function activeValue(s: ScionStatus, oldest: ScionActive): string {
  const phase = oldest.phase === '' ? 'landing' : oldest.phase;
  return `⇡${s.active.length} ${phase} ${mmss(oldest.elapsedS)}`;
}

function failureValue(w: ScionWindow, failures: number): string {
  return w.hours === null ? `✕${failures}` : `✕${failures}/${w.hours}h`;
}

function chipValue(s: ScionStatus, oldest: ScionActive | null, depth: number, failures: number): string {
  const parts: string[] = [];
  if (oldest !== null) parts.push(activeValue(s, oldest));
  if (depth > 0) parts.push(`q${depth}`);
  if (failures > 0) parts.push(failureValue(s.window, failures));
  if (parts.length > 0) return parts.join(' · ');
  return s.health === 'ok' ? 'idle' : healthWord(s.health);
}

function minutesWords(elapsedS: number | null): string {
  if (elapsedS === null) return '';
  if (elapsedS < 60) return ' for under a minute';
  const m = Math.floor(elapsedS / 60);
  return ` for ${m} ${m === 1 ? 'minute' : 'minutes'}`;
}

function activeWords(s: ScionStatus, oldest: ScionActive): string {
  const n = s.active.length;
  const phase = oldest.phase === '' ? 'running' : oldest.phase;
  const minutes = minutesWords(oldest.elapsedS);
  return n === 1 ? `1 land ${phase}${minutes}` : `${n} lands in progress, oldest ${phase}${minutes}`;
}

function failureWords(w: ScionWindow, failures: number): string {
  return `${failures} ${failures === 1 ? 'failure' : 'failures'}${hoursWords(w.hours)}`;
}

function chipWords(s: ScionStatus, oldest: ScionActive | null, depth: number, failures: number): string[] {
  const words: string[] = [healthWord(s.health)];
  if (oldest !== null) words.push(activeWords(s, oldest));
  if (depth > 0) words.push(`${depth} queued`);
  if (failures > 0) words.push(failureWords(s.window, failures));
  if (oldest === null && depth === 0 && failures === 0) words.push('idle');
  return words;
}

export function scionPendingChipText(): ScionChipText {
  return offChip('—', 'scion: status pending', 'scion: status pending');
}

export function scionChipText(view: ScionView | null): ScionChipText {
  if (view === null) return offChip('—', 'scion: request failed', 'scion: request failed');
  if (view.available === false) {
    const reason = view.reason === '' ? 'no reason given' : view.reason;
    return offChip('—', `scion: unavailable, ${reason}`, reason);
  }
  const s = view.status;
  const oldest = oldestActive(s.active);
  const depth = s.queue.depth ?? 0;
  const failures = failureCount(s.window);
  const aria = `scion: ${chipWords(s, oldest, depth, failures).join(', ')}`;
  const title = s.reasons.length > 0 ? `${aria}. ${s.reasons.join('; ')}` : aria;
  return {value: chipValue(s, oldest, depth, failures), level: levelOf(s.health), aria, title};
}
