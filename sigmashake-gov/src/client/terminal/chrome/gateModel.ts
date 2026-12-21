import { csrfHeaders } from "../../lib/csrf";
import { fetchApiResult } from "../apiResult";
import { allLeaves } from "../paneTree";
import type { MuxState } from "../paneTree";

export const GATE_STATE_URL = "/api/terminal/gate-state";
export const GATE_FAIL_BACKOFF_MS = 30_000;
export const GATE_POLL_MS = 5_000;

export type GateName = "build" | "test" | "push";
export type GateJobState = "queued" | "running" | "passed" | "failed" | "timeout";
export type GateVenue = "local" | "mac" | "cloud";

export interface GateJob {
  gate: GateName;
  job: string;
  state: GateJobState;
  position: number | null;
  venues: GateVenue[];
  resultVenue: GateVenue | null;
  hedgeFailed: GateVenue[];
  sinceMs: number;
  term: string;
  startedMs: number;
  localRun: boolean;
  remoteWin: boolean;
  seat: string;
  session: string;
  url: string;
}

export type GatePanes = Readonly<Record<string, readonly GateJob[]>>;

export const NO_GATE_PANES: GatePanes = Object.freeze({});

export interface GateFeed {
  panes: GatePanes;
  jobs: readonly GateJob[];
}

export const NO_GATE_FEED: GateFeed = Object.freeze({ panes: NO_GATE_PANES, jobs: Object.freeze([]) });

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function asGate(v: unknown): GateName | null {
  return v === "build" || v === "test" || v === "push" ? v : null;
}

function asState(v: unknown): GateJobState | null {
  return v === "queued" || v === "running" || v === "passed" || v === "failed" || v === "timeout"
    ? v
    : null;
}

function asVenue(v: unknown): GateVenue | null {
  return v === "local" || v === "mac" || v === "cloud" ? v : null;
}

function parseVenueList(raw: unknown): GateVenue[] {
  const out: GateVenue[] = [];
  if (!Array.isArray(raw)) return out;
  for (const item of raw) {
    const venue = asVenue(item);
    if (venue !== null && !out.includes(venue)) out.push(venue);
  }
  return out;
}

function parsePosition(v: unknown): number | null {
  return typeof v === "number" && Number.isInteger(v) && v >= 1 ? v : null;
}

function parseName(v: unknown): string {
  return typeof v === "string" && v.length <= 128 ? v : "";
}

export function safeGateUrl(raw: unknown): string {
  if (typeof raw !== "string" || raw === "" || raw.length > 2048) return "";
  try {
    const u = new URL(raw);
    return u.protocol === "https:" && u.host !== "" && u.username === "" && u.password === "" ? u.href : "";
  } catch {
    return "";
  }
}

function parseJob(v: unknown): GateJob | null {
  if (!isRecord(v)) return null;
  const gate = asGate(v["gate"]);
  const state = asState(v["state"]);
  if (gate === null || state === null) return null;
  const sinceMs = v["since_ms"];
  const startedMs = v["started_ms"];
  return {
    gate,
    state,
    job: typeof v["job"] === "string" ? v["job"] : "",
    position: parsePosition(v["position"]),
    venues: parseVenueList(v["venues"]),
    resultVenue: asVenue(v["result_venue"]),
    hedgeFailed: parseVenueList(v["hedge_failed"]),
    sinceMs: typeof sinceMs === "number" && Number.isFinite(sinceMs) ? sinceMs : 0,
    term: parseName(v["term"]),
    startedMs: typeof startedMs === "number" && Number.isFinite(startedMs) ? startedMs : 0,
    localRun: v["local_run"] === true,
    remoteWin: v["remote_win"] === true,
    seat: parseName(v["seat"]),
    session: parseName(v["session"]),
    url: safeGateUrl(v["url"]),
  };
}

function parseJobList(raw: unknown): GateJob[] {
  return Array.isArray(raw) ? raw.map(parseJob).filter((j): j is GateJob => j !== null) : [];
}

export function parseGateState(raw: unknown): GateFeed | null {
  if (!isRecord(raw) || !isRecord(raw["panes"])) return null;
  const panes: Record<string, GateJob[]> = {};
  for (const [paneId, list] of Object.entries(raw["panes"])) {
    const jobs = parseJobList(list);
    if (jobs.length > 0) panes[paneId] = jobs;
  }
  return { panes, jobs: parseJobList(raw["jobs"]).filter((j) => j.gate === "test") };
}

export type GateFetchResult =
  | { ok: true; feed: GateFeed }
  | { ok: false };

export async function fetchGateState(signal?: AbortSignal): Promise<GateFetchResult> {
  const result = await fetchApiResult<unknown>(
    GATE_STATE_URL,
    { headers: { ...csrfHeaders() }, signal: signal ?? null },
    (_v: unknown): _v is unknown => true,
  );
  if (result.kind !== "success") return { ok: false };
  const feed = parseGateState(result.data);
  return feed === null ? { ok: false } : { ok: true, feed };
}

export function gateFetchAllowed(now: number, failedAt: number | null): boolean {
  return failedAt === null || now - failedAt >= GATE_FAIL_BACKOFF_MS;
}

export interface GateReaderDeps {
  fetchState: (signal: AbortSignal) => Promise<GateFetchResult>;
  now: () => number;
  setTimer: (fn: () => void, ms: number) => () => void;
  onFeed: (feed: GateFeed) => void;
}

export interface GateReader {
  request: () => void;
  dispose: () => void;
}

export function createGateReader(deps: GateReaderDeps): GateReader {
  let failedAt: number | null = null;
  let cancelTimer: (() => void) | null = null;
  let controller: AbortController | null = null;
  let disposed = false;

  const finishRead = (result: GateFetchResult): void => {
    if (result.ok) {
      failedAt = null;
      deps.onFeed(result.feed);
      return;
    }
    failedAt = deps.now();
    deps.onFeed(NO_GATE_FEED);
  };

  const startRead = (): void => {
    controller?.abort();
    const mine = new AbortController();
    controller = mine;
    void deps.fetchState(mine.signal).then((result) => {
      if (!mine.signal.aborted) finishRead(result);
    });
  };

  const keepAsk = (now: number): void => {
    if (cancelTimer !== null || failedAt === null) return;
    cancelTimer = deps.setTimer(() => {
      cancelTimer = null;
      request();
    }, failedAt + GATE_FAIL_BACKOFF_MS - now);
  };

  const request = (): void => {
    if (disposed) return;
    const now = deps.now();
    if (!gateFetchAllowed(now, failedAt)) {
      keepAsk(now);
      return;
    }
    cancelTimer?.();
    cancelTimer = null;
    startRead();
  };

  const dispose = (): void => {
    disposed = true;
    cancelTimer?.();
    cancelTimer = null;
    controller?.abort();
    controller = null;
  };

  return { request, dispose };
}

export interface GatePollDeps {
  request: () => void;
  setRepeat: (fn: () => void, ms: number) => () => void;
  isVisible: () => boolean;
  onVisibilityChange: (fn: () => void) => () => void;
  gate?: (release: () => void) => () => void;
}

export function startGatePolling(deps: GatePollDeps): () => void {
  let released = deps.gate === undefined;
  let stopped = false;
  const ask = (): void => {
    if (released && !stopped) deps.request();
  };
  const cancelGate = deps.gate?.(() => {
    if (stopped) return;
    released = true;
    deps.request();
  });
  if (deps.gate === undefined) deps.request();
  const stopRepeat = deps.setRepeat(() => {
    if (deps.isVisible()) ask();
  }, GATE_POLL_MS);
  const stopVisibility = deps.onVisibilityChange(() => {
    if (deps.isVisible()) ask();
  });
  return () => {
    stopped = true;
    cancelGate?.();
    stopRepeat();
    stopVisibility();
  };
}

function jobRank(j: GateJob): number {
  if (j.state === "running") return 0;
  if (j.state === "queued") return 1;
  if (j.state === "failed" || j.state === "timeout") return 2;
  return 3;
}

function moreActive(a: GateJob, b: GateJob): boolean {
  const ra = jobRank(a);
  const rb = jobRank(b);
  if (ra !== rb) return ra < rb;
  if (ra === 1 && a.position !== null && b.position !== null && a.position !== b.position) {
    return a.position < b.position;
  }
  return a.sinceMs > b.sinceMs;
}

export function pickGateJob(
  paneIds: readonly string[],
  panes: GatePanes,
): GateJob | undefined {
  let best: GateJob | undefined;
  for (const id of paneIds) {
    for (const job of panes[id] ?? []) {
      if (best === undefined || moreActive(job, best)) best = job;
    }
  }
  return best;
}

export function pickWindowGateJobs(
  mux: Pick<MuxState, "windows">,
  panes: GatePanes,
): Record<string, GateJob> {
  const out: Record<string, GateJob> = {};
  for (const win of mux.windows) {
    const job = pickGateJob(
      allLeaves(win.root).map((l) => l.sessionId),
      panes,
    );
    if (job !== undefined) out[win.id] = job;
  }
  return out;
}

function listGroup(j: GateJob): number {
  return j.state === "running" ? 0 : j.state === "queued" ? 1 : 2;
}

function compareListJobs(a: GateJob, b: GateJob): number {
  const ga = listGroup(a);
  const gb = listGroup(b);
  if (ga !== gb) return ga - gb;
  if (ga === 1 && a.position !== null && b.position !== null && a.position !== b.position) {
    return a.position - b.position;
  }
  return b.sinceMs - a.sinceMs;
}

export function listGateJobs(paneIds: readonly string[], jobs: readonly GateJob[]): GateJob[] {
  const ids = new Set(paneIds);
  return jobs.filter((j) => ids.has(j.term)).sort(compareListJobs);
}

export function pickWindowGateLists(
  mux: Pick<MuxState, "windows">,
  jobs: readonly GateJob[],
): Record<string, GateJob[]> {
  const out: Record<string, GateJob[]> = {};
  if (jobs.length === 0) return out;
  for (const win of mux.windows) {
    const list = listGateJobs(
      allLeaves(win.root).map((l) => l.sessionId),
      jobs,
    );
    if (list.length > 0) out[win.id] = list;
  }
  return out;
}

export type GateBarMode = "determinate" | "indeterminate" | "done";

export interface GateBarLabel {
  text: string;
  aria: string;
  mode: GateBarMode;
  percent: number | null;
}

const VENUE_TEXT: Record<GateVenue, string> = { local: "local", mac: "macOS", cloud: "cloud" };
const VENUE_ARIA: Record<GateVenue, string> = { local: "local", mac: "macOS", cloud: "the cloud" };

const GATE_WORD: Record<GateName, string> = { build: "Build", test: "Test", push: "Push" };
const RUNNING_WORD: Record<GateName, string> = {
  build: "Building",
  test: "Testing",
  push: "Pushing",
};

const QUEUED_MIN_PERCENT = 8;

function venueList(venues: readonly GateVenue[], names: Record<GateVenue, string>, join: string): string {
  return venues.map((v) => names[v]).join(join);
}

function textVenues(job: GateJob): readonly GateVenue[] {
  if (job.gate === "push") return [];
  if (job.state === "running") return job.venues;
  if (job.resultVenue !== null) return [job.resultVenue];
  return [];
}

function withVenues(head: string, venues: readonly GateVenue[]): string {
  return venues.length === 0 ? head : `${head} · ${venueList(venues, VENUE_TEXT, " + ")}`;
}

function ariaVenues(venues: readonly GateVenue[], prefix: string): string {
  return venues.length === 0 ? "" : ` ${prefix} ${venueList(venues, VENUE_ARIA, " and ")}`;
}

function hedgeNote(job: GateJob): string {
  if (job.hedgeFailed.length === 0) return "";
  if (job.state !== "queued" && job.state !== "running") return "";
  return `${venueList(job.hedgeFailed, VENUE_TEXT, " + ")} failed`;
}

function withNote(text: string, note: string): string {
  return note === "" ? text : `${text} (${note})`;
}

function ariaNote(aria: string, note: string): string {
  return note === "" ? aria : `${aria} (${note})`;
}

export function gateLabel(job: GateJob): GateBarLabel {
  const gate = GATE_WORD[job.gate];
  const venues = textVenues(job);
  const note = hedgeNote(job);
  switch (job.state) {
    case "queued": {
      const pos = job.position;
      return {
        text: withNote(pos === null ? `Queued · ${job.gate}` : `Queued #${pos} · ${job.gate}`, note),
        aria: ariaNote(
          pos === null
            ? `${gate} gate: queued, waiting for a slot`
            : `${gate} gate: queued, position ${pos}`,
          note,
        ),
        mode: "determinate",
        percent: pos === null ? QUEUED_MIN_PERCENT : Math.max(QUEUED_MIN_PERCENT, Math.round(100 / pos)),
      };
    }
    case "running":
      return {
        text: withNote(withVenues(RUNNING_WORD[job.gate], venues), note),
        aria: ariaNote(
          `${gate} gate: ${RUNNING_WORD[job.gate].toLowerCase()}${ariaVenues(venues, "on")}`,
          note,
        ),
        mode: "indeterminate",
        percent: null,
      };
    case "passed":
      return {
        text: withVenues("Passed", venues),
        aria: `${gate} gate: passed${ariaVenues(venues, "- the result came from")}`,
        mode: "done",
        percent: 100,
      };
    case "failed":
      return {
        text: withVenues("Failed", venues),
        aria: `${gate} gate: failed${ariaVenues(venues, "- the result came from")}`,
        mode: "done",
        percent: 100,
      };
    case "timeout":
      return {
        text: "Timed out",
        aria: `${gate} gate: timed out`,
        mode: "done",
        percent: 100,
      };
  }
}

export interface GateRowVenue {
  venue: GateVenue;
  text: string;
}

export interface GateRow {
  venues: GateRowVenue[];
  lane: string;
  stateText: string;
  elapsed: string;
  queueText: string | null;
  url: string | null;
  summary: string;
}

export function formatGateElapsed(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const sec = total % 60;
  const two = (n: number): string => String(n).padStart(2, "0");
  if (h > 0) return `${h}h ${two(m)}m`;
  if (m > 0) return `${m}m ${two(sec)}s`;
  return `${sec}s`;
}

function rowVenues(job: GateJob): GateVenue[] {
  if (job.state === "running") {
    const out = job.venues.filter((v) => v !== "local" || job.localRun);
    return out.length > 0 ? out : ["local"];
  }
  if (job.resultVenue !== null) return [job.resultVenue];
  return ["local"];
}

function rowStateText(job: GateJob): string {
  if (job.state === "passed" && job.remoteWin) return "remote win";
  return job.state;
}

function rowLane(job: GateJob, venues: readonly GateVenue[]): string {
  if (job.seat === "" || job.seat === "mac" || !venues.some((v) => v !== "local")) return "";
  return job.seat;
}

export function gateRow(job: GateJob, now: number): GateRow {
  const venues = rowVenues(job);
  const ended = job.state !== "queued" && job.state !== "running";
  const end = ended ? job.sinceMs : now;
  const elapsed = job.startedMs > 0 ? formatGateElapsed(end - job.startedMs) : "";
  const queueText =
    job.state === "queued" ? (job.position === null ? "in queue" : `#${job.position} in queue`) : null;
  const stateText = rowStateText(job);
  const names = venues.map((v) => VENUE_TEXT[v]).join(" + ");
  const parts = [names, stateText];
  if (queueText !== null) parts.push(queueText);
  if (elapsed !== "") parts.push(elapsed);
  return {
    venues: venues.map((v) => ({ venue: v, text: VENUE_TEXT[v] })),
    lane: rowLane(job, venues),
    stateText,
    elapsed,
    queueText,
    url: safeGateUrl(job.url) || null,
    summary: parts.join(", "),
  };
}
