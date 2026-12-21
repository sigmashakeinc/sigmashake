import {Fragment, type ReactElement, type ReactNode, useSyncExternalStore} from 'react';
import {csrfHeaders} from '../lib/csrf';
import {fetchApiResult} from './apiResult';
import {browserDeps} from './emergency';
import {ChipDisclosure} from './hostStatus/ChipDisclosure';
import {DiskPanel, type DiskVolume} from './hostStatus/DiskPanel';
import {
  DISK_CLEANUP_POLL_MS,
  cleanupSuggested,
  fetchDiskCleanup,
  type DiskCleanupStatus,
} from './hostStatus/diskCleanup';
import {
  DEV_SPEED_NO_DATA,
  DevSpeedPanel,
} from './hostStatus/DevSpeedPanel';
import {
  DEV_SPEED_POLL_MS,
  fetchDevSpeed,
  type DevSpeed,
} from './hostStatus/devSpeed';
import {formatMs, formatSeconds, formatWindow, gbText, pctText} from './hostStatus/format';
import {
  GateSessionsNamed,
  parseGateSessions,
  type GateSession,
  type GateSessionsGroup,
} from './hostStatus/GateSessionsPanel';
import {createHostStatusStore, type HostStatusStore} from './hostStatus/hostStatusStore';
import {isRecord, num, numOrNull} from './hostStatus/parseUtil';
import {lanePanelLabel} from './hostStatus/LaneTrafficPanel';
import {LaneTrafficNamed} from './hostStatus/LaneTrafficNamed';
import {LiveTestSlotsControl} from './hostStatus/LiveTestSlotsControl';
import {NO_SESSION_NAMES, type SessionNames} from './hostStatus/sessionNames';
import {
  parseSessionTraffic,
  type SessionTrafficMap,
  type TrafficLane,
} from './hostStatus/sessionTraffic';
import {ScionPanel} from './hostStatus/ScionPanel';
import {
  parseScion,
  scionChipText,
  scionPendingChipText,
  type ScionView,
} from './hostStatus/scion';
import {usePolled} from './hostStatus/usePolled';
import {WorktreesPanel} from './hostStatus/WorktreesPanel';
import {
  WORKTREES_POLL_MS,
  dirName,
  fetchWorktrees,
  fullestLinked,
  fullestRepo,
  worktreesLevel,
  worktreesValue,
  type WorktreesView,
} from './hostStatus/worktrees';
import type {WindowListPosition} from './keymap/types';

export const HOST_STATUS_URL = '/api/terminal/host-status';
export const HOST_STATUS_POLL_MS = 5_000;

export type RoadLane = 'build' | 'test' | 'push' | 'light';
export type SignalPhase = 'green' | 'yellow' | 'red' | 'flashing-red';
export type LaneMovement = 'through' | 'protected-left' | 'right-on-red';
export type LaneAdvice =
  | 'go'
  | 'prepare-to-stop'
  | 'stop'
  | 'stop-then-go-in-turn'
  | 'turn-on-red-after-stop';

export interface LaneSignal {
  lane: RoadLane;
  movement: LaneMovement;
  phase: SignalPhase;
  advice: LaneAdvice;
  sinceMs: number;
  free: number | null;
  slots: number | null;
  reason: string;
}

export interface Crosswalk {
  signal: 'walk' | 'dont-walk' | 'unknown';
  reason: string;
}

export interface HoldingStack {
  lane: RoadLane;
  count: number;
  nextEtaSec: number | null;
}

export interface RoadState {
  version: 1;
  generatedAtMs: number;
  control: 'signal' | 'all-way-stop';
  lanes: LaneSignal[];
  crosswalk: Crosswalk;
  holding: HoldingStack[];
}

export interface HostGate {
  inUse: number;
  effectiveSlots: number | null;
  slots: number;
  queued: number;
  holder: string;
  gatePresent: boolean;
  gateNote: string;
  stale: boolean;
  ageSec: number;
  sessions: GateSession[];
  road?: RoadState;
}

export interface HostGpu {
  name: string;
  utilPct: number;
  memUsedPct: number | null;
  powerW: number | null;
  tempC: number | null;
}

export interface HostVitals {
  cpuPct: number;
  cpuStale: boolean;
  memPct: number;
  swapPct: number;
  gpu: HostGpu | null;
}

export interface HostDisk {
  usedPct: number;
  freeBytes: number;
  totalBytes: number;
  path: string;
  stale: boolean;
  volumes: {
    path: string;
    usedPct: number;
    freeBytes: number;
    totalBytes: number;
  }[];
}

export interface HostStatus {
  build: HostGate | null;
  test: HostGate | null;
  push: HostGate | null;
  vitals: HostVitals | null;
  disk: HostDisk | null;
  road?: RoadState;
  sessionTraffic?: SessionTrafficMap;
  scion?: ScionView;
}

export type HostLevel = 'ok' | 'warn' | 'crit' | 'off';

function parseGate(v: unknown): HostGate | null {
  if (!isRecord(v)) return null;
  const road = parseRoad(v.road);
  return {
    inUse: num(v.inUse),
    effectiveSlots:
      typeof v.effectiveSlots === 'number' && Number.isFinite(v.effectiveSlots)
        ? v.effectiveSlots
        : null,
    slots: num(v.slots),
    queued: num(v.queued),
    holder: typeof v.holder === 'string' ? v.holder : '',
    gatePresent: v.gatePresent !== false,
    gateNote: typeof v.gateNote === 'string' ? v.gateNote : '',
    stale: v.stale === true,
    ageSec: num(v.ageSec),
    sessions: parseGateSessions(v.sessions),
    ...(road === undefined ? {} : {road}),
  };
}

const ROAD_LANES: readonly RoadLane[] = ['build', 'test', 'push', 'light'];
const SIGNAL_PHASES: readonly SignalPhase[] = [
  'green',
  'yellow',
  'red',
  'flashing-red',
];
const LANE_MOVEMENTS: readonly LaneMovement[] = [
  'through',
  'protected-left',
  'right-on-red',
];
const LANE_ADVICES: readonly LaneAdvice[] = [
  'go',
  'prepare-to-stop',
  'stop',
  'stop-then-go-in-turn',
  'turn-on-red-after-stop',
];
const CROSSWALK_SIGNALS: readonly Crosswalk['signal'][] = [
  'walk',
  'dont-walk',
  'unknown',
];
const ROAD_CONTROLS: readonly RoadState['control'][] = [
  'signal',
  'all-way-stop',
];
function oneOf<T extends string>(v: unknown, allowed: readonly T[]): T | null {
  return allowed.find(a => a === v) ?? null;
}

function parseLane(v: unknown): LaneSignal | null {
  if (!isRecord(v)) return null;
  const lane = oneOf(v.lane, ROAD_LANES);
  const movement = oneOf(v.movement, LANE_MOVEMENTS);
  const phase = oneOf(v.phase, SIGNAL_PHASES);
  const advice = oneOf(v.advice, LANE_ADVICES);
  const sinceMs = numOrNull(v.sinceMs);
  const reason = v.reason;
  if (
    lane === null ||
    movement === null ||
    phase === null ||
    advice === null ||
    sinceMs === null ||
    typeof reason !== 'string'
  )
    return null;
  return {
    lane,
    movement,
    phase,
    advice,
    sinceMs,
    free: numOrNull(v.free),
    slots: numOrNull(v.slots),
    reason,
  };
}

function parseCrosswalk(v: unknown): Crosswalk | null {
  if (!isRecord(v)) return null;
  const signal = oneOf(v.signal, CROSSWALK_SIGNALS);
  if (signal === null || typeof v.reason !== 'string') return null;
  return {signal, reason: v.reason};
}

function parseHolding(v: unknown): HoldingStack | null {
  if (!isRecord(v)) return null;
  const lane = oneOf(v.lane, ROAD_LANES);
  const count = numOrNull(v.count);
  if (lane === null || count === null) return null;
  return {lane, count, nextEtaSec: numOrNull(v.nextEtaSec)};
}

function parseEach<T>(v: unknown, parse: (x: unknown) => T | null): T[] {
  if (!Array.isArray(v)) return [];
  return v.flatMap(x => {
    const item = parse(x);
    return item === null ? [] : [item];
  });
}

export function parseRoad(v: unknown): RoadState | undefined {
  if (!isRecord(v) || v.version !== 1) return undefined;
  const generatedAtMs = numOrNull(v.generatedAtMs);
  const control = oneOf(v.control, ROAD_CONTROLS);
  const crosswalk = parseCrosswalk(v.crosswalk);
  const lanes = parseEach(v.lanes, parseLane);
  if (generatedAtMs === null || control === null || crosswalk === null)
    return undefined;
  if (!ROAD_LANES.every(l => lanes.some(x => x.lane === l))) return undefined;
  return {
    version: 1,
    generatedAtMs,
    control,
    lanes,
    crosswalk,
    holding: parseEach(v.holding, parseHolding),
  };
}

function parseGpu(v: unknown): HostGpu | null {
  if (!isRecord(v)) return null;
  return {
    name: typeof v.name === 'string' ? v.name : '',
    utilPct: num(v.utilPct),
    memUsedPct: numOrNull(v.memUsedPct),
    powerW: numOrNull(v.powerW),
    tempC: numOrNull(v.tempC),
  };
}

function parseVitals(v: unknown): HostVitals | null {
  if (!isRecord(v)) return null;
  return {
    cpuPct: num(v.cpuPct),
    cpuStale: v.cpuStale === true,
    memPct: num(v.memPct),
    swapPct: num(v.swapPct),
    gpu: parseGpu(v.gpu),
  };
}

function parseVolume(v: unknown): HostDisk['volumes'][number] | null {
  if (!isRecord(v)) return null;
  const usedPct = numOrNull(v.usedPct);
  const freeBytes = numOrNull(v.freeBytes);
  const totalBytes = numOrNull(v.totalBytes);
  if (usedPct === null || freeBytes === null || totalBytes === null)
    return null;
  return {
    path: typeof v.path === 'string' ? v.path : '',
    usedPct,
    freeBytes,
    totalBytes,
  };
}

function parseDisk(v: unknown): HostDisk | null {
  if (!isRecord(v)) return null;
  const usedPct = numOrNull(v.usedPct);
  if (usedPct === null) return null;
  const volumes = Array.isArray(v.volumes) ? v.volumes : [];
  return {
    usedPct,
    freeBytes: num(v.freeBytes),
    totalBytes: num(v.totalBytes),
    path: typeof v.path === 'string' ? v.path : '',
    stale: v.stale === true,
    volumes: volumes.flatMap(x => {
      const vol = parseVolume(x);
      return vol === null ? [] : [vol];
    }),
  };
}

export function parseHostStatus(raw: unknown): HostStatus | null {
  if (!isRecord(raw)) return null;
  const road = parseRoad(raw.road);
  const scion = parseScion(raw.scion);
  return {
    build: parseGate(raw.build),
    test: parseGate(raw.test),
    push: parseGate(raw.push),
    vitals: parseVitals(raw.vitals),
    disk: parseDisk(raw.disk),
    ...(road === undefined ? {} : {road}),
    ...(scion === null ? {} : {scion}),
    sessionTraffic: parseSessionTraffic(raw.gate),
  };
}

export function gateLevel(g: HostGate | null): HostLevel {
  if (g === null) return 'off';
  if (
    g.effectiveSlots !== null &&
    g.inUse >= g.effectiveSlots &&
    g.inUse > 0 &&
    g.queued > 0
  )
    return 'crit';
  return g.inUse > 0 ? 'warn' : 'ok';
}

const GATE_WORD: Record<HostLevel, string> = {
  ok: 'idle',
  warn: 'busy',
  crit: 'saturated',
  off: 'offline',
};

export type GateLamp = 'red' | 'green' | 'none';

export function gateLamp(g: HostGate | null | undefined): GateLamp {
  if (g === null || g === undefined || g.effectiveSlots === null) return 'none';
  return g.inUse < g.effectiveSlots ? 'green' : 'red';
}

export function loadLevel(
  pct: number | null,
  warnAt = 70,
  critAt = 85,
): HostLevel {
  if (pct === null) return 'off';
  if (pct >= critAt) return 'crit';
  return pct >= warnAt ? 'warn' : 'ok';
}

export function diskLevel(pct: number | null): HostLevel {
  return loadLevel(pct, 85, 95);
}

const LOAD_WORD: Record<HostLevel, string> = {
  ok: 'normal',
  warn: 'high',
  crit: 'very high',
  off: 'offline',
};

function TrafficPill({lamp}: {lamp: GateLamp}): ReactElement {
  return (
    <span className="host-status-pill" aria-hidden="true">
      <span
        className="host-status-lamp host-status-lamp--red"
        data-lit={lamp === 'red'}
      />
      <span
        className="host-status-lamp host-status-lamp--green"
        data-lit={lamp === 'green'}
      />
    </span>
  );
}

function Chip(props: {
  metric: string;
  level: HostLevel | 'info';
  label: string;
  value: string;
  title: string;
  aria: string;
  lamp?: GateLamp;
  panel?: {label: string; body: ReactNode};
  attention?: boolean;
  signal?: ReactElement | undefined;
}): ReactElement {
  const content = (
    <>
      {props.lamp === undefined ? null : <TrafficPill lamp={props.lamp} />}
      <span className="host-status-label">{props.label}</span>
      <strong className="host-status-value">{props.value}</strong>
      {props.signal ?? null}
      {props.attention === true ? (
        <span className="host-status-attention" aria-hidden="true">
          !
        </span>
      ) : null}
    </>
  );
  if (props.panel !== undefined) {
    return (
      <ChipDisclosure
        metric={props.metric}
        level={props.level}
        aria={props.aria}
        title={props.title}
        panelLabel={props.panel.label}
        chip={content}
        {...(props.lamp === undefined ? {} : {className: 'host-status-chip--gate'})}
      >
        {props.panel.body}
      </ChipDisclosure>
    );
  }
  return (
    <span
      className={`ghostmux-header-chip host-status-chip${props.lamp === undefined ? '' : ' host-status-chip--gate'}`}
      data-metric={props.metric}
      data-level={props.level}
      role="img"
      aria-label={props.aria}
      title={props.title}
    >
      {content}
    </span>
  );
}

function lanePhase(road: RoadState, l: LaneSignal): SignalPhase {
  return road.control === 'all-way-stop' ? 'flashing-red' : l.phase;
}

function laneAdvice(road: RoadState, l: LaneSignal): LaneAdvice {
  return road.control === 'all-way-stop' ? 'stop-then-go-in-turn' : l.advice;
}

export function roadText(road: RoadState, lane?: RoadLane): string {
  const own = (l: {lane: RoadLane}): boolean =>
    lane === undefined || l.lane === lane;
  const lines = road.lanes.filter(own).map(
    l =>
      `${l.lane}: ${[lanePhase(road, l), laneAdvice(road, l), l.reason].filter(s => s !== '').join(', ')}`,
  );
  if (road.control === 'all-way-stop')
    lines.push('All-way stop. Every lane stops. First come, first served.');
  if (road.crosswalk.signal === 'walk' && (lane === undefined || lane === 'light'))
    lines.push('WALK: on air');
  const first = road.holding.find(own);
  if (first !== undefined)
    lines.push(
      `${first.count} holding, next in ${formatSeconds(first.nextEtaSec)}`,
    );
  return lines.join('\n');
}

function withRoad(
  text: string,
  road: RoadState | undefined,
  lane: RoadLane,
): string {
  return road === undefined ? text : `${text}\n${roadText(road, lane)}`;
}

const MOVEMENT_GLYPH: Record<LaneMovement, string | null> = {
  through: null,
  'protected-left': '←',
  'right-on-red': '↱',
};

function RoadSignal({
  road,
  lane,
}: {
  road: RoadState;
  lane: RoadLane;
}): ReactElement {
  return (
    <span className="host-status-road">
      {road.lanes.filter(l => l.lane === lane).map(l => {
        const glyph = MOVEMENT_GLYPH[l.movement];
        const phase = lanePhase(road, l);
        return (
          <span key={l.lane} className="host-status-road-lane">
            <span
              className={`host-status-road-lamp host-status-road-lamp--${phase}`}
              data-lane={l.lane}
              data-phase={phase}
              aria-hidden="true"
            />
            {glyph === null ? null : (
              <span className="host-status-road-glyph" aria-hidden="true">
                {glyph}
              </span>
            )}
          </span>
        );
      })}
      {road.control === 'all-way-stop' ? (
        <span className="host-status-road-stop" aria-hidden="true">
          STOP
        </span>
      ) : null}
      {road.crosswalk.signal === 'walk' && lane === 'light' ? (
        <span
          className="host-status-road-walk"
          title="WALK: on air"
          aria-hidden="true"
        >
          <svg
            viewBox="0 0 10 12"
            width="8"
            height="10"
            focusable="false"
            aria-hidden="true"
          >
            <circle cx="5" cy="2" r="1.6" fill="currentColor" />
            <path
              d="M5 4.5v3M5 5.5 2.5 4M5 5.5 7.5 7M5 7.5 3 11M5 7.5 7 11"
              stroke="currentColor"
              strokeWidth="1.3"
              strokeLinecap="round"
              fill="none"
            />
          </svg>
        </span>
      ) : null}
    </span>
  );
}

function slotsInUseText(g: HostGate): string {
  return g.effectiveSlots === null
    ? `${g.inUse} of ${g.slots} slots in use (effective slots unknown)`
    : `${g.inUse} of ${g.effectiveSlots} slots in use (${g.slots} total)`;
}

interface GateChipBase {
  metric: string;
  label: string;
  lane: RoadLane;
  lanePanel: {label: string; body: ReactNode};
}

function gateLoadingChip({metric, label}: GateChipBase): ReactElement {
  return (
    <Chip
      metric={metric}
      level="off"
      label={label}
      value="…"
      title={`${label} gate: loading`}
      aria={`${label} gate: loading`}
      lamp="none"
    />
  );
}

function gateOfflineChip({metric, label, lanePanel}: GateChipBase): ReactElement {
  return (
    <Chip
      metric={metric}
      level={gateLevel(null)}
      label={label}
      value="offline"
      title={`${label} gate: offline`}
      aria={`${label} gate: offline`}
      lamp="none"
      panel={lanePanel}
    />
  );
}

function gateParts(g: HostGate): {inUse: string; counts: string; holder: string} {
  return {
    inUse: slotsInUseText(g),
    counts: `${g.inUse}/${g.effectiveSlots ?? g.slots}${g.queued > 0 ? ` +${g.queued}` : ''}`,
    holder: g.holder === '' ? '' : `. Holder: ${g.holder}`,
  };
}

function gateStaleChip(
  base: GateChipBase,
  g: HostGate,
  road: RoadState | undefined,
  signal: ReactElement | undefined,
): ReactElement {
  const {metric, label, lane, lanePanel} = base;
  const {inUse, counts, holder} = gateParts(g);
  const age = formatSeconds(g.ageSec);
  const staleText = `${label} gate: stale, last good value from ${age} ago and not live. ${inUse}, ${g.queued} waiting${holder}`;
  return (
    <Chip
      metric={metric}
      level="off"
      label={label}
      value={`${counts} stale ${age}`}
      title={withRoad(staleText, road, lane)}
      aria={withRoad(staleText, road, lane)}
      lamp="none"
      signal={signal}
      panel={lanePanel}
    />
  );
}

function gateLiveChip(
  base: GateChipBase,
  g: HostGate,
  road: RoadState | undefined,
  signal: ReactElement | undefined,
): ReactElement {
  const {metric, label, lane, lanePanel} = base;
  const {inUse, counts, holder} = gateParts(g);
  const level = gateLevel(g);
  const chipLevel: HostLevel = g.effectiveSlots === null ? 'off' : level;
  const text = `${label} gate: ${GATE_WORD[level]}. ${inUse}, ${g.queued} waiting${holder}`;
  return (
    <Chip
      metric={metric}
      level={chipLevel}
      label={label}
      value={counts}
      title={withRoad(text, road, lane)}
      aria={withRoad(text, road, lane)}
      lamp={gateLamp(g)}
      signal={signal}
      panel={lanePanel}
    />
  );
}

function gateChip(
  label: string,
  lane: RoadLane,
  g: HostGate | null | undefined,
  top: RoadState | undefined,
  shared: RoadState | undefined,
  lanePanel: {label: string; body: ReactNode},
): ReactElement {
  const base: GateChipBase = {metric: `gate-${label.toLowerCase()}`, label, lane, lanePanel};
  if (g === undefined) return gateLoadingChip(base);
  if (g === null) return gateOfflineChip(base);
  const road = g.stale ? g.road : (top ?? g.road ?? shared);
  const signal = road && <RoadSignal road={road} lane={lane} />;
  return g.stale ? gateStaleChip(base, g, road, signal) : gateLiveChip(base, g, road, signal);
}

function joinDetail(head: string, detail: string): string {
  if (detail === '') return head;
  return `${head}${detail.includes('\n') ? '\n' : '. '}${detail}`;
}

function withAttention(text: string, attention: string | undefined): string {
  return attention === undefined ? text : `${text}\n${attention}`;
}

function loadChip(
  metric: string,
  label: string,
  pct: number | null | 'n/a' | undefined,
  detail: string,
  stale = false,
  levelOf: (pct: number | null) => HostLevel = loadLevel,
  panel?: {label: string; body: ReactNode},
  attention?: string,
): ReactElement {
  if (pct === 'n/a') {
    const text = `${label}: not available on this host`;
    return (
      <Chip
        metric={metric}
        level="off"
        label={label}
        value="n/a"
        title={text}
        aria={text}
      />
    );
  }
  if (pct === undefined) {
    return (
      <Chip
        metric={metric}
        level="off"
        label={label}
        value="…"
        title={`${label}: loading`}
        aria={`${label}: loading`}
      />
    );
  }
  const level = levelOf(pct);
  if (pct === null) {
    return (
      <Chip
        metric={metric}
        level={level}
        label={label}
        value="offline"
        title={`${label}: offline`}
        aria={`${label}: offline`}
      />
    );
  }
  if (stale) {
    const text = withAttention(
      joinDetail(
        `${label} ${pctText(pct)}: stale, last good value and not live`,
        detail,
      ),
      attention,
    );
    return (
      <Chip
        metric={metric}
        level="off"
        label={label}
        value={`${pctText(pct)} stale`}
        title={text}
        aria={text}
        attention={attention !== undefined}
        {...(panel === undefined ? {} : {panel})}
      />
    );
  }
  const text = withAttention(
    joinDetail(`${label} ${pctText(pct)}: ${LOAD_WORD[level]}`, detail),
    attention,
  );
  return (
    <Chip
      metric={metric}
      level={level}
      label={label}
      value={pctText(pct)}
      title={text}
      aria={text}
      attention={attention !== undefined}
      {...(panel === undefined ? {} : {panel})}
    />
  );
}

function diskDetail(d: HostDisk | null): string {
  if (d === null) return '';
  return d.volumes
    .map(
      v =>
        `${v.path}: ${gbText(v.freeBytes)} GB free of ${gbText(v.totalBytes)} GB (${pctText(v.usedPct)})`,
    )
    .join('\n');
}

function gpuDetail(g: HostGpu | null): string {
  if (g === null) return '';
  const parts: [string, string | null][] = [
    ['power', g.powerW === null ? null : `${Math.round(g.powerW)} W`],
    ['temperature', g.tempC === null ? null : `${Math.round(g.tempC)} °C`],
    [
      'memory',
      g.memUsedPct === null ? null : `GPU memory ${pctText(g.memUsedPct)}`,
    ],
  ];
  const shown = parts.flatMap(([, text]) => (text === null ? [] : [text]));
  const missing = parts
    .filter(([, text]) => text === null)
    .map(([word]) => word);
  const lead = `${g.name === '' ? 'GPU' : g.name}:`;
  const gone =
    missing.length === 0
      ? ''
      : `${shown.length === 0 ? '' : '; '}${nameList(missing, 'and')} not available on this host`;
  return `${lead} ${shown.join(', ')}${gone}`;
}

interface LoadReadings {
  cpu: number | null | undefined;
  cpuStale: boolean;
  mem: number | null | undefined;
  gpu: number | null | 'n/a' | undefined;
  memDetail: string;
  gpuText: string;
  disk: number | null | undefined;
  diskStale: boolean;
  diskText: string;
  diskVolumes: DiskVolume[];
}

const NO_TRAFFIC: SessionTrafficMap = new Map();

const NO_STATUS: HostStatus = {
  build: null,
  test: null,
  push: null,
  vitals: null,
  disk: null,
};

const LOADING_READINGS: LoadReadings = {
  cpu: undefined,
  cpuStale: false,
  mem: undefined,
  gpu: undefined,
  memDetail: '',
  gpuText: '',
  disk: undefined,
  diskStale: false,
  diskText: '',
  diskVolumes: [],
};

function normalizeStatus(
  status: HostStatus | null | undefined,
): HostStatus | undefined {
  return status === undefined ? undefined : (status ?? NO_STATUS);
}

const OFFLINE_READINGS: LoadReadings = {
  cpu: null,
  cpuStale: false,
  mem: null,
  gpu: null,
  memDetail: '',
  gpuText: '',
  disk: null,
  diskStale: false,
  diskText: '',
  diskVolumes: [],
};

function loadReadings(s: HostStatus | undefined): LoadReadings {
  if (s === undefined) return LOADING_READINGS;
  const disk = {
    disk: s.disk === null ? null : s.disk.usedPct,
    diskStale: s.disk?.stale ?? false,
    diskText: diskDetail(s.disk),
    diskVolumes: s.disk?.volumes ?? [],
  };
  const v = s.vitals;
  if (v === null) return {...OFFLINE_READINGS, ...disk};
  return {
    cpu: v.cpuPct,
    cpuStale: v.cpuStale,
    mem: v.memPct,
    gpu: v.gpu === null ? 'n/a' : v.gpu.utilPct,
    memDetail: `Swap ${pctText(v.swapPct)}`,
    gpuText: gpuDetail(v.gpu),
    ...disk,
  };
}

function nameList(names: string[], joiner = 'or'): string {
  return names.length < 2
    ? names.join('')
    : `${names.slice(0, -1).join(', ')} ${joiner} ${names[names.length - 1]}`;
}

function gateNoteText(gates: [string, HostGate | null | undefined][]): string {
  const absentGates = gates.filter(
    ([, g]) => g !== null && g !== undefined && !g.gatePresent,
  );
  const first = absentGates[0]?.[1];
  if (first === undefined || first === null) return '';
  if (absentGates.length === gates.length && first.gateNote !== '')
    return first.gateNote;
  return `No ${nameList(absentGates.map(([label]) => label.toLowerCase()))} gate on this host.`;
}

function LightChip({road}: {road: RoadState}): ReactElement {
  const l = road.lanes.find(x => x.lane === 'light');
  const text = `Light side street\n${roadText(road, 'light')}`;
  return (
    <Chip
      metric="gate-light"
      level="info"
      label="Light"
      value={l === undefined ? '' : lanePhase(road, l)}
      title={text}
      aria={text}
      signal={<RoadSignal road={road} lane="light" />}
    />
  );
}

function lanePanelOf(
  lane: TrafficLane,
  traffic: SessionTrafficMap,
  names: SessionNames | null,
): {label: string; body: ReactNode} {
  const list = <LaneTrafficNamed lane={lane} traffic={traffic} listed={names} />;
  return {
    label: lanePanelLabel(lane),
    body:
      lane === 'test' ? (
        <Fragment>
          <LiveTestSlotsControl />
          {list}
        </Fragment>
      ) : (
        list
      ),
  };
}

type GateEntry = {
  label: string;
  lane: TrafficLane;
  g: HostGate | null | undefined;
};

function gateEntries(s: HostStatus | undefined): GateEntry[] {
  return [
    {label: 'Build', lane: 'build', g: s?.build},
    {label: 'Test', lane: 'test', g: s?.test},
    {label: 'Push', lane: 'push', g: s?.push},
  ];
}

function gateAbsent(g: HostGate | null | undefined): boolean {
  return g !== null && g !== undefined && !g.gatePresent;
}

function gateNoteChip(note: string): ReactElement | null {
  if (note === '') return null;
  return (
    <Chip metric="gate-note" level="off" label="Gates" value={note} title={note} aria={note} />
  );
}

export const HOST_PILL_IDS = [
  'host-note',
  'host-build',
  'host-test',
  'host-push',
  'host-light',
  'host-sessions',
  'host-cpu',
  'host-mem',
  'host-gpu',
  'host-disk',
  'host-worktrees',
  'host-scion',
  'host-dev-speed',
] as const;

export type HostPillId = (typeof HOST_PILL_IDS)[number];

export type HostPills = Record<HostPillId, ReactNode>;

type GatePillId = Extract<
  HostPillId,
  'host-note' | 'host-build' | 'host-test' | 'host-push' | 'host-light' | 'host-sessions'
>;

const GATE_PILL_ID: Record<string, GatePillId> = {
  Build: 'host-build',
  Test: 'host-test',
  Push: 'host-push',
};

function sharedRoadOf(s: HostStatus | undefined) {
  return s?.road ?? s?.build?.road;
}

function gateNoteOf(gates: readonly GateEntry[]): string {
  return gateNoteText(gates.map(({label, g}): [string, HostGate | null | undefined] => [label, g]));
}

function fillGateChips(
  out: Record<GatePillId, ReactNode>,
  s: HostStatus | undefined,
  names: SessionNames | null,
): void {
  const traffic = s?.sessionTraffic ?? NO_TRAFFIC;
  const shared = sharedRoadOf(s);
  for (const {label, lane, g} of gateEntries(s)) {
    const id = GATE_PILL_ID[label];
    if (id === undefined || gateAbsent(g)) continue;
    out[id] = gateChip(label, lane, g, s?.road, shared, lanePanelOf(lane, traffic, names));
  }
}

function gatePills(
  s: HostStatus | undefined,
  names: SessionNames | null,
): Record<GatePillId, ReactNode> {
  const shared = sharedRoadOf(s);
  const out: Record<GatePillId, ReactNode> = {
    'host-note': gateNoteChip(gateNoteOf(gateEntries(s))),
    'host-build': null,
    'host-test': null,
    'host-push': null,
    'host-light': shared === undefined ? null : <LightChip road={shared} />,
    'host-sessions': gateSessionsChip(sessionGroups(s)),
  };
  fillGateChips(out, s, names);
  return out;
}

function sessionGroups(
  s: HostStatus | undefined,
): GateSessionsGroup[] | null {
  if (s === undefined) return null;
  const gates: [string, HostGate | null][] = [
    ['Build', s.build],
    ['Test', s.test],
    ['Push', s.push],
  ];
  return gates.flatMap(([name, g]) =>
    g !== null && !g.gatePresent
      ? []
      : [
          {
            name,
            offline: g === null,
            stale: g?.stale ?? false,
            ageSec: g?.ageSec ?? 0,
            sessions: g?.sessions ?? [],
          },
        ],
  );
}

function gateSessionsChip(groups: GateSessionsGroup[] | null): ReactElement | null {
  if (groups === null || groups.length === 0) return null;
  const total = groups.reduce((n, g) => n + g.sessions.length, 0);
  const text = `Gate sessions: ${total} holding or waiting. Show the list.`;
  return (
    <Chip
      metric="gate-sessions"
      level="info"
      label="Sessions"
      value={String(total)}
      title={text}
      aria={text}
      panel={{
        label: 'Gate sessions',
        body: <GateSessionsNamed groups={groups} />,
      }}
    />
  );
}

function devSpeedChip(d: DevSpeed | null | undefined): ReactElement {
  const metric = 'dev-speed';
  if (d === undefined) {
    return (
      <Chip
        metric={metric}
        level="off"
        label="Dev speed"
        value="…"
        title="Dev speed: loading"
        aria="Dev speed: loading"
      />
    );
  }
  const panel = {
    label: 'Dev speed',
    body: <DevSpeedPanel data={d} now={Date.now()} />,
  };
  if (d === null || !d.available) {
    return (
      <Chip
        metric={metric}
        level="off"
        label="Dev speed"
        value="no data"
        title={DEV_SPEED_NO_DATA}
        aria={DEV_SPEED_NO_DATA}
        panel={panel}
      />
    );
  }
  const wait = `wait p95 ${formatMs(d.all.waitP95Ms)}`;
  const over = `over the last ${formatWindow(d.windowSec)}`;
  if (d.stale) {
    const text = `Dev speed ${wait} ${over}: stale, last good value from ${formatSeconds(d.ageSec)} ago and not live`;
    return (
      <Chip
        metric={metric}
        level="off"
        label="Dev speed"
        value={`${wait} stale`}
        title={text}
        aria={text}
        panel={panel}
      />
    );
  }
  const text = `Dev speed: ${wait} ${over}`;
  return (
    <Chip
      metric={metric}
      level="info"
      label="Dev speed"
      value={wait}
      title={text}
      aria={text}
      panel={panel}
    />
  );
}

export function worktreesChip(w: WorktreesView | null | undefined): ReactElement | null {
  if (w === undefined) return null;
  const panel = {label: 'Worktrees', body: <WorktreesPanel />};
  const chip = (level: HostLevel, value: string, text: string): ReactElement => (
    <Chip
      metric="host-worktrees"
      level={level}
      label="WT"
      value={value}
      title={text}
      aria={text}
      panel={panel}
    />
  );
  if (w === null) return chip('off', 'n/a', 'Worktrees: not available');
  const n = fullestLinked(w);
  const repo = fullestRepo(w);
  if (n === null || repo === null || w.cap === null) {
    return chip('off', worktreesValue(w), 'Worktrees: no count or cap to show');
  }
  const level = worktreesLevel(n, w.cap.maxWorktrees);
  const word = {ok: 'normal', warn: 'near the cap', crit: 'at the cap'}[level];
  return chip(
    level,
    worktreesValue(w),
    `${dirName(repo.repo)}: ${n} of ${w.cap.maxWorktrees} linked worktrees, ${word}`,
  );
}

export const DISK_SUGGEST_NOTE = 'Disk low. Turn on auto cleanup.';

function scionChip(v: ScionView | undefined): ReactElement {
  const text = v === undefined ? scionPendingChipText() : scionChipText(v);
  return (
    <Chip
      metric="host-scion"
      level={text.level}
      label="scion"
      value={text.value}
      title={text.title}
      aria={text.aria}
      panel={{label: 'Scion', body: <ScionPanel data={v ?? null} now={Date.now()} />}}
    />
  );
}

function loadPills(
  r: LoadReadings,
  suggest: boolean,
  worktrees: WorktreesView | null | undefined,
): Pick<HostPills, 'host-cpu' | 'host-mem' | 'host-gpu' | 'host-disk' | 'host-worktrees'> {
  return {
    'host-cpu': loadChip('host-cpu', 'CPU', r.cpu, '', r.cpuStale),
    'host-mem': loadChip('host-mem', 'MEM', r.mem, r.memDetail),
    'host-gpu': loadChip('host-gpu', 'GPU', r.gpu, r.gpuText),
    'host-disk': loadChip(
      'host-disk',
      'DISK',
      r.disk,
      r.diskText,
      r.diskStale,
      diskLevel,
      {label: 'Disk volumes', body: <DiskPanel volumes={r.diskVolumes} />},
      suggest ? DISK_SUGGEST_NOTE : undefined,
    ),
    'host-worktrees': worktreesChip(worktrees),
  };
}

export interface HostPillInputs {
  status: HostStatus | null | undefined;
  devSpeed?: DevSpeed | null | undefined;
  diskCleanup?: DiskCleanupStatus | null | undefined;
  worktrees?: WorktreesView | null | undefined;
  sessionNames?: SessionNames | null | undefined;
}

export function hostStatusPills({
  status,
  devSpeed,
  diskCleanup,
  worktrees,
  sessionNames = NO_SESSION_NAMES,
}: HostPillInputs): HostPills {
  const s = normalizeStatus(status);
  return {
    ...gatePills(s, sessionNames),
    ...loadPills(loadReadings(s), cleanupSuggested(diskCleanup), worktrees),
    'host-scion': status === undefined ? null : scionChip(status?.scion),
    'host-dev-speed': devSpeedChip(devSpeed),
  };
}

function HostPillGroup({pills}: {pills: HostPills}): ReactElement {
  return (
    <div className="host-status-bar" role="group" aria-label="Host status">
      {HOST_PILL_IDS.map(id => (
        <Fragment key={id}>{pills[id]}</Fragment>
      ))}
    </div>
  );
}

export function HostStatusBarView({
  status,
  devSpeed,
  diskCleanup,
  worktrees,
  sessionNames = NO_SESSION_NAMES,
}: {
  status: HostStatus | null | undefined;
  sessionNames?: SessionNames | null | undefined;
  devSpeed?: DevSpeed | null | undefined;
  diskCleanup?: DiskCleanupStatus | null | undefined;
  worktrees?: WorktreesView | null | undefined;
}): ReactElement {
  return (
    <HostPillGroup
      pills={hostStatusPills({status, devSpeed, diskCleanup, worktrees, sessionNames})}
    />
  );
}

export async function fetchHostStatus(
  signal?: AbortSignal,
): Promise<HostStatus | null> {
  const result = await fetchApiResult<unknown>(
    HOST_STATUS_URL,
    {headers: {...csrfHeaders()}, signal: signal ?? null},
    (_v: unknown): _v is unknown => true,
  );
  return result.kind === 'success' ? parseHostStatus(result.data) : null;
}

const hostStatusStore: HostStatusStore<HostStatus> = createHostStatusStore(
  () => fetchHostStatus(),
  browserDeps,
  HOST_STATUS_POLL_MS,
);

export function useHostStatusSnapshot(): HostStatus | null | undefined {
  return useSyncExternalStore(
    hostStatusStore.subscribe,
    hostStatusStore.getSnapshot,
    () => undefined,
  );
}

export function useHostStatusPills(): HostPills {
  const status = useHostStatusSnapshot();
  const devSpeed = usePolled(fetchDevSpeed, DEV_SPEED_POLL_MS);
  const diskCleanup = usePolled(fetchDiskCleanup, DISK_CLEANUP_POLL_MS);
  const worktrees = usePolled(fetchWorktrees, WORKTREES_POLL_MS);
  return hostStatusPills({status, devSpeed, diskCleanup, worktrees, sessionNames: null});
}

export function HostStatusBar(): ReactElement {
  const pills = useHostStatusPills();
  return <HostPillGroup pills={pills} />;
}

export function isTopLevelDocument(): boolean {
  return typeof window !== 'undefined' && window.parent === window;
}

export function HostStatusStrip({
  dock,
}: {
  dock: WindowListPosition;
}): ReactElement {
  return (
    <div className="term-host-strip" data-dock={dock}>
      <HostStatusBar />
    </div>
  );
}
