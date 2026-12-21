import {csrfHeaders} from '../../lib/csrf';
import {fetchApiResult, type ApiResult} from '../apiResult';
import {describeFailure} from '../autoAccept';
import {NA, formatSeconds, gbText} from './format';
import {isRecord, numOrNull} from './parseUtil';

export const DISK_CLEANUP_URL = '/api/terminal/disk-cleanup';
export const DISK_CLEAN_NOW_URL = '/api/terminal/disk-cleanup/clean-now';
export const CLEANUP_SCHEDULE_TEXT =
  'A check runs every 5 minutes. The engine runs the full routine pass about ' +
  'every 60 minutes, or an emergency pass when a volume is below its free-space floor.';
export const DISK_CLEANUP_POLL_MS = 60_000;
export const DISK_CLEANUP_PANEL_POLL_MS = 10_000;
export const DISK_CLEANUP_PANEL_MAX_POLL_MS = 120_000;
const TIMEOUT_MS = 10_000;

export interface DiskCleanupRun {
  at: string;
  mode: string;
  freedBytes: number | null;
  removed: number | null;
  archived: number | null;
  kept: number | null;
  errors: number | null;
  durationMs: number | null;
  freedByClass: Record<string, number> | null;
}

export interface DiskCleanupStatus {
  enabled: boolean;
  supported: boolean;
  running: boolean;
  version: string;
  lastRun: DiskCleanupRun | null;
  nextRunAt: string | null;
  lowSpace: boolean;
  suggest: boolean;
  worktrees: number | null;
}

export type DiskCleanNow = {ok: true} | {ok: false; message: string};

export type DiskCleanupPut =
  | {ok: true; status: DiskCleanupStatus}
  | {ok: false; message: string};

export interface DiskCleanupApi {
  fetch: (signal?: AbortSignal) => Promise<DiskCleanupStatus | null>;
  put: (enabled: boolean) => Promise<DiskCleanupPut>;
  cleanNow: () => Promise<DiskCleanNow>;
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function strOrNull(v: unknown): string | null {
  return typeof v === 'string' ? v : null;
}

function parseByClass(v: unknown): Record<string, number> | null {
  if (!isRecord(v)) return null;
  const out: Record<string, number> = {};
  for (const [name, bytes] of Object.entries(v)) {
    const n = numOrNull(bytes);
    if (n !== null) out[name] = n;
  }
  return out;
}

function parseRun(v: unknown): DiskCleanupRun | null {
  if (!isRecord(v) || typeof v.at !== 'string') return null;
  return {
    at: v.at,
    mode: str(v.mode),
    freedBytes: numOrNull(v.freedBytes),
    removed: numOrNull(v.removed),
    archived: numOrNull(v.archived),
    kept: numOrNull(v.kept),
    errors: numOrNull(v.errors),
    durationMs: numOrNull(v.durationMs),
    freedByClass: parseByClass(v.freedByClass),
  };
}

export function parseDiskCleanup(v: unknown): DiskCleanupStatus | null {
  if (
    !isRecord(v) ||
    typeof v.enabled !== 'boolean' ||
    typeof v.supported !== 'boolean'
  ) {
    return null;
  }
  return {
    enabled: v.enabled,
    supported: v.supported,
    running: v.running === true,
    version: str(v.version),
    lastRun: parseRun(v.lastRun),
    nextRunAt: strOrNull(v.nextRunAt),
    lowSpace: v.lowSpace === true,
    suggest: v.suggest === true,
    worktrees: numOrNull(v.worktrees),
  };
}

const isAny = (_v: unknown): _v is unknown => true;

function parseResult(result: ApiResult<unknown>): DiskCleanupStatus | null {
  return result.kind === 'success' ? parseDiskCleanup(result.data) : null;
}

export async function fetchDiskCleanup(
  signal?: AbortSignal,
): Promise<DiskCleanupStatus | null> {
  const result = await fetchApiResult<unknown>(
    DISK_CLEANUP_URL,
    {
      headers: {...csrfHeaders()},
      signal: signal ?? AbortSignal.timeout(TIMEOUT_MS),
    },
    isAny,
  );
  return parseResult(result);
}

export function putFailureText(result: ApiResult<unknown>): string {
  if (result.kind === 'http') {
    if (result.code === 'unsupported') return 'not supported on this system';
    if (result.status === 400) return 'the daemon refused the request';
  }
  return describeFailure(result) || 'request failed';
}

export async function putDiskCleanup(enabled: boolean): Promise<DiskCleanupPut> {
  const result = await fetchApiResult<unknown>(
    DISK_CLEANUP_URL,
    {
      method: 'PUT',
      headers: {'Content-Type': 'application/json', ...csrfHeaders()},
      body: JSON.stringify({enabled}),
      signal: AbortSignal.timeout(TIMEOUT_MS),
    },
    isAny,
  );
  const status = parseResult(result);
  if (status !== null) return {ok: true, status};
  if (result.kind === 'success') {
    return {ok: false, message: 'unexpected response from the daemon'};
  }
  return {ok: false, message: putFailureText(result)};
}

export function cleanNowFailureText(result: ApiResult<unknown>): string {
  if (result.kind === 'http') {
    if ((result.status === 409 || result.status === 503) && result.message) {
      return result.message;
    }
  }
  return describeFailure(result) || 'request failed';
}

export async function cleanNowDiskCleanup(): Promise<DiskCleanNow> {
  const result = await fetchApiResult<unknown>(
    DISK_CLEAN_NOW_URL,
    {
      method: 'POST',
      headers: {...csrfHeaders()},
      signal: AbortSignal.timeout(TIMEOUT_MS),
    },
    isAny,
  );
  if (result.kind === 'success') return {ok: true};
  return {ok: false, message: cleanNowFailureText(result)};
}

export const realDiskCleanupApi: DiskCleanupApi = {
  fetch: fetchDiskCleanup,
  put: putDiskCleanup,
  cleanNow: cleanNowDiskCleanup,
};

export function cleanupUsable(s: DiskCleanupStatus): boolean {
  return s.supported;
}

export function cleanupSuggested(s: DiskCleanupStatus | null | undefined): boolean {
  return s !== null && s !== undefined && s.suggest && !s.enabled && cleanupUsable(s);
}

export function freedText(bytes: number | null): string {
  if (bytes === null) return NA;
  if (bytes < 1e8) return `${(Math.max(0, bytes) / 1e6).toFixed(1)} MB`;
  return `${gbText(bytes)} GB`;
}

export function classFreedText(by: Record<string, number> | null): string {
  if (by === null) return NA;
  const names = Object.keys(by).sort();
  if (names.length === 0) return 'none';
  return names.map(n => `${n} ${freedText(by[n] ?? null)}`).join(', ');
}

export function agoText(at: string | null, now: number): string {
  const t = at === null ? Number.NaN : Date.parse(at);
  if (!Number.isFinite(t)) return NA;
  return `${formatSeconds(Math.max(0, (now - t) / 1000))} ago`;
}

export function untilText(at: string | null, now: number): string {
  const t = at === null ? Number.NaN : Date.parse(at);
  if (!Number.isFinite(t)) return NA;
  return t <= now ? 'due now' : `in ${formatSeconds((t - now) / 1000)}`;
}
