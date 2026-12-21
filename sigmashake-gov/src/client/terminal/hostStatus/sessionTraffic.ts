import {isRecord, numOrNull} from './parseUtil';

export type TrafficLane = 'build' | 'test' | 'push';
export type TrafficState = 'queued' | 'running';
export type TrafficPhase = 'green' | 'yellow' | 'red' | 'flashing-red' | 'unknown';

export interface LaneTraffic {
  readonly lane: TrafficLane;
  readonly state: TrafficState;
  readonly place: number | null;
  readonly phase: TrafficPhase;
  readonly etaSec: number | null;
  readonly sinceSec: number;
  readonly jobs: number;
}

export interface SessionTraffic extends LaneTraffic {
  readonly lanes?: readonly LaneTraffic[];
}

export type SessionTrafficMap = ReadonlyMap<string, SessionTraffic>;

const LANES: readonly TrafficLane[] = ['build', 'test', 'push'];
const STATES: readonly TrafficState[] = ['queued', 'running'];
const PHASES: readonly TrafficPhase[] = ['green', 'yellow', 'red', 'flashing-red'];

const LANE_NAME: Readonly<Record<TrafficLane, string>> = {
  build: 'Build',
  test: 'Test',
  push: 'Push',
};

const PHASE_WORD: Readonly<Record<TrafficPhase, string | null>> = {
  green: 'green',
  yellow: 'yellow',
  red: 'red',
  'flashing-red': 'stop sign',
  unknown: null,
};

function oneOf<T extends string>(v: unknown, allowed: readonly T[]): T | null {
  return allowed.find((x) => x === v) ?? null;
}

function nonNeg(v: unknown): number | null {
  const n = numOrNull(v);
  return n !== null && n >= 0 ? n : null;
}

function parsePlace(v: unknown): number | null | undefined {
  if (v === null) return null;
  return nonNeg(v) ?? undefined;
}

function parseLane(v: unknown): LaneTraffic | null {
  if (!isRecord(v)) return null;
  const lane = oneOf(v.lane, LANES);
  const state = oneOf(v.state, STATES);
  const place = parsePlace(v.place);
  const sinceSec = nonNeg(v.sinceSec);
  const jobs = nonNeg(v.jobs);
  if (lane === null || state === null || place === undefined) return null;
  if (sinceSec === null || jobs === null) return null;
  return {
    lane,
    state,
    place,
    phase: oneOf(v.phase, PHASES) ?? 'unknown',
    etaSec: nonNeg(v.etaSec),
    sinceSec,
    jobs,
  };
}

function parseEntry(v: unknown): SessionTraffic | null {
  const top = parseLane(v);
  if (top === null || !isRecord(v) || !Array.isArray(v.lanes)) return top;
  const lanes = v.lanes.flatMap((l) => parseLane(l) ?? []);
  return lanes.length > 0 ? {...top, lanes} : top;
}

export function parseSessionTraffic(gate: unknown): SessionTrafficMap {
  const out = new Map<string, SessionTraffic>();
  if (!isRecord(gate) || !isRecord(gate.sessions)) return out;
  for (const [id, v] of Object.entries(gate.sessions)) {
    const entry = parseEntry(v);
    if (entry !== null) out.set(id, entry);
  }
  return out;
}

export function trafficMinutes(sec: number): string {
  return sec < 60 ? 'under 1 min' : `${Math.floor(sec / 60)} min`;
}

function placeText(place: number | null): string {
  return place !== null && place >= 1 ? `#${place} in line` : 'in line';
}

export function trafficStateText(t: LaneTraffic): string {
  return t.state === 'running' ? 'running' : placeText(t.place);
}

export function trafficEta(t: LaneTraffic): string | null {
  return t.state === 'queued' && typeof t.etaSec === 'number' ? trafficMinutes(t.etaSec) : null;
}

export function trafficChipText(t: LaneTraffic): string {
  const parts = [`${LANE_NAME[t.lane]} lane`];
  const word = PHASE_WORD[t.phase];
  const eta = trafficEta(t);
  if (t.state === 'running') {
    parts.push(trafficStateText(t));
    if (t.phase === 'flashing-red' && word !== null) parts.push(word);
    parts.push(trafficMinutes(t.sinceSec));
    return parts.join(' · ');
  }
  if (word !== null) parts.push(word);
  parts.push(trafficStateText(t));
  if (eta !== null) parts.push(`ETA ${eta}`);
  return parts.join(' · ');
}

export interface LaneTrafficRow {
  readonly id: string;
  readonly traffic: LaneTraffic;
}

function trafficRank(t: LaneTraffic): number {
  if (t.state === 'running') return 0;
  return t.place !== null && t.place >= 1 ? 1 : 2;
}

function compareRows(a: LaneTrafficRow, b: LaneTrafficRow): number {
  const rank = trafficRank(a.traffic) - trafficRank(b.traffic);
  if (rank !== 0) return rank;
  if (trafficRank(a.traffic) === 1) {
    const place = (a.traffic.place ?? 0) - (b.traffic.place ?? 0);
    if (place !== 0) return place;
  }
  const longer = b.traffic.sinceSec - a.traffic.sinceSec;
  return longer !== 0 ? longer : a.id.localeCompare(b.id);
}

export function laneTrafficRows(map: SessionTrafficMap, lane: TrafficLane): LaneTrafficRow[] {
  return [...map]
    .flatMap(([id, entry]) => {
      const traffic = (entry.lanes ?? [entry]).find((l) => l.lane === lane);
      return traffic === undefined ? [] : [{id, traffic}];
    })
    .sort(compareRows);
}
