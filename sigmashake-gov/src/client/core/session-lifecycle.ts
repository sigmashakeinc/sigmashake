export type SessionLifecycleEvent =
  | 'start'
  | 'compact'
  | 'end'
  | 'stop'
  | 'subagent-stop'
  | 'close';

export interface SessionLifecyclePayload {
  event: SessionLifecycleEvent;
  ts_ms: number;
  client: string;
  session_id: string | null;
  agent_id?: string;
  session_key: string;
}

export const LIFECYCLE_CLOSE_EVENTS: ReadonlySet<SessionLifecycleEvent> =
  new Set(['compact', 'end', 'stop', 'subagent-stop', 'close']);

export function makeSessionKey(
  client: string,
  agentId: string | null | undefined,
): string {
  return `${client}:${agentId ?? 'solo'}`;
}

export function agentIdFromSessionId(
  sessionId: string | null | undefined,
): string | undefined {
  if (!sessionId) return undefined;
  return sessionId.replace(/-/g, '').slice(0, 8);
}
