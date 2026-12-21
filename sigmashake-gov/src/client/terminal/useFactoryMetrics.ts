import {after} from "../lib/timers";
import {afterFirstPaneUsable} from "../lib/bootGate";
import {useEffect, useMemo, useState} from "react";
import {csrfHeaders} from "../lib/csrf";

export const FACTORY_METRIC_UNKNOWN = "unknown" as const;
export type FactoryMetricValue = number | typeof FACTORY_METRIC_UNKNOWN;

export interface FactoryDecisionMetrics {
  allowed: number;
  blocked: number;
  asks: number;
  force: number;
  total: number;
}

export interface FactoryMetricInputs {
  liveSessions: number | null;
  dormantSessions: number | null;
  agents: number | null;
  workspaces: number | null;
}

export interface FactoryMetrics {
  decisionsAvailable: boolean;
  allowed: FactoryMetricValue;
  blocked: FactoryMetricValue;
  asks: FactoryMetricValue;
  force: FactoryMetricValue;
  total: FactoryMetricValue;
  sessions: FactoryMetricValue;
  dormantSessions: FactoryMetricValue;
  agents: FactoryMetricValue;
  workspaces: FactoryMetricValue;
}

interface MetricsResponse {
  available: boolean;
  decisions?: {
    allow: number;
    block: number;
    ask: number;
    force: number;
  };
  total?: number;
}

export interface VisibilitySource {
  hidden: boolean;
  addEventListener(
    type: "visibilitychange",
    listener: () => void,
  ): void;
  removeEventListener(
    type: "visibilitychange",
    listener: () => void,
  ): void;
}

export interface FactoryMetricsPoller {
  start(): void;
  stop(): void;
  refresh(): Promise<void>;
}

interface PollerOptions {
  onDecisions: (decisions: FactoryDecisionMetrics | null) => void;
  fetchImpl?: typeof fetch;
  visibility?: VisibilitySource;
  pollIntervalMs?: number;
  requestTimeoutMs?: number;
  bootstrapWhenHidden?: boolean;
}

export interface FactoryMetricInputRequests {
  sessions: Promise<{
    liveSessions: number;
    dormantSessions: number;
  } | null>;
  agents: Promise<number | null>;
  workspaces: Promise<number | null>;
}

const DEFAULT_POLL_INTERVAL_MS = 5_000;
const DEFAULT_REQUEST_TIMEOUT_MS = 4_000;

function known(value: number | null): FactoryMetricValue {
  return value === null ? FACTORY_METRIC_UNKNOWN : value;
}

export function mapFactoryMetrics(
  decisions: FactoryDecisionMetrics | null,
  inputs: FactoryMetricInputs,
): FactoryMetrics {
  const pick = (key: keyof FactoryDecisionMetrics): FactoryMetricValue =>
    decisions?.[key] ?? FACTORY_METRIC_UNKNOWN;
  return {
    decisionsAvailable: decisions !== null,
    allowed: pick("allowed"),
    blocked: pick("blocked"),
    asks: pick("asks"),
    force: pick("force"),
    total: pick("total"),
    sessions: known(inputs.liveSessions),
    dormantSessions: known(inputs.dormantSessions),
    agents: known(inputs.agents),
    workspaces: known(inputs.workspaces),
  };
}

export function settleFactoryMetricInputs(
  requests: FactoryMetricInputRequests,
  onPatch: (patch: Partial<FactoryMetricInputs>) => void,
): void {
  void requests.sessions.then((sessions) => {
    if (sessions !== null) onPatch(sessions);
  }).catch(() => {});
  void requests.agents.then((agents) => {
    if (agents !== null) onPatch({agents});
  }).catch(() => {});
  void requests.workspaces.then((workspaces) => {
    if (workspaces !== null) onPatch({workspaces});
  }).catch(() => {});
}

function isFiniteCount(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0;
}

export function decodeMetrics(value: unknown): FactoryDecisionMetrics | null {
  if (typeof value !== "object" || value === null) return null;
  const response = value as MetricsResponse;
  if (response.available !== true) return null;
  const decisions = response.decisions;
  if (
    !decisions ||
    !isFiniteCount(decisions.allow) ||
    !isFiniteCount(decisions.block) ||
    !isFiniteCount(decisions.ask) ||
    !isFiniteCount(decisions.force) ||
    !isFiniteCount(response.total)
  ) {
    return null;
  }
  return {
    allowed: decisions.allow,
    blocked: decisions.block,
    asks: decisions.ask,
    force: decisions.force,
    total: response.total,
  };
}

interface PollerState {
  onDecisions: PollerOptions["onDecisions"];
  fetchImpl: typeof fetch;
  visibility: NonNullable<PollerOptions["visibility"]>;
  intervalMs: number;
  requestTimeoutMs: number;
  active: boolean;
  inFlight: boolean;
  timer: (() => void) | null;
  requestController: AbortController | null;
  refreshAfterFlight: boolean;
  hasLastGood: boolean;
  consecutiveTransportFailures: number;
}

function recordTransportFailure(st: PollerState): void {
  st.consecutiveTransportFailures++;
  if (
    st.active &&
    st.hasLastGood &&
    st.consecutiveTransportFailures >= 4
  ) {
    st.hasLastGood = false;
    st.onDecisions(null);
  }
}

function dropDecisions(st: PollerState): void {
  st.hasLastGood = false;
  if (st.active) st.onDecisions(null);
}

function clearPollTimer(st: PollerState): void {
  if (st.timer !== null) {
    st.timer();
    st.timer = null;
  }
}

function schedule(st: PollerState): void {
  clearPollTimer(st);
  if (!st.active || st.visibility.hidden) return;
  st.timer = after(st.intervalMs, () => {
    st.timer = null;
    void refresh(st);
  });
}

type MetricsOutcome = { kind: "skip" } | { kind: "ok"; decoded: FactoryDecisionMetrics | null };

async function requestMetrics(st: PollerState, controller: AbortController): Promise<MetricsOutcome> {
  let response: Response;
  const { fetchImpl } = st;
  try {
    response = await fetchImpl("/api/terminal/metrics", {
      headers: {...csrfHeaders()},
      signal: controller.signal,
    });
  } catch {
    recordTransportFailure(st);
    return { kind: "skip" };
  }

  if (!response.ok) {
    dropDecisions(st);
    return { kind: "skip" };
  }

  try {
    return { kind: "ok", decoded: decodeMetrics(await response.json() as unknown) };
  } catch (error) {
    if (error instanceof SyntaxError) dropDecisions(st);
    else recordTransportFailure(st);
    return { kind: "skip" };
  }
}

function applyDecoded(st: PollerState, decoded: FactoryDecisionMetrics | null): void {
  if (!st.active) return;
  if (decoded === null) {
    st.hasLastGood = false;
    st.onDecisions(null);
    return;
  }
  st.consecutiveTransportFailures = 0;
  st.hasLastGood = true;
  st.onDecisions(decoded);
}

async function refreshWithVisibility(st: PollerState, allowHidden: boolean): Promise<void> {
  if (
    !st.active ||
    (!allowHidden && st.visibility.hidden) ||
    st.inFlight
  ) return;
  st.inFlight = true;
  const controller = new AbortController();
  st.requestController = controller;
  const cancelTimeout = after(st.requestTimeoutMs, () => controller.abort());
  try {
    const outcome = await requestMetrics(st, controller);
    if (outcome.kind === "ok") applyDecoded(st, outcome.decoded);
  } finally {
    cancelTimeout();
    if (st.requestController === controller) st.requestController = null;
    st.inFlight = false;
    if (st.refreshAfterFlight && st.active && !st.visibility.hidden) {
      st.refreshAfterFlight = false;
      void refresh(st);
    } else {
      schedule(st);
    }
  }
}

async function refresh(st: PollerState): Promise<void> {
  await refreshWithVisibility(st, false);
}

function handleVisibilityChange(st: PollerState): void {
  clearPollTimer(st);
  if (!st.active) return;
  if (st.visibility.hidden) {
    st.requestController?.abort();
    return;
  }
  if (st.inFlight) {
    st.refreshAfterFlight = true;
    return;
  }
  void refresh(st);
}

export function createFactoryMetricsPoller({
  onDecisions,
  fetchImpl = fetch,
  visibility = document,
  pollIntervalMs = DEFAULT_POLL_INTERVAL_MS,
  requestTimeoutMs = DEFAULT_REQUEST_TIMEOUT_MS,
  bootstrapWhenHidden = false,
}: PollerOptions): FactoryMetricsPoller {
  const st: PollerState = {
    onDecisions,
    fetchImpl,
    visibility,
    intervalMs: Math.max(DEFAULT_POLL_INTERVAL_MS, pollIntervalMs),
    requestTimeoutMs,
    active: false,
    inFlight: false,
    timer: null,
    requestController: null,
    refreshAfterFlight: false,
    hasLastGood: false,
    consecutiveTransportFailures: 0,
  };
  const onVisibilityChange = () => handleVisibilityChange(st);

  return {
    start() {
      if (st.active) return;
      st.active = true;
      visibility.addEventListener("visibilitychange", onVisibilityChange);
      if (!visibility.hidden) void refresh(st);
      else if (bootstrapWhenHidden) void refreshWithVisibility(st, true);
    },
    stop() {
      if (!st.active) return;
      st.active = false;
      st.refreshAfterFlight = false;
      clearPollTimer(st);
      visibility.removeEventListener("visibilitychange", onVisibilityChange);
      st.requestController?.abort();
      st.requestController = null;
    },
    refresh: () => refresh(st),
  };
}

export function startMetricsWhenGateOpens(
  poller: FactoryMetricsPoller,
  gate: (release: () => void) => () => void = afterFirstPaneUsable,
): () => void {
  const cancel = gate(() => poller.start());
  return () => {
    cancel();
    poller.stop();
  };
}

export function useFactoryMetrics(
  inputs: FactoryMetricInputs,
): FactoryMetrics {
  const [decisions, setDecisions] =
    useState<FactoryDecisionMetrics | null>(null);

  useEffect(() => {
    const poller = createFactoryMetricsPoller({
      onDecisions: setDecisions,
      bootstrapWhenHidden:
        typeof window !== "undefined" &&
        typeof window.__TERMINAL_TOKEN__ === "string" &&
        window.__TERMINAL_TOKEN__.length > 0,
    });
    return startMetricsWhenGateOpens(poller);
  }, []);

  return useMemo(
    () => mapFactoryMetrics(decisions, inputs),
    [decisions, inputs],
  );
}
