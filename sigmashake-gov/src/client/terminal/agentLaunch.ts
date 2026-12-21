import { after, delay } from "../lib/timers";
import { csrfHeaders } from "../lib/csrf";

export interface AgentRegistryEntry {
  id: string;
  label: string;
  bin: string;
  launch: string;
  available: boolean;
}

export function isAgentRegistryEntry(value: unknown): value is AgentRegistryEntry {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["id"] === "string" &&
    typeof v["label"] === "string" &&
    typeof v["bin"] === "string" &&
    typeof v["launch"] === "string" &&
    typeof v["available"] === "boolean"
  );
}

export interface AgentLaunchResult {
  available: boolean;
  launchCmd: string;
  customPathStale?: boolean;
  registryDown?: boolean;
}

export interface AgentLaunchDeps {
  fetch?: (input: string, init?: RequestInit) => Promise<Response>;
  sleep?: (ms: number) => Promise<void>;
  retryDelayMs?: number;
}

const DEFAULT_RETRY_DELAY_MS = 400;

function defaultFetch(input: string, init?: RequestInit): Promise<Response> {
  return fetch(input, init);
}

function defaultSleep(ms: number): Promise<void> {
  return delay(ms);
}

export async function fetchAgentRegistry(
  deps: AgentLaunchDeps = {},
): Promise<AgentRegistryEntry[] | null> {
  const doFetch = deps.fetch ?? defaultFetch;
  try {
    const resp = await doFetch("/api/terminal/agents", {
      headers: { ...csrfHeaders() },
    });
    if (!resp.ok) return null;
    const value = await resp.json() as unknown;
    if (typeof value !== "object" || value === null) return null;
    const agents = (value as Record<string, unknown>)["agents"];
    if (!Array.isArray(agents) || !agents.every(isAgentRegistryEntry)) return null;
    return agents;
  } catch {
    return null;
  }
}

async function fetchAgentRegistryWithRetry(
  deps: AgentLaunchDeps,
): Promise<AgentRegistryEntry[] | null> {
  const first = await fetchAgentRegistry(deps);
  if (first !== null) return first;
  const sleep = deps.sleep ?? defaultSleep;
  await sleep(deps.retryDelayMs ?? DEFAULT_RETRY_DELAY_MS);
  return fetchAgentRegistry(deps);
}

type CustomPathOutcome =
  | { kind: "ok"; launch: string }
  | { kind: "stale" }
  | { kind: "unknown" };

async function resolveCustomPath(
  agentId: string,
  customPath: string,
  deps: AgentLaunchDeps,
): Promise<CustomPathOutcome> {
  const doFetch = deps.fetch ?? defaultFetch;
  try {
    const resp = await doFetch("/api/terminal/agents/resolve", {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body: JSON.stringify({ id: agentId, path: customPath }),
    });
    if (!resp.ok) return { kind: "unknown" };
    const data = await resp.json() as unknown;
    if (typeof data !== "object" || data === null) return { kind: "unknown" };
    const d = data as Record<string, unknown>;
    if (typeof d["available"] !== "boolean") return { kind: "unknown" };
    if (!d["available"]) return { kind: "stale" };
    if (typeof d["launch"] !== "string" || d["launch"] === "") return { kind: "unknown" };
    return { kind: "ok", launch: d["launch"] };
  } catch {
    return { kind: "unknown" };
  }
}

export async function resolveAgentLaunch(
  agentId: string,
  customPath: string | undefined,
  deps: AgentLaunchDeps = {},
): Promise<AgentLaunchResult> {
  let customPathStale = false;

  if (customPath) {
    const outcome = await resolveCustomPath(agentId, customPath, deps);
    if (outcome.kind === "ok") return { available: true, launchCmd: outcome.launch };
    if (outcome.kind === "stale") customPathStale = true;
  }

  const agents = await fetchAgentRegistryWithRetry(deps);
  if (agents === null) {
    const result: AgentLaunchResult = {
      available: true,
      launchCmd: agentId,
      registryDown: true,
    };
    if (customPathStale) result.customPathStale = true;
    return result;
  }

  const entry = agents.find((a) => a.id === agentId);
  if (!entry) return { available: false, launchCmd: agentId };

  const result: AgentLaunchResult = {
    available: entry.available,
    launchCmd: entry.launch,
  };
  if (customPathStale) result.customPathStale = true;
  return result;
}

export function agentLaunchNotice(
  result: AgentLaunchResult,
  agentId: string,
): string | null {
  if (!result.available) return `'${agentId}' not found on PATH — nothing launched`;
  if (result.customPathStale) {
    return `Saved custom path for '${agentId}' no longer exists — using '${agentId}' from PATH`;
  }
  return null;
}

export function flashNotice(
  setNotice: (text: string | null) => void,
  text: string,
  ms = 6_000,
): void {
  setNotice(text);
  after(ms, () => setNotice(null));
}

export function announceLaunch(
  launch: AgentLaunchResult,
  agentId: string,
  setNotice: (text: string | null) => void,
): boolean {
  const note = agentLaunchNotice(launch, agentId);
  if (note !== null) flashNotice(setNotice, note);
  return launch.available;
}
