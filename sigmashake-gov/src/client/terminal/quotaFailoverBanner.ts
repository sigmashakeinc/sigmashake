import { agentGroupOf } from "./chrome/sessionSidebarModel";

export type QuotaKind = "rate_limited" | "tokens_exhausted";

export interface QuotaPeerLike {
  readonly id: string;
  readonly label: string;
  readonly available: boolean;
}

export interface QuotaSessionLike {
  readonly id: string;
  readonly agent?: string;
  readonly quotaKind?: string;
  readonly quotaAttempted?: readonly string[];
  readonly quotaPeers?: readonly QuotaPeerLike[];
}

export function quotaFailoverSessions<T extends QuotaSessionLike>(
  sessions: readonly T[],
): T[] {
  return sessions.filter((s) => {
    if (s.quotaKind !== "rate_limited" && s.quotaKind !== "tokens_exhausted") {
      return false;
    }
    const peers = remainingPeers(s);
    return peers.length > 0;
  });
}

export function remainingPeers(session: QuotaSessionLike): QuotaPeerLike[] {
  if (agentGroupOf(session.agent) === "claude") return [];
  const attempted = new Set(
    (session.quotaAttempted ?? []).filter((id) => typeof id === "string" && id.length > 0),
  );
  const peers = Array.isArray(session.quotaPeers) ? session.quotaPeers : [];
  return peers.filter(
    (p) =>
      typeof p?.id === "string" &&
      p.id.length > 0 &&
      p.available === true &&
      !attempted.has(p.id),
  );
}

export function pickDefaultPeer(session: QuotaSessionLike): QuotaPeerLike | null {
  const peers = remainingPeers(session);
  return peers.find((p) => p.id === "codex") ?? peers[0] ?? null;
}

export function quotaDismissKey(ids: readonly string[]): string {
  return [...ids].sort().join(",");
}

export function saveQuotaDismiss(storageKey: string, ids: readonly string[]): string {
  const key = quotaDismissKey(ids);
  try {
    sessionStorage.setItem(storageKey, key);
  } catch {
  }
  return key;
}

export function quotaKindLabel(kind: string | undefined): string {
  switch (kind) {
    case "rate_limited":
      return "rate-limit";
    case "tokens_exhausted":
      return "token quota";
    default:
      return "provider quota";
  }
}

export function quotaBannerCopy(
  agentLabel: string,
  kind: string | undefined,
  peerLabel: string,
): string {
  const agent = agentLabel.trim().length > 0 ? agentLabel.trim() : "Agent";
  const peer = peerLabel.trim().length > 0 ? peerLabel.trim() : "another agent";
  return `${agent} hit ${quotaKindLabel(kind)}. Resume with ${peer}?`;
}

export type QuotaFailoverErrorKind = "transport" | "http" | "protocol";

export function quotaFailoverErrorMessage(kind: QuotaFailoverErrorKind): string {
  switch (kind) {
    case "transport":
      return "Could not reach the daemon to failover — check your connection and try again.";
    case "http":
      return "The daemon rejected the failover request — try again.";
    case "protocol":
      return "The daemon returned an unexpected failover response — try again.";
  }
}

export interface QuotaFailoverResult {
  readonly ok: boolean;
  readonly sessionId: string;
  readonly fromAgent: string;
  readonly toAgent: string;
  readonly reason: string;
  readonly attempted: readonly string[];
}

function isNonEmptyString(v: unknown): v is string {
  return typeof v === "string" && v.length > 0;
}

function stringOrEmpty(v: unknown): string {
  return typeof v === "string" ? v : "";
}

export function summarizeFailover(result: unknown): QuotaFailoverResult | null {
  if (typeof result !== "object" || result === null) return null;
  const r = result as Record<string, unknown>;
  if (r["ok"] !== true) return null;
  const sessionId = r["sessionId"];
  const toAgent = r["toAgent"];
  if (!isNonEmptyString(sessionId)) return null;
  if (!isNonEmptyString(toAgent)) return null;
  const attempted = Array.isArray(r["attempted"])
    ? r["attempted"].filter((x): x is string => typeof x === "string")
    : [];
  return {
    ok: true,
    sessionId,
    fromAgent: stringOrEmpty(r["fromAgent"]),
    toAgent,
    reason: stringOrEmpty(r["reason"]),
    attempted,
  };
}
