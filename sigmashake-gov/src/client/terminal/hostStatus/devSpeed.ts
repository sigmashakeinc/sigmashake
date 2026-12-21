import {csrfHeaders} from '../../lib/csrf';
import {fetchApiResult} from '../apiResult';
import {isRecord, numOrNull} from './parseUtil';

export const DEV_SPEED_URL = '/api/terminal/dev-speed';
export const DEV_SPEED_POLL_MS = 60_000;

export interface DevSpeedTimes {
  jobs: number | null;
  waitP50Ms: number | null;
  waitP95Ms: number | null;
  runP50Ms: number | null;
  runP95Ms: number | null;
  perHour: number | null;
}

export interface DevSpeedGate extends DevSpeedTimes {
  gate: string;
  failures: number | null;
  timeouts: number | null;
  failRate: number | null;
}

export interface DevSpeedPoint {
  ts: string;
  waitP95Ms: number | null;
  runP95Ms: number | null;
  perHour: number | null;
}

export interface DevSpeed {
  available: boolean;
  reason: string;
  stale: boolean;
  ageSec: number;
  generatedAt: string;
  windowSec: number | null;
  all: DevSpeedTimes;
  gates: DevSpeedGate[];
  trend: DevSpeedPoint[];
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function parseTimes(v: unknown): DevSpeedTimes {
  const r = isRecord(v) ? v : {};
  return {
    jobs: numOrNull(r.jobs),
    waitP50Ms: numOrNull(r.waitP50Ms),
    waitP95Ms: numOrNull(r.waitP95Ms),
    runP50Ms: numOrNull(r.runP50Ms),
    runP95Ms: numOrNull(r.runP95Ms),
    perHour: numOrNull(r.perHour),
  };
}

function parseGate(v: unknown): DevSpeedGate | null {
  if (!isRecord(v) || typeof v.gate !== 'string') return null;
  return {
    ...parseTimes(v),
    gate: v.gate,
    failures: numOrNull(v.failures),
    timeouts: numOrNull(v.timeouts),
    failRate: numOrNull(v.failRate),
  };
}

function parsePoint(v: unknown): DevSpeedPoint | null {
  if (!isRecord(v)) return null;
  return {
    ts: str(v.ts),
    waitP95Ms: numOrNull(v.waitP95Ms),
    runP95Ms: numOrNull(v.runP95Ms),
    perHour: numOrNull(v.perHour),
  };
}

function list<T>(v: unknown, one: (x: unknown) => T | null): T[] {
  return Array.isArray(v)
    ? v.flatMap(x => {
        const item = one(x);
        return item === null ? [] : [item];
      })
    : [];
}

export function parseDevSpeed(raw: unknown): DevSpeed | null {
  if (!isRecord(raw)) return null;
  return {
    available: raw.available === true,
    reason: str(raw.reason),
    stale: raw.stale === true,
    ageSec: numOrNull(raw.ageSec) ?? 0,
    generatedAt: str(raw.generatedAt),
    windowSec: numOrNull(raw.windowSec),
    all: parseTimes(raw.all),
    gates: list(raw.gates, parseGate),
    trend: list(raw.trend, parsePoint),
  };
}

export async function fetchDevSpeed(
  signal?: AbortSignal,
): Promise<DevSpeed | null> {
  const result = await fetchApiResult<unknown>(
    DEV_SPEED_URL,
    {headers: {...csrfHeaders()}, signal: signal ?? null},
    (_v: unknown): _v is unknown => true,
  );
  return result.kind === 'success' ? parseDevSpeed(result.data) : null;
}
