import type { SocketStatus } from "./useTerminalSocket";

export const ACTIVE_MS = 1500;

export const AWAIT_SILENCE_MS = 2500;

export type SessionState = "working" | "awaiting" | "dead" | "idle";

export const SESSION_STATE_PRIORITY: Record<SessionState, number> = {
  awaiting: 3,
  dead: 2,
  working: 1,
  idle: 0,
};

export function worstSessionState(states: readonly SessionState[]): SessionState {
  return states.reduce<SessionState>(
    (best, s) => (SESSION_STATE_PRIORITY[s] > SESSION_STATE_PRIORITY[best] ? s : best),
    "idle",
  );
}

export interface SessionSignals {
  exited: boolean;
  wsStatus: SocketStatus;
  everActive: boolean;
  lastOutputMs: number;
  bellPending: boolean;
  now: number;
}

export interface AttentionSignals {
  bellPending: boolean;
  completedWhileUnfocused: boolean;
  exited: boolean;
  wsStatus: SocketStatus;
}

function isAttentionLive(s: Pick<AttentionSignals, "exited" | "wsStatus">): boolean {
  return (
    !s.exited &&
    s.wsStatus !== "closed" &&
    s.wsStatus !== "error" &&
    s.wsStatus !== "reconnecting"
  );
}

export function needsAttention(s: AttentionSignals): boolean {
  return isAttentionLive(s) && (s.bellPending || s.completedWhileUnfocused);
}

export type AttentionReason = "needs-response" | "finished" | "none";

export function attentionReason(s: AttentionSignals): AttentionReason {
  if (!isAttentionLive(s)) {
    return "none";
  }
  if (s.bellPending) {
    return "needs-response";
  }
  if (s.completedWhileUnfocused) {
    return "finished";
  }
  return "none";
}

export type Osc133Variant = "A" | "B" | "C" | "D";

export function parseOsc133Variant(data: string): Osc133Variant | null {
  const variant = data.split(";", 1)[0];
  if (variant === "A" || variant === "B" || variant === "C" || variant === "D") {
    return variant;
  }
  return null;
}

function isTransportDown(wsStatus: SessionSignals["wsStatus"]): boolean {
  return wsStatus === "closed" || wsStatus === "error" || wsStatus === "reconnecting";
}

export function deriveSessionState(s: SessionSignals): SessionState {
  const { exited, wsStatus, everActive, lastOutputMs, bellPending, now } = s;

  if (exited || isTransportDown(wsStatus)) {
    return "dead";
  }

  if (
    bellPending ||
    (everActive && lastOutputMs > 0 && now - lastOutputMs >= AWAIT_SILENCE_MS)
  ) {
    return "awaiting";
  }

  if (lastOutputMs > 0 && now - lastOutputMs < ACTIVE_MS) {
    return "working";
  }

  return "idle";
}
