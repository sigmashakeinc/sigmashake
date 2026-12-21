import {allLeaves, type PaneTree} from "../paneTree";

export type Tone = "green" | "amber" | "red" | "gray";

const GREEN_STATES: ReadonlySet<string> = new Set(["healthy", "ok", "done", "pass", "passed"]);
const AMBER_STATES: ReadonlySet<string> = new Set([
  "running",
  "pending",
  "degraded",
  "in progress",
  "in-progress",
  "working",
  "recovering",
]);
const RED_STATES: ReadonlySet<string> = new Set([
  "error",
  "fail",
  "failed",
  "unavailable",
  "blocked",
  "dead",
  "lost",
  "expired",
]);

export function toneOf(status: string): Tone {
  const word = status.trim().toLowerCase();
  if (GREEN_STATES.has(word)) return "green";
  if (AMBER_STATES.has(word)) return "amber";
  if (RED_STATES.has(word)) return "red";
  return "gray";
}

export const TONE_GLYPH: Readonly<Record<Tone, string>> = {
  green: "✓",
  amber: "◐",
  red: "✕",
  gray: "○",
};

export type GroupId = "window" | "pipeline" | "checks" | "components";

export const GROUP_ORDER: readonly GroupId[] = ["window", "pipeline", "checks", "components"];

export const GROUP_LABEL: Readonly<Record<GroupId, string>> = {
  window: "This window",
  pipeline: "Pipeline",
  checks: "Checks",
  components: "Components",
};

export interface Progress {
  readonly done: number;
  readonly total: number;
}

export interface BoardRow {
  readonly id: string;
  readonly group: GroupId;
  readonly groupText: string;
  readonly component: string;
  readonly state: string;
  readonly tone: Tone;
  readonly progress: Progress | null;
  readonly detail: string;
  readonly updatedAt: number | null;
  readonly href?: string | undefined;
  readonly sessionId?: string | undefined;
  readonly run?: RunView | undefined;
}

export const EMPTY_CELL = "—";

export function progressText(progress: Progress | null): string {
  return progress === null ? EMPTY_CELL : `${progress.done}/${progress.total}`;
}

export function progressPercent(progress: Progress | null): number {
  if (progress === null || progress.total <= 0) return 0;
  return Math.max(0, Math.min(100, Math.round((progress.done / progress.total) * 100)));
}

function binaryProgress(tone: Tone): Progress | null {
  if (tone === "green") return {done: 1, total: 1};
  if (tone === "gray") return null;
  return {done: 0, total: 1};
}

export function ageText(updatedAt: number | null, nowMs: number): string {
  if (updatedAt === null) return EMPTY_CELL;
  const seconds = Math.floor((nowMs - updatedAt) / 1000);
  if (seconds < 5) return "just now";
  if (seconds < 60) return `${seconds}s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}

export interface PaneSessionInput {
  readonly leafId: string;
  readonly sessionId: string;
  readonly title: string;
  readonly agent?: string | undefined;
  readonly missing?: boolean | undefined;
  readonly recovering?: boolean | undefined;
  readonly dormant?: boolean | undefined;
  readonly quotaKind?: string | undefined;
  readonly state?: "working" | "awaiting" | "dead" | "idle" | undefined;
  readonly needsInput?: boolean | undefined;
  readonly updated?: string | undefined;
}

type SessionStatus = readonly [string, Tone];

function hasQuota(pane: PaneSessionInput): boolean {
  return pane.quotaKind !== undefined && pane.quotaKind !== "";
}

const SESSION_STATUS_RULES: readonly {
  readonly when: (pane: PaneSessionInput) => boolean;
  readonly status: SessionStatus;
}[] = [
  {when: (pane) => pane.missing === true, status: ["expired", "red"]},
  {when: (pane) => pane.state === "dead", status: ["dead", "red"]},
  {when: (pane) => pane.recovering === true, status: ["recovering", "amber"]},
  {when: (pane) => pane.dormant === true, status: ["dormant", "gray"]},
  {when: hasQuota, status: ["quota limit", "amber"]},
  {when: (pane) => pane.needsInput === true || pane.state === "awaiting", status: ["needs input", "amber"]},
  {when: (pane) => pane.state === "working", status: ["working", "amber"]},
  {when: (pane) => pane.state === "idle", status: ["idle", "gray"]},
];

const UNKNOWN_SESSION_STATUS: SessionStatus = ["unknown", "gray"];

function sessionStatus(pane: PaneSessionInput): SessionStatus {
  return SESSION_STATUS_RULES.find((rule) => rule.when(pane))?.status ?? UNKNOWN_SESSION_STATUS;
}

export function sessionRow(pane: PaneSessionInput): BoardRow {
  const [state, tone] = sessionStatus(pane);
  const detail = [
    pane.agent,
    hasQuota(pane) ? `quota ${pane.quotaKind}` : undefined,
  ]
    .filter((part): part is string => part !== undefined && part !== "")
    .join(" · ");
  const parsed = pane.updated === undefined ? Number.NaN : Date.parse(pane.updated);
  return {
    id: `window:${pane.leafId}`,
    sessionId: pane.sessionId,
    group: "window",
    groupText: GROUP_LABEL.window,
    component: pane.title !== "" ? pane.title : pane.sessionId.slice(0, 8),
    state,
    tone,
    progress: null,
    detail,
    updatedAt: Number.isFinite(parsed) ? parsed : null,
  };
}

export interface SessionInfoInput {
  readonly id: string;
  readonly recovering?: boolean | undefined;
  readonly dormant?: boolean | undefined;
  readonly quotaKind?: string | undefined;
  readonly updated?: string | undefined;
}

export function buildSessionRows(
  root: PaneTree | undefined,
  sessions: readonly SessionInfoInput[],
  agents: ReadonlyMap<string, string | undefined>,
  states: Readonly<Record<string, PaneSessionInput["state"]>>,
  needsInput: (sessionId: string) => boolean,
): BoardRow[] {
  if (root === undefined) return [];
  const infoById = new Map(sessions.map((session) => [session.id, session]));
  return allLeaves(root).map((leaf) => {
    const info = infoById.get(leaf.sessionId);
    return sessionRow({
      leafId: leaf.id,
      sessionId: leaf.sessionId,
      title: leaf.title,
      agent: agents.get(leaf.sessionId),
      missing: leaf.sessionMissing,
      recovering: info?.recovering,
      dormant: info?.dormant,
      quotaKind: info?.quotaKind,
      state: states[leaf.sessionId],
      needsInput: needsInput(leaf.sessionId),
      updated: info?.updated,
    });
  });
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function text(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function count(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : null;
}

export interface StageEntry {
  readonly key: string;
  readonly label: string;
  readonly status: string;
  readonly detail: string;
  readonly phase: string;
}

export interface PipelineBody {
  readonly fetchedAt: number | null;
  readonly stages: readonly StageEntry[];
}

export function decodePipeline(body: unknown): PipelineBody | null {
  if (!isRecord(body) || !Array.isArray(body["stages"])) return null;
  const stages: StageEntry[] = [];
  for (const raw of body["stages"] as unknown[]) {
    if (!isRecord(raw)) continue;
    const key = text(raw["key"]);
    const status = text(raw["status"]);
    if (key === "" || status === "") continue;
    stages.push({
      key,
      label: text(raw["label"]) || key,
      status,
      detail: text(raw["detail"]),
      phase: text(raw["phase"]),
    });
  }
  return {fetchedAt: count(body["fetchedAt"]), stages};
}

export type CheckKind = "host" | "version" | "parity" | "service";

export interface CheckEntry {
  readonly kind: CheckKind;
  readonly name: string;
  readonly status: string;
  readonly detail: string;
  readonly lastSeen: string;
  readonly attested: number | null;
  readonly expected: number | null;
}

export interface ChecksBody {
  readonly fetchedAt: number | null;
  readonly entries: readonly CheckEntry[];
}

function listOf(body: Record<string, unknown>, field: string): readonly Record<string, unknown>[] | null {
  const raw = body[field];
  if (!Array.isArray(raw)) return null;
  return (raw as unknown[]).filter(isRecord);
}

function checkEntry(
  kind: CheckKind,
  name: string,
  raw: Record<string, unknown>,
  detail: string,
): CheckEntry | null {
  const status = text(raw["status"]);
  if (name === "" || status === "") return null;
  return {
    kind,
    name,
    status,
    detail,
    lastSeen: text(raw["lastSeen"]),
    attested: count(raw["attested"]),
    expected: count(raw["expected"]),
  };
}

type Raw = Record<string, unknown>;

function hostEntry(raw: Raw): CheckEntry | null {
  const host = text(raw["hostname"]);
  const name = host !== "" ? `${text(raw["os"])} (${host})` : text(raw["os"]);
  return checkEntry("host", name, raw, text(raw["detail"]));
}

function versionEntry(raw: Raw): CheckEntry | null {
  const detail = [text(raw["version"]), text(raw["detail"])].filter((part) => part !== "").join(" · ");
  return checkEntry("version", `${text(raw["product"])} · ${text(raw["os"])}`, raw, detail);
}

function parityEntry(raw: Raw): CheckEntry | null {
  return checkEntry("parity", text(raw["os"]), raw, text(raw["detail"]));
}

function serviceEntry(raw: Raw): CheckEntry | null {
  return checkEntry("service", text(raw["id"]), raw, text(raw["detail"]));
}

const CHECK_SOURCES: readonly {
  readonly field: string;
  readonly entry: (raw: Raw) => CheckEntry | null;
}[] = [
  {field: "hosts", entry: hostEntry},
  {field: "versions", entry: versionEntry},
  {field: "parity", entry: parityEntry},
  {field: "services", entry: serviceEntry},
];

function isEntry(entry: CheckEntry | null): entry is CheckEntry {
  return entry !== null;
}

export function decodeChecks(body: unknown): ChecksBody | null {
  if (!isRecord(body)) return null;
  const lists = CHECK_SOURCES.map((source) => listOf(body, source.field));
  if (lists.every((list) => list === null)) return null;
  const entries = CHECK_SOURCES.flatMap((source, index) =>
    (lists[index] ?? []).map(source.entry).filter(isEntry),
  );
  return {fetchedAt: count(body["fetchedAt"]), entries};
}

function stageRow(stage: StageEntry, fetchedAt: number | null): BoardRow {
  const tone = toneOf(stage.status);
  return {
    id: `pipeline:${stage.key}`,
    group: "pipeline",
    groupText: stage.phase !== "" ? `${GROUP_LABEL.pipeline} · ${stage.phase}` : GROUP_LABEL.pipeline,
    component: stage.label,
    state: stage.status,
    tone,
    progress: binaryProgress(tone),
    detail: stage.detail,
    updatedAt: fetchedAt,
  };
}

function checkRow(entry: CheckEntry, fetchedAt: number | null): BoardRow {
  const tone = toneOf(entry.status);
  const parity =
    entry.kind === "parity" && entry.expected !== null && entry.expected > 0
      ? {done: Math.min(entry.attested ?? 0, entry.expected), total: entry.expected}
      : null;
  const seen = entry.lastSeen === "" ? Number.NaN : Date.parse(entry.lastSeen);
  return {
    id: `checks:${entry.kind}:${entry.name}`,
    group: "checks",
    groupText: `${GROUP_LABEL.checks} · ${entry.kind}`,
    component: `${entry.kind} · ${entry.name}`,
    state: entry.status,
    tone,
    progress: parity ?? binaryProgress(tone),
    detail: entry.detail,
    updatedAt: Number.isFinite(seen) ? seen : fetchedAt,
  };
}

export type RunState = "active" | "stale" | "done";

const RUN_STATES: ReadonlySet<string> = new Set<string>(["active", "stale", "done"]);

export interface PhaseDef {
  readonly id: string;
  readonly title: string;
}

export type RunSource = "events" | "transcript";

export interface RunEntry {
  readonly runId: string;
  readonly terminalSessionId: string;
  readonly agentSessionId: string;
  readonly source: RunSource;
  readonly goal: string;
  readonly host: string;
  readonly phase: string;
  readonly phaseTitle: string;
  readonly phasesSeen: readonly string[];
  readonly gate: string;
  readonly verdict: string;
  readonly fixNowOpen: number;
  readonly state: RunState;
  readonly updatedAt: number;
}

export interface ProgressBody {
  readonly fetchedAt: number | null;
  readonly phases: readonly PhaseDef[];
  readonly runs: readonly RunEntry[];
}

function strings(value: unknown): string[] {
  return Array.isArray(value) ? (value as unknown[]).filter((item): item is string => typeof item === "string" && item !== "") : [];
}

function timeOf(value: unknown): number | null {
  const parsed = typeof value === "string" && value !== "" ? Date.parse(value) : Number.NaN;
  return Number.isFinite(parsed) ? parsed : null;
}

function fixNowOpen(followups: unknown): number {
  return isRecord(followups) ? (count(followups["fixNowOpen"]) ?? 0) : 0;
}

function phaseDef(raw: unknown): PhaseDef | null {
  if (!isRecord(raw)) return null;
  const id = text(raw["id"]);
  return id === "" ? null : {id, title: text(raw["title"]) || id};
}

function runEntry(raw: unknown): RunEntry | null {
  if (!isRecord(raw)) return null;
  const runId = text(raw["runId"]);
  const state = text(raw["state"]);
  const updatedAt = timeOf(raw["updatedAt"]);
  if (runId === "" || !RUN_STATES.has(state) || updatedAt === null) return null;
  return {
    runId,
    terminalSessionId: text(raw["terminalSessionId"]),
    agentSessionId: text(raw["agentSessionId"]),
    source: raw["source"] === "transcript" ? "transcript" : "events",
    goal: text(raw["goal"]),
    host: text(raw["host"]),
    phase: text(raw["phase"]),
    phaseTitle: text(raw["phaseTitle"]),
    phasesSeen: strings(raw["phasesSeen"]),
    gate: text(raw["gate"]),
    verdict: text(raw["verdict"]),
    fixNowOpen: fixNowOpen(raw["followups"]),
    state: state as RunState,
    updatedAt,
  };
}

export function decodeProgress(body: unknown): ProgressBody | null {
  if (!isRecord(body) || !Array.isArray(body["runs"])) return null;
  const phases = Array.isArray(body["phases"])
    ? (body["phases"] as unknown[]).map(phaseDef).filter((phase): phase is PhaseDef => phase !== null)
    : [];
  const runs = (body["runs"] as unknown[]).map(runEntry).filter((run): run is RunEntry => run !== null);
  return {fetchedAt: timeOf(body["generatedAt"]), phases, runs};
}

export type StepState = "done" | "current" | "not reached";

export interface RunStep {
  readonly id: string;
  readonly title: string;
  readonly state: StepState;
  readonly label: string;
}

export interface RunView {
  readonly runId: string;
  readonly steps: readonly RunStep[];
  readonly summary: string;
  readonly tone: Tone;
  readonly state: RunState;
}

type RunStatus = readonly [string, Tone];

const RUN_STATUS_RULES: readonly {
  readonly when: (run: RunEntry) => boolean;
  readonly status: RunStatus;
}[] = [
  {when: (run) => run.verdict === "fail", status: ["fail", "red"]},
  {when: (run) => run.fixNowOpen > 0 && run.state === "stale", status: ["stale", "red"]},
  {when: (run) => run.verdict === "blocked", status: ["blocked", "amber"]},
  {when: (run) => run.state === "stale", status: ["stale", "amber"]},
  {
    when: (run) => run.state === "active" && (run.verdict === "pass" || run.verdict === "running"),
    status: ["active", "green"],
  },
  {when: (run) => run.state === "done", status: ["done", "gray"]},
];

const UNCONFIRMED_RUN_STATUS: RunStatus = ["active", "gray"];

export function runStatus(run: RunEntry): RunStatus {
  return RUN_STATUS_RULES.find((rule) => rule.when(run))?.status ?? UNCONFIRMED_RUN_STATUS;
}

function stepOf(run: RunEntry, phase: PhaseDef): RunStep {
  const state: StepState =
    phase.id === run.phase
      ? run.state === "done"
        ? "done"
        : "current"
      : run.phasesSeen.includes(phase.id)
        ? "done"
        : "not reached";
  return {id: phase.id, title: phase.title, state, label: `Phase ${phase.id} ${phase.title}: ${state}`};
}

export function gateText(run: RunEntry): string {
  return [run.gate, run.verdict].filter((part) => part !== "").join(" ");
}

export const UNKNOWN_PHASE_TEXT = "phase ?";

function unknownPhaseText(run: RunEntry): string {
  return run.phase === "" ? UNKNOWN_PHASE_TEXT : "";
}

export function phaseTitleOf(run: RunEntry, phases: readonly PhaseDef[]): string {
  return run.phaseTitle || phases.find((phase) => phase.id === run.phase)?.title || unknownPhaseText(run);
}

function runSummary(run: RunEntry, phases: readonly PhaseDef[]): string {
  const title = phaseTitleOf(run, phases);
  return [run.state === "active" ? "" : run.state, title, gateText(run), `FIX-NOW ${run.fixNowOpen}`]
    .filter((part) => part !== "")
    .join(" · ");
}

export function runView(run: RunEntry, phases: readonly PhaseDef[]): RunView {
  return {
    runId: run.runId,
    steps: phases.map((phase) => stepOf(run, phase)),
    summary: runSummary(run, phases),
    tone: runStatus(run)[1],
    state: run.state,
  };
}

export const DONE_RUN_HIDE_MS = 24 * 60 * 60 * 1000;

const TONE_SEVERITY: Readonly<Record<Tone, number>> = {red: 3, amber: 2, green: 1, gray: 0};

export function worstTone(a: Tone, b: Tone): Tone {
  return TONE_SEVERITY[b] > TONE_SEVERITY[a] ? b : a;
}

export function visibleRuns(progress: ProgressBody, nowMs: number): RunEntry[] {
  return progress.runs
    .filter((run) => !(run.state === "done" && nowMs - run.updatedAt > DONE_RUN_HIDE_MS))
    .sort((a, b) => b.updatedAt - a.updatedAt);
}

export function newestRunBySession(
  runs: readonly RunEntry[],
  sessionIds: ReadonlySet<string>,
): Map<string, RunEntry> {
  const newest = new Map<string, RunEntry>();
  for (const run of runs) {
    if (sessionIds.has(run.terminalSessionId) && !newest.has(run.terminalSessionId)) {
      newest.set(run.terminalSessionId, run);
    }
  }
  return newest;
}

export function joinRuns(
  sessions: readonly BoardRow[],
  progress: ProgressBody,
  nowMs: number,
): readonly BoardRow[] {
  const liveIds = new Set(sessions.map((row) => row.sessionId).filter((id): id is string => id !== undefined && id !== ""));
  const newest = newestRunBySession(visibleRuns(progress, nowMs), liveIds);
  return sessions.map((row) => {
    const run = row.sessionId === undefined ? undefined : newest.get(row.sessionId);
    if (run === undefined) return row;
    const view = runView(run, progress.phases);
    return {...row, tone: worstTone(row.tone, view.tone), run: view};
  });
}

export interface ComponentEntry {
  readonly id: string;
  readonly kind: string;
  readonly title: string;
  readonly status: string;
  readonly path: string;
  readonly digest: string;
  readonly entries: number | null;
  readonly detail: string;
  readonly updatedAt: number | null;
}

export interface ComponentsBody {
  readonly fetchedAt: number | null;
  readonly entries: readonly ComponentEntry[];
}

function componentEntry(raw: unknown): ComponentEntry | null {
  if (!isRecord(raw)) return null;
  const id = text(raw["id"]);
  const status = text(raw["status"]);
  if (id === "" || status === "") return null;
  return {
    id,
    kind: text(raw["kind"]),
    title: text(raw["title"]) || id,
    status,
    path: text(raw["path"]),
    digest: text(raw["digest"]),
    entries: count(raw["entries"]),
    detail: text(raw["detail"]),
    updatedAt: timeOf(raw["updatedAt"]),
  };
}

export function decodeComponents(body: unknown): ComponentsBody | null {
  if (!isRecord(body) || !Array.isArray(body["components"])) return null;
  const entries = (body["components"] as unknown[])
    .map(componentEntry)
    .filter((entry): entry is ComponentEntry => entry !== null);
  return {fetchedAt: timeOf(body["generatedAt"]), entries};
}

const COMPONENT_TONES: Readonly<Record<string, Tone>> = {
  installed: "green",
  drift: "amber",
  missing: "amber",
  starter: "gray",
};

export function componentTone(status: string): Tone {
  return COMPONENT_TONES[status.trim().toLowerCase()] ?? "gray";
}

function componentRow(entry: ComponentEntry, fetchedAt: number | null): BoardRow {
  const memory = entry.kind === "memory" && entry.entries !== null;
  return {
    id: `components:${entry.id}`,
    group: "components",
    groupText: entry.kind !== "" ? `${GROUP_LABEL.components} · ${entry.kind}` : GROUP_LABEL.components,
    component: entry.title,
    state: entry.status,
    tone: componentTone(entry.status),
    progress: null,
    detail: [entry.path, memory ? `${entry.entries} entries` : "", entry.digest, entry.detail]
      .filter((part) => part !== "")
      .join(" · "),
    updatedAt: entry.updatedAt ?? fetchedAt,
  };
}

export type Fetched<T> =
  | {readonly kind: "loading"}
  | {readonly kind: "ok"; readonly value: T}
  | {readonly kind: "error"; readonly reason: string; readonly status?: number};

export interface BoardSnapshot {
  readonly pipeline: Fetched<PipelineBody>;
  readonly checks: Fetched<ChecksBody>;
  readonly progress: Fetched<ProgressBody>;
  readonly components: Fetched<ComponentsBody>;
}

export const LOADING_SNAPSHOT: BoardSnapshot = {
  pipeline: {kind: "loading"},
  checks: {kind: "loading"},
  progress: {kind: "loading"},
  components: {kind: "loading"},
};

export interface BoardGroup {
  readonly id: GroupId;
  readonly label: string;
  readonly rows: readonly BoardRow[];
}

function feedRow(group: GroupId, fetched: Fetched<unknown>): BoardRow {
  const loading = fetched.kind === "loading";
  return {
    id: `${group}:feed`,
    group,
    groupText: GROUP_LABEL[group],
    component: `${GROUP_LABEL[group]} feed`,
    state: loading ? "loading" : "unknown",
    tone: "gray",
    progress: null,
    detail: fetched.kind === "error" ? `unavailable — ${fetched.reason}` : loading ? "loading" : "",
    updatedAt: null,
  };
}

function progressFeedRow(progress: Fetched<ProgressBody>, groupText: string): BoardRow | null {
  if (progress.kind !== "error") return null;
  return {
    id: "window:progress-feed",
    group: "window",
    groupText,
    component: "Progress feed",
    state: "unknown",
    tone: "gray",
    progress: null,
    detail: `unavailable — ${progress.reason}`,
    updatedAt: null,
  };
}

export function buildGroups(
  sessions: readonly BoardRow[],
  snapshot: BoardSnapshot,
  sessionsLabel: string = GROUP_LABEL.window,
  nowMs: number = Date.now(),
): BoardGroup[] {
  const {pipeline, checks, progress, components} = snapshot;
  const pipelineRows =
    pipeline.kind === "ok"
      ? pipeline.value.stages.map((stage) => stageRow(stage, pipeline.value.fetchedAt))
      : [feedRow("pipeline", pipeline)];
  const checkRows =
    checks.kind === "ok"
      ? checks.value.entries.map((entry) => checkRow(entry, checks.value.fetchedAt))
      : [feedRow("checks", checks)];
  const componentRows =
    components.kind === "ok"
      ? components.value.entries.map((entry) => componentRow(entry, components.value.fetchedAt))
      : [feedRow("components", components)];
  const progressRow = progressFeedRow(progress, sessionsLabel);
  const windowRows =
    progress.kind === "ok"
      ? joinRuns(sessions, progress.value, nowMs)
      : progressRow === null
        ? sessions
        : [...sessions, progressRow];
  return [
    {id: "window", label: sessionsLabel, rows: windowRows},
    {id: "pipeline", label: GROUP_LABEL.pipeline, rows: pipelineRows},
    {id: "checks", label: GROUP_LABEL.checks, rows: checkRows},
    {id: "components", label: GROUP_LABEL.components, rows: componentRows},
  ];
}

export type SortKey = "component" | "group" | "state" | "progress" | "detail" | "updated";
export type SortDir = "asc" | "desc";

export interface SortState {
  readonly key: SortKey | null;
  readonly dir: SortDir;
}

export const NO_SORT: SortState = {key: null, dir: "asc"};

export const COLUMNS: readonly {readonly key: SortKey; readonly label: string}[] = [
  {key: "component", label: "Component"},
  {key: "group", label: "Group"},
  {key: "state", label: "State"},
  {key: "progress", label: "Progress"},
  {key: "detail", label: "Detail"},
  {key: "updated", label: "Updated"},
];

export function nextSort(current: SortState, key: SortKey): SortState {
  if (current.key !== key) return {key, dir: "asc"};
  if (current.dir === "asc") return {key, dir: "desc"};
  return NO_SORT;
}

export function ariaSortOf(current: SortState, key: SortKey): "ascending" | "descending" | "none" {
  if (current.key !== key) return "none";
  return current.dir === "asc" ? "ascending" : "descending";
}

const TONE_RANK: Readonly<Record<Tone, number>> = {red: 0, amber: 1, gray: 2, green: 3};

function progressRank(row: BoardRow): number {
  return row.progress === null ? -1 : progressPercent(row.progress);
}

const COMPARATORS: Readonly<Record<SortKey, (a: BoardRow, b: BoardRow) => number>> = {
  component: (a, b) => a.component.localeCompare(b.component),
  group: (a, b) => a.groupText.localeCompare(b.groupText),
  state: (a, b) => TONE_RANK[a.tone] - TONE_RANK[b.tone] || a.state.localeCompare(b.state),
  progress: (a, b) => progressRank(a) - progressRank(b),
  detail: (a, b) => a.detail.localeCompare(b.detail),
  updated: (a, b) => (a.updatedAt ?? -1) - (b.updatedAt ?? -1),
};

function compareBy(key: SortKey, a: BoardRow, b: BoardRow): number {
  return COMPARATORS[key](a, b);
}

export function sortRows(rows: readonly BoardRow[], sort: SortState): BoardRow[] {
  const key = sort.key;
  if (key === null) return [...rows];
  const sign = sort.dir === "asc" ? 1 : -1;
  return rows
    .map((row, index) => ({row, index}))
    .sort((a, b) => sign * compareBy(key, a.row, b.row) || a.index - b.index)
    .map((entry) => entry.row);
}

export type ToneCounts = Readonly<Record<Tone, number>>;

export interface ViewGroup {
  readonly id: GroupId;
  readonly label: string;
  readonly rows: readonly BoardRow[];
  readonly total: number;
  readonly counts: ToneCounts;
}

export function countTones(rows: readonly BoardRow[]): ToneCounts {
  const counts: Record<Tone, number> = {green: 0, amber: 0, red: 0, gray: 0};
  for (const row of rows) counts[row.tone] += 1;
  return counts;
}

export function applyView(groups: readonly BoardGroup[], sort: SortState, redOnly: boolean): ViewGroup[] {
  return groups.map((group) => ({
    id: group.id,
    label: group.label,
    rows: sortRows(redOnly ? group.rows.filter((row) => row.tone === "red") : group.rows, sort),
    total: group.rows.length,
    counts: countTones(group.rows),
  }));
}

export function rowCountText(group: ViewGroup): string {
  const noun = group.total === 1 ? "row" : "rows";
  return group.rows.length === group.total ? `${group.total} ${noun}` : `${group.rows.length} of ${group.total} ${noun}`;
}

export function sameRows(a: readonly BoardRow[], b: readonly BoardRow[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  return a.every((row, index) => {
    const other = b[index];
    return (
      other !== undefined &&
      row.id === other.id &&
      row.component === other.component &&
      row.state === other.state &&
      row.tone === other.tone &&
      row.detail === other.detail &&
      row.href === other.href &&
      row.updatedAt === other.updatedAt
    );
  });
}

export const RATIO_DEFAULT = 0.5;
export const RATIO_MIN = 0.15;
export const RATIO_MAX = 0.85;
export const RATIO_STEP = 0.05;

export function clampRatio(value: unknown): number {
  if (typeof value !== "number" || !Number.isFinite(value)) return RATIO_DEFAULT;
  return Math.round(Math.max(RATIO_MIN, Math.min(RATIO_MAX, value)) * 1000) / 1000;
}

export interface BoardLayout {
  readonly ratio: number;
  readonly collapsed: boolean;
}

export const DEFAULT_LAYOUT: BoardLayout = {ratio: RATIO_DEFAULT, collapsed: true};

export interface LayoutPatch {
  readonly ratio?: number;
  readonly collapsed?: boolean;
}

export function dividerKeyAction(key: string, layout: BoardLayout): LayoutPatch | null {
  switch (key) {
    case "ArrowUp":
      return {ratio: clampRatio(layout.ratio - RATIO_STEP), collapsed: false};
    case "ArrowDown":
      return {ratio: clampRatio(layout.ratio + RATIO_STEP), collapsed: false};
    case "Home":
      return {ratio: RATIO_MIN, collapsed: false};
    case "End":
      return {ratio: RATIO_MAX, collapsed: false};
    case "Enter":
      return {collapsed: !layout.collapsed};
    default:
      return null;
  }
}

export const BOARD_PREF_KEY = "factory_board_layout";

export function decodeLayout(prefs: unknown): BoardLayout | null {
  if (!isRecord(prefs)) return null;
  const saved = prefs[BOARD_PREF_KEY];
  if (!isRecord(saved)) return null;
  const collapsed = saved["collapsed"];
  return {
    ratio: clampRatio(saved["ratio"]),
    collapsed: typeof collapsed === "boolean" ? collapsed : DEFAULT_LAYOUT.collapsed,
  };
}
