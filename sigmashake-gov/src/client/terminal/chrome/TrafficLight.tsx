import type {ReactElement} from "react";
import type {WindowNoticeKind} from "../claudeAccountsModel";
import {
  GATE_NAMES,
  formatElapsed,
  spokenElapsed,
  type BrainOwnedEntry,
  type DecisionEntry,
  type DecisionSignals,
  type EngineEntry,
  type GateName,
  type GateSet,
  type GateStage,
} from "../../lib/decisionSignals";
import "./lights.css";

export const ANSWERED_MARK_MS = 60_000;

export type LightsData = Pick<DecisionSignals, "gates" | "engine" | "brainOwned"> &
  Partial<Pick<DecisionSignals, "gatesStale" | "gatesAt">>;

const LETTER: Record<GateName, string> = {build: "B", test: "T", push: "P"};

function lampGlyph(stage: GateStage | undefined): string {
  if (stage?.state === "done") return "✓";
  return stage?.state === "failed" ? "✗" : "";
}

function own<T>(map: Readonly<Record<string, T>>, id: string): T | undefined {
  return Object.hasOwn(map, id) ? map[id] : undefined;
}

export function pickGateSet(
  sessionIds: readonly string[],
  gates: LightsData["gates"],
): GateSet | null {
  for (const id of sessionIds) {
    const set = own(gates, id);
    if (set && Object.keys(set).length > 0) return set;
  }
  return null;
}

export type EngineBadge =
  | {kind: "needs-you"; reason: string; since: number}
  | {kind: "judging"; since: number}
  | {kind: "answered"; at: number};

const RANK: Record<EngineBadge["kind"], number> = {"needs-you": 3, judging: 2, answered: 1};

function badgeOf(entry: EngineEntry, now: number): EngineBadge | null {
  if (entry.needsYou !== null) {
    return {kind: "needs-you", reason: entry.needsYou.reason, since: entry.needsYou.since};
  }
  if (entry.judgingSince > 0) return {kind: "judging", since: entry.judgingSince};
  if (entry.answeredAt > 0 && now - entry.answeredAt < ANSWERED_MARK_MS) {
    return {kind: "answered", at: entry.answeredAt};
  }
  return null;
}

function startOf(badge: EngineBadge): number {
  return badge.kind === "answered" ? -badge.at : badge.since;
}

export function pickEngineBadge(
  sessionIds: readonly string[],
  engine: LightsData["engine"],
  now: number,
): EngineBadge | null {
  let best: EngineBadge | null = null;
  for (const id of sessionIds) {
    const entry = own(engine, id);
    const badge = entry ? badgeOf(entry, now) : null;
    if (!badge) continue;
    if (
      best === null ||
      RANK[badge.kind] > RANK[best.kind] ||
      (RANK[badge.kind] === RANK[best.kind] && startOf(badge) < startOf(best))
    ) {
      best = badge;
    }
  }
  return best;
}

export function pickBrainOwned(
  sessionIds: readonly string[],
  brainOwned: LightsData["brainOwned"],
): BrainOwnedEntry | null {
  let best: BrainOwnedEntry | null = null;
  for (const id of sessionIds) {
    const entry = own(brainOwned, id);
    if (entry && (best === null || entry.since < best.since)) best = entry;
  }
  return best;
}

export interface RowLights {
  gates: GateSet | null;
  badge: EngineBadge | null;
  brain: BrainOwnedEntry | null;
  stale?: { asOf: number };
}

export function pickRowLights(
  sessionIds: readonly string[] | undefined,
  data: LightsData | undefined,
  now: number,
): RowLights | null {
  if (!data || !sessionIds || sessionIds.length === 0) return null;
  const gates = pickGateSet(sessionIds, data.gates);
  const badge = pickEngineBadge(sessionIds, data.engine, now);
  const brain = pickBrainOwned(sessionIds, data.brainOwned);
  if (gates === null && badge === null && brain === null) return null;
  const stale =
    data.gatesStale === true ? { asOf: data.gatesAt ?? 0 } : undefined;
  return stale === undefined
    ? { gates, badge, brain }
    : { gates, badge, brain, stale };
}

export function rowLightsNeedClock(lights: RowLights | null): boolean {
  if (!lights) return false;
  if (lights.badge !== null) return true;
  if (!lights.gates) return false;
  if (lights.stale !== undefined) return true;
  return GATE_NAMES.some((name) => {
    const state = lights.gates?.[name]?.state;
    return state === "queued" || state === "running";
  });
}

export type RowAttention = "usage-out" | "handling" | "input" | "switched" | "done";

export const SWITCHED_MARK_MS = 60_000;

export function answeredRecently(
  sessionIds: readonly string[] | undefined,
  bySession: Readonly<Record<string, DecisionEntry>> | undefined,
  now: number,
): boolean {
  if (!sessionIds || !bySession) return false;
  return sessionIds.some((id) => {
    const entry = own(bySession, id);
    return entry?.state === "answered" && now - entry.since < ANSWERED_MARK_MS;
  });
}

export interface RowAttentionArgs {
  mentionCount: number;
  lights: RowLights | null;
  decision: DecisionEntry | undefined;
  sessionIds: readonly string[] | undefined;
  accept: Readonly<Record<string, DecisionEntry>> | undefined;
  failover: WindowNoticeKind | undefined;
  failoverHeld?: boolean | undefined;
  failoverAt?: number | null | undefined;
  now: number;
}

function isUsageOut(a: RowAttentionArgs): boolean {
  const f = a.failover;
  if (f === "usage-out" || f === "failed" || f === "switching") return true;
  return f === "waiting" && a.failoverHeld !== true;
}

function isDeciding(a: RowAttentionArgs): boolean {
  if (a.decision?.state === "deciding") return true;
  const {accept} = a;
  return (a.sessionIds ?? []).some((id) => accept !== undefined && own(accept, id)?.state === "deciding");
}

function isHandling(a: RowAttentionArgs): boolean {
  return isDeciding(a) || a.lights?.badge?.kind === "judging" || a.lights?.brain != null;
}

function needsInput(a: RowAttentionArgs): boolean {
  return a.mentionCount > 0 || a.lights?.badge?.kind === "needs-you";
}

function isSwitchedRecently(a: RowAttentionArgs): boolean {
  const at = a.failoverAt;
  return a.failover === "switched" && at != null && a.now - at < SWITCHED_MARK_MS;
}

const ATTENTION_ORDER: ReadonlyArray<readonly [RowAttention, (a: RowAttentionArgs) => boolean]> = [
  ["usage-out", isUsageOut],
  ["handling", isHandling],
  ["input", needsInput],
  ["switched", isSwitchedRecently],
  ["done", (a) => answeredRecently(a.sessionIds, a.accept, a.now)],
];

export function pickRowAttention(args: RowAttentionArgs): RowAttention | undefined {
  for (const [mark, test] of ATTENTION_ORDER) {
    if (test(args)) return mark;
  }
  return undefined;
}

export function clockTime(ms: number): string {
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return "--:--";
  const two = (n: number): string => (n < 10 ? `0${n}` : `${n}`);
  return `${two(d.getHours())}:${two(d.getMinutes())}`;
}

const REASON_LABEL: Record<string, string> = {
  "ssg-ask": "SSG ASK",
  "ssg-text": "SSG text",
  "yes-no-only": "yes/no prompt",
  builtin: "built-in prompt",
  manual: "manual",
};

export function reasonLabel(reason: string): string | null {
  return Object.hasOwn(REASON_LABEL, reason) ? (REASON_LABEL[reason] ?? null) : null;
}

function stageMs(stage: GateStage, now: number): number {
  return stage.state === "queued" || stage.state === "running" ? now - stage.since : stage.ms;
}

export function lampText(stage: GateStage | undefined, now: number): string {
  if (!stage) return "";
  const time = formatElapsed(stageMs(stage, now));
  if (stage.state !== "queued") return time;
  return stage.queuePos === null ? time : `q${stage.queuePos} ${time}`;
}

const STATE_WORD: Record<GateStage["state"], string> = {
  queued: "queued",
  running: "running",
  done: "done",
  failed: "failed",
};

export function lampLabel(name: GateName, stage: GateStage | undefined, now: number): string {
  if (!stage) return `${name}: not reached`;
  const time = spokenElapsed(stageMs(stage, now));
  const pos = stage.state === "queued" && stage.queuePos !== null ? ` at place ${stage.queuePos}` : "";
  const tail = stage.state === "done" || stage.state === "failed" ? ` in ${time}` : ` ${time}`;
  const label = stage.label === null ? "" : ` (${stage.label})`;
  return `${name}: ${STATE_WORD[stage.state]}${pos}${tail}${label}`;
}

export function staleText(asOf: number, now: number): string {
  return asOf > 0
    ? `stale, as of ${formatElapsed(now - asOf)} ago`
    : "stale, no good read yet";
}

export function badgeText(badge: EngineBadge, now: number): string {
  switch (badge.kind) {
    case "needs-you": {
      const reason = reasonLabel(badge.reason);
      return `needs you${reason === null ? "" : `: ${reason}`} ${formatElapsed(now - badge.since)}`;
    }
    case "judging":
      return `judging ${formatElapsed(now - badge.since)}`;
    default:
      return "answered";
  }
}

export function badgeLabel(badge: EngineBadge, now: number): string {
  switch (badge.kind) {
    case "needs-you": {
      const reason = reasonLabel(badge.reason);
      return `Needs you${reason === null ? "" : `: ${reason}`}, waiting ${spokenElapsed(now - badge.since)}`;
    }
    case "judging":
      return `The engine is judging for ${spokenElapsed(now - badge.since)}`;
    default:
      return "The engine answered";
  }
}

export function brainTitle(entry: BrainOwnedEntry, now: number): string {
  const spawn = `Brain-owned session. Started ${clockTime(entry.since)}.`;
  if (entry.closeAt <= 0) return spawn;
  return entry.closeAt <= now
    ? `${spawn} Idle close is due.`
    : `${spawn} Idle close at ${clockTime(entry.closeAt)}.`;
}

function Lamp({name, stage, now}: {name: GateName; stage: GateStage | undefined; now: number}): ReactElement {
  const label = lampLabel(name, stage, now);
  const text = lampText(stage, now);
  return (
    <span
      className="term-lamp"
      data-lamp={name}
      data-state={stage ? stage.state : "idle"}
      role="img"
      aria-label={label}
      title={label}
    >
      <span className="term-lamp-dot" aria-hidden="true">{lampGlyph(stage)}</span>
      <span className="term-lamp-letter" aria-hidden="true">{LETTER[name]}</span>
      {text !== "" && <span className="term-lamp-time" aria-hidden="true">{text}</span>}
    </span>
  );
}

export function TrafficLights({
  gates,
  now,
  stale,
}: {
  gates: GateSet | null;
  now: number;
  stale?: { asOf: number } | null;
}): ReactElement {
  if (gates === null) return <span className="term-lights term-lights--reserved" aria-hidden="true" />;
  const mark = stale ? staleText(stale.asOf, now) : null;
  return (
    <span
      className={mark === null ? "term-lights" : "term-lights term-lights--stale"}
      data-lights=""
      role="group"
      aria-label={mark === null ? "Build, test, push" : `Build, test, push. ${mark}`}
      title={mark ?? undefined}
    >
      {GATE_NAMES.map((name) => (
        <Lamp key={name} name={name} stage={gates[name]} now={now} />
      ))}
      {mark !== null && (
        <span className="term-lights-stale" aria-hidden="true">
          stale
        </span>
      )}
    </span>
  );
}

export function EngineBadgeChip({badge, now}: {badge: EngineBadge; now: number}): ReactElement {
  const label = badgeLabel(badge, now);
  return (
    <span
      className="term-eng"
      data-engine={badge.kind}
      role="img"
      aria-label={label}
      title={label}
    >
      <span className="term-eng-dot" aria-hidden="true" />
      <span className="term-eng-text" aria-hidden="true">{badgeText(badge, now)}</span>
    </span>
  );
}

export function BrainMark({entry, now}: {entry: BrainOwnedEntry; now: number}): ReactElement {
  const title = brainTitle(entry, now);
  return (
    <span className="term-brain-mark" role="img" aria-label={title} title={title}>
      <span aria-hidden="true">brain</span>
    </span>
  );
}

function LampsPart({
  gates,
  reserve,
  now,
  stale,
}: {
  gates: GateSet | null;
  reserve: boolean;
  now: number;
  stale?: { asOf: number };
}): ReactElement | null {
  return gates === null && !reserve ? null : (
    <TrafficLights gates={gates} now={now} stale={stale} />
  );
}

export function RowLightsView({
  lights,
  reserve,
  now,
  part = "all",
}: {
  lights: RowLights | null;
  reserve: boolean;
  now: number;
  part?: "all" | "lamps" | "marks";
}): ReactElement | null {
  const lamps = part !== "marks";
  const marks = part !== "lamps";
  if (lights === null) return reserve && lamps ? <TrafficLights gates={null} now={now} /> : null;
  return (
    <>
      {lamps && (
        <LampsPart
          gates={lights.gates}
          reserve={reserve}
          now={now}
          stale={lights.stale}
        />
      )}
      {marks && lights.badge && <EngineBadgeChip badge={lights.badge} now={now} />}
      {marks && lights.brain && <BrainMark entry={lights.brain} now={now} />}
    </>
  );
}
