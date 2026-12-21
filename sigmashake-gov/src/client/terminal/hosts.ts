import { csrfHeaders } from "../lib/csrf";
import { fetchApiResult, type ApiResult } from "./apiResult";

export interface LocalHostInfo {
  hostname: string;
  os: string;
  arch: string;
  version: string;
}

function isLocalHostInfo(value: unknown): value is LocalHostInfo {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["hostname"] === "string" &&
    typeof v["os"] === "string" &&
    typeof v["arch"] === "string" &&
    typeof v["version"] === "string"
  );
}

export async function fetchLocalHost(
  signal?: AbortSignal,
): Promise<ApiResult<LocalHostInfo>> {
  return fetchApiResult(
    "/api/terminal/host",
    { headers: { ...csrfHeaders() }, signal: signal ?? null },
    isLocalHostInfo,
  );
}

export type HostPlatform = "linux" | "darwin" | "windows" | "";

export interface HostSessionInfo {
  id: string;
  title: string;
  cwd: string;
  agent: string;
  dormant: boolean;
  os: string;
  host: string;
  claudeAccount?: string | undefined;
  governed?: boolean | undefined;
  created?: string | undefined;
  updated?: string | undefined;
}

type FieldType = "string" | "boolean" | "number";

function hasFieldTypes(v: Record<string, unknown>, types: Readonly<Record<string, FieldType>>): boolean {
  return Object.entries(types).every(([key, type]) => typeof v[key] === type);
}

function optionalType(v: Record<string, unknown>, key: string, type: FieldType): boolean {
  return v[key] === undefined || typeof v[key] === type;
}

const SESSION_FIELD_TYPES: Readonly<Record<string, FieldType>> = {
  id: "string",
  title: "string",
  cwd: "string",
  agent: "string",
  dormant: "boolean",
  os: "string",
  host: "string",
};

function isHostSessionInfo(value: unknown): value is HostSessionInfo {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    hasFieldTypes(v, SESSION_FIELD_TYPES) &&
    optionalType(v, "claudeAccount", "string") &&
    optionalType(v, "governed", "boolean") &&
    optionalType(v, "created", "string") &&
    optionalType(v, "updated", "string")
  );
}

export interface HostProbe {
  ok: boolean;
  sessions: HostSessionInfo[];
  error: string;
  warning: string;
  latency_ms: number;
  probed_at: number;
}

function isHostProbe(value: unknown): value is HostProbe {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["ok"] === "boolean" &&
    Array.isArray(v["sessions"]) &&
    v["sessions"].every(isHostSessionInfo) &&
    typeof v["error"] === "string" &&
    typeof v["warning"] === "string" &&
    typeof v["latency_ms"] === "number" &&
    typeof v["probed_at"] === "number"
  );
}

export interface HostEntry {
  name: string;
  platform: HostPlatform;
  status: string;
  transport: string;
  self: boolean;
  last_seen: number;
  repoRoot?: string | undefined;
  probe: HostProbe;
}

function isHostPlatform(value: unknown): value is HostPlatform {
  return value === "linux" || value === "darwin" || value === "windows" || value === "";
}

const ENTRY_FIELD_TYPES: Readonly<Record<string, FieldType>> = {
  name: "string",
  status: "string",
  transport: "string",
  self: "boolean",
  last_seen: "number",
};

function isHostEntry(value: unknown): value is HostEntry {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    hasFieldTypes(v, ENTRY_FIELD_TYPES) &&
    isHostPlatform(v["platform"]) &&
    optionalType(v, "repoRoot", "string") &&
    isHostProbe(v["probe"])
  );
}

export interface MeshStatus {
  reachable: boolean;
  url: string;
  error: string;
}

function isMeshStatus(value: unknown): value is MeshStatus {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v["reachable"] === "boolean" &&
    typeof v["url"] === "string" &&
    typeof v["error"] === "string"
  );
}

export interface BoardStatus {
  reachable: boolean;
  url: string;
  error: string;
}

function isBoardStatus(value: unknown): value is BoardStatus {
  return isMeshStatus(value);
}

export interface WorkClaim {
  host: string;
  agent: string;
  subject: string;
  work_id: string;
  path_count: number;
  ts: number;
  expires_at: number;
}

const WORK_FIELD_TYPES: Readonly<Record<string, FieldType>> = {
  host: "string",
  agent: "string",
  subject: "string",
  work_id: "string",
  path_count: "number",
  ts: "number",
  expires_at: "number",
};

function isWorkClaim(value: unknown): value is WorkClaim {
  if (typeof value !== "object" || value === null) return false;
  return hasFieldTypes(value as Record<string, unknown>, WORK_FIELD_TYPES);
}

export interface HostsResponse {
  local: LocalHostInfo;
  mesh: MeshStatus;
  probed_at: number;
  cached: boolean;
  hosts: HostEntry[];
  board?: BoardStatus | undefined;
  work?: WorkClaim[] | undefined;
  peers?: PairedPeerInfo[] | undefined;
}

export interface PairedPeerInfo {
  name: string;
  status: string;
  error: string;
  probed_at: number;
  sessions: HostSessionInfo[];
}

function defaultOmittedStrings(v: Record<string, unknown>): void {
  const fill = (obj: unknown, key: string): void => {
    if (typeof obj !== "object" || obj === null) return;
    const o = obj as Record<string, unknown>;
    if (o[key] === undefined) o[key] = "";
  };
  fill(v["mesh"], "error");
  fill(v["board"], "error");
  if (Array.isArray(v["hosts"])) {
    for (const host of v["hosts"]) {
      if (typeof host !== "object" || host === null) continue;
      const probe = (host as Record<string, unknown>)["probe"];
      fill(probe, "error");
      fill(probe, "warning");
    }
  }
}

function isOptionalBoard(v: Record<string, unknown>): boolean {
  return v["board"] === undefined || isBoardStatus(v["board"]);
}

function isOptionalWork(v: Record<string, unknown>): boolean {
  const work = v["work"];
  return work === undefined || (Array.isArray(work) && work.every(isWorkClaim));
}

function isHostsResponse(value: unknown): value is HostsResponse {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  defaultOmittedStrings(v);
  return (
    isLocalHostInfo(v["local"]) &&
    isMeshStatus(v["mesh"]) &&
    typeof v["probed_at"] === "number" &&
    typeof v["cached"] === "boolean" &&
    Array.isArray(v["hosts"]) &&
    v["hosts"].every(isHostEntry) &&
    isOptionalBoard(v) &&
    isOptionalWork(v)
  );
}

export async function fetchHosts(
  signal?: AbortSignal,
): Promise<ApiResult<HostsResponse>> {
  return fetchApiResult(
    "/api/terminal/hosts",
    { headers: { ...csrfHeaders() }, signal: signal ?? null },
    isHostsResponse,
  );
}

export function platformLabel(platform: string): string {
  switch (platform) {
    case "linux":
      return "Linux";
    case "darwin":
      return "macOS";
    case "windows":
      return "Windows";
    default:
      return "unknown";
  }
}

export const MAX_DISPLAYED_HOSTS = 50;
export const MAX_DISPLAYED_SESSIONS_PER_HOST = 25;
export const MAX_DISPLAYED_CLAIMS_PER_HOST = 25;

export interface NormalizedHostSession {
  id: string;
  title: string;
  cwd: string;
  agent: string;
  dormant: boolean;
  os: string;
  host: string;
}

export interface NormalizedWork {
  host: string;
  agent: string;
  subject: string;
  workId: string;
  pathCount: number;
  ts: number;
  expiresAt: number;
}

export interface NormalizedHost {
  name: string;
  platformLabel: string;
  status: string;
  transport: string;
  self: boolean;
  lastSeen: number;
  ok: boolean;
  error: string;
  warning: string;
  latencyMs: number;
  sessions: NormalizedHostSession[];
  sessionsTruncated: boolean;
  sessionsOmitted: number;
}

export interface NormalizedHosts {
  local: { hostname: string; platformLabel: string; arch: string };
  meshReachable: boolean;
  meshError: string;
  hosts: NormalizedHost[];
  hostsTruncated: boolean;
  boardConfigured: boolean;
  boardReachable: boolean;
  boardError: string;
  work: NormalizedWork[];
  peers: NormalizedPairedPeer[];
}

export interface NormalizedPairedPeer {
  name: string;
  status: "ok" | "unauthorized" | "offline" | "error";
  error: string;
  sessions: NormalizedHostSession[];
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function peerStatusOf(status: string): NormalizedPairedPeer["status"] {
  if (status === "ok" || status === "unauthorized" || status === "offline") {
    return status;
  }
  return "error";
}

function normalizeSession(s: HostSessionInfo): NormalizedHostSession {
  return {
    id: s.id,
    title: s.title,
    cwd: s.cwd,
    agent: s.agent,
    dormant: s.dormant,
    os: s.os,
    host: s.host,
  };
}

function normalizePeerSessions(sessions: unknown): NormalizedHostSession[] {
  if (!Array.isArray(sessions)) return [];
  return sessions
    .filter((s): s is HostSessionInfo => isPlainObject(s))
    .slice(0, MAX_DISPLAYED_SESSIONS_PER_HOST)
    .map(normalizeSession);
}

function normalizePeer(value: unknown): NormalizedPairedPeer | null {
  if (!isPlainObject(value)) return null;
  const name = value["name"];
  if (typeof name !== "string" || name === "") return null;
  const status = value["status"];
  const error = value["error"];
  return {
    name,
    status: peerStatusOf(typeof status === "string" ? status : ""),
    error: typeof error === "string" ? error : "",
    sessions: normalizePeerSessions(value["sessions"]),
  };
}

function normalizePeers(peers: unknown): NormalizedPairedPeer[] {
  if (!Array.isArray(peers)) return [];
  return peers.map(normalizePeer).filter((p): p is NormalizedPairedPeer => p !== null);
}

function normalizeWork(w: WorkClaim): NormalizedWork {
  return {
    host: w.host,
    agent: w.agent,
    subject: w.subject,
    workId: w.work_id,
    pathCount: w.path_count,
    ts: w.ts,
    expiresAt: w.expires_at,
  };
}

export function normalizeHostsResponse(response: HostsResponse): NormalizedHosts {
  const hostsSlice = response.hosts.slice(0, MAX_DISPLAYED_HOSTS);
  return {
    local: {
      hostname: response.local.hostname,
      platformLabel: platformLabel(response.local.os),
      arch: response.local.arch,
    },
    meshReachable: response.mesh.reachable,
    meshError: response.mesh.error,
    hosts: hostsSlice.map((h) => ({
      name: h.name,
      platformLabel: platformLabel(h.platform),
      status: h.status,
      transport: h.transport,
      self: h.self,
      lastSeen: h.last_seen,
      ok: h.probe.ok,
      error: h.probe.error,
      warning: h.probe.warning,
      latencyMs: h.probe.latency_ms,
      sessions: h.probe.sessions.slice(0, MAX_DISPLAYED_SESSIONS_PER_HOST).map(normalizeSession),
      sessionsTruncated: h.probe.sessions.length > MAX_DISPLAYED_SESSIONS_PER_HOST,
      sessionsOmitted: Math.max(0, h.probe.sessions.length - MAX_DISPLAYED_SESSIONS_PER_HOST),
    })),
    hostsTruncated: response.hosts.length > MAX_DISPLAYED_HOSTS,
    boardConfigured: (response.board?.url ?? "") !== "",
    boardReachable: response.board?.reachable ?? false,
    boardError: response.board?.error ?? "",
    work: (response.work ?? []).map(normalizeWork),
    peers: normalizePeers(response.peers),
  };
}

export interface PeerHostView {
  key: string;
  name: string;
  hostname: string;
  platformLabel: string;
  ok: boolean;
  error: string;
  warning: string;
  lastSeen: number;
  liveCount: number;
  dormantCount: number;
  sessions: NormalizedHostSession[];
  sessionsTruncated: boolean;
  sessionsOmitted: number;
  claims: NormalizedWork[];
  claimsTruncated: boolean;
  claimsOmitted: number;
  boardOnly: boolean;
}

function shortHost(name: string): string {
  const lower = name.toLowerCase();
  if (/^\d+(\.\d+){3}$/.test(lower) || lower.includes(":")) return lower;
  return lower.split(".")[0] ?? lower;
}

function sameHost(a: string, b: string): boolean {
  if (a === "" || b === "") return false;
  return a.toLowerCase() === b.toLowerCase() || shortHost(a) === shortHost(b);
}

function meshHostname(h: NormalizedHost): string {
  const first = h.sessions[0]?.host;
  return first !== undefined && first !== "" ? first : h.name;
}

function matchesMeshHost(claimHost: string, h: NormalizedHost): boolean {
  return sameHost(claimHost, h.name) || sameHost(claimHost, meshHostname(h));
}

function newestFirstCapped(claims: NormalizedWork[]): {
  claims: NormalizedWork[];
  claimsTruncated: boolean;
  claimsOmitted: number;
} {
  const sorted = [...claims].sort((a, b) => b.ts - a.ts);
  return {
    claims: sorted.slice(0, MAX_DISPLAYED_CLAIMS_PER_HOST),
    claimsTruncated: sorted.length > MAX_DISPLAYED_CLAIMS_PER_HOST,
    claimsOmitted: Math.max(0, sorted.length - MAX_DISPLAYED_CLAIMS_PER_HOST),
  };
}

function meshPeerView(
  h: NormalizedHost,
  claims: NormalizedWork[],
  isLocal: (host: string) => boolean,
): PeerHostView {
  const hostname = meshHostname(h);
  const sessions = h.sessions.filter((s) => !isLocal(s.host));
  const liveCount = sessions.filter((s) => !s.dormant).length;
  return {
    key: `mesh:${h.name}`,
    name: h.name,
    hostname,
    platformLabel: h.platformLabel,
    ok: h.ok,
    error: h.error,
    warning: h.warning,
    lastSeen: h.lastSeen,
    liveCount,
    dormantCount: sessions.length - liveCount,
    sessions,
    sessionsTruncated: h.sessionsTruncated,
    sessionsOmitted: h.sessionsOmitted,
    ...newestFirstCapped(claims),
    boardOnly: false,
  };
}

function boardOnlyPeerViews(claims: NormalizedWork[]): PeerHostView[] {
  const groups = new Map<string, NormalizedWork[]>();
  for (const c of claims) {
    const key = shortHost(c.host);
    const group = groups.get(key);
    if (group) group.push(c);
    else groups.set(key, [c]);
  }
  return [...groups.entries()].map(([key, group]) => {
    const capped = newestFirstCapped(group);
    const name = capped.claims[0]?.host ?? key;
    return {
      key: `board:${key}`,
      name,
      hostname: name,
      platformLabel: "",
      ok: true,
      error: "",
      warning: "",
      lastSeen: capped.claims[0]?.ts ?? 0,
      liveCount: 0,
      dormantCount: 0,
      sessions: [],
      sessionsTruncated: false,
      sessionsOmitted: 0,
      ...capped,
      boardOnly: true,
    };
  });
}

function comparePeerViews(a: PeerHostView, b: PeerHostView): number {
  if (a.ok !== b.ok) return a.ok ? -1 : 1;
  if (a.liveCount !== b.liveCount) return b.liveCount - a.liveCount;
  if (a.name === b.name) return 0;
  return a.name < b.name ? -1 : 1;
}

export function groupPeerHosts(data: NormalizedHosts): PeerHostView[] {
  const localNames = [
    data.local.hostname,
    ...data.hosts.filter((h) => h.self).flatMap((h) => [h.name, meshHostname(h)]),
  ];
  const isLocal = (host: string): boolean => localNames.some((name) => sameHost(host, name));
  const meshHosts = data.hosts.filter((h) => !h.self);
  const remote = data.work.filter((c) => !isLocal(c.host));
  const ownerOf = (c: NormalizedWork): number => meshHosts.findIndex((h) => matchesMeshHost(c.host, h));

  const meshViews = meshHosts.map((h, index) =>
    meshPeerView(
      h,
      remote.filter((c) => ownerOf(c) === index),
      isLocal,
    ),
  );
  const boardViews = boardOnlyPeerViews(remote.filter((c) => ownerOf(c) < 0));
  return [...meshViews, ...boardViews].sort(comparePeerViews);
}

export function pickAgentLaunch(
  registryLaunch: string,
  createResponse: { launch?: string | undefined } | null | undefined,
): string {
  const fromResponse = createResponse?.launch;
  return typeof fromResponse === "string" && fromResponse.trim().length > 0
    ? fromResponse
    : registryLaunch;
}

export function originOsNotice(
  base: string,
  originOs: string | undefined,
  localOs: string | undefined,
): string {
  if (!originOs || !localOs || originOs === localOs) return base;
  return `${base} (exported from ${platformLabel(originOs)}; paths normalized)`;
}

export interface FailoverSessionResponse {
  ok: boolean;
  sessionId: string;
  fromAgent: string;
  toAgent: string;
  reason: string;
  attempted: string[];
  peers: Array<{ id: string; label: string; available: boolean }>;
}

function isFailoverSessionResponse(value: unknown): value is FailoverSessionResponse {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    v["ok"] === true &&
    typeof v["sessionId"] === "string" &&
    typeof v["fromAgent"] === "string" &&
    typeof v["toAgent"] === "string" &&
    typeof v["reason"] === "string" &&
    Array.isArray(v["attempted"]) &&
    Array.isArray(v["peers"])
  );
}

export async function failoverSession(
  sessionId: string,
  toAgent?: string,
  signal?: AbortSignal,
): Promise<ApiResult<FailoverSessionResponse>> {
  const id = encodeURIComponent(sessionId);
  const body =
    typeof toAgent === "string" && toAgent.length > 0
      ? JSON.stringify({ toAgent })
      : JSON.stringify({});
  return fetchApiResult(
    `/api/terminal/sessions/${id}/failover`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json", ...csrfHeaders() },
      body,
      signal: signal ?? null,
    },
    isFailoverSessionResponse,
  );
}
