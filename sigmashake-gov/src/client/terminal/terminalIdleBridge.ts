export const IDLE_MAX_QUIET_MS = 86_400_000;

export interface TerminalIdleMessage {
  readonly source: "ssg-terminal";
  readonly type: "idle-state";
  readonly busy: boolean;
  readonly inputQuietMs: number;
}

export function terminalIdleMessage(
  busy: boolean,
  inputQuietMs: number,
): TerminalIdleMessage | null {
  if (!Number.isFinite(inputQuietMs) || inputQuietMs < 0) return null;
  return {
    source: "ssg-terminal",
    type: "idle-state",
    busy,
    inputQuietMs: Math.min(Math.floor(inputQuietMs), IDLE_MAX_QUIET_MS),
  };
}

export function parseTerminalIdle(
  message: Record<string, unknown>,
): TerminalIdleMessage | null {
  if (Object.keys(message).length !== 4) return null;
  if (message["source"] !== "ssg-terminal" || message["type"] !== "idle-state") return null;
  const busy = message["busy"];
  const quiet = message["inputQuietMs"];
  if (typeof busy !== "boolean") return null;
  if (typeof quiet !== "number" || !Number.isInteger(quiet)) return null;
  if (quiet < 0 || quiet > IDLE_MAX_QUIET_MS) return null;
  return { source: "ssg-terminal", type: "idle-state", busy, inputQuietMs: quiet };
}

export interface TerminalIdleReport {
  readonly busy: boolean;
  readonly lastInputAt: number;
}

let lastReport: TerminalIdleReport | null = null;

export function recordTerminalIdle(message: TerminalIdleMessage, nowMs: number): void {
  lastReport = { busy: message.busy, lastInputAt: nowMs - message.inputQuietMs };
}

export function resetTerminalIdle(): void {
  lastReport = null;
}

export function getTerminalIdleReport(): TerminalIdleReport | null {
  return lastReport;
}

export function isTerminalIdle(
  report: TerminalIdleReport | null,
  nowMs: number,
  quietMs: number,
): boolean {
  if (report === null || report.busy) return false;
  return nowMs - report.lastInputAt >= quietMs;
}
