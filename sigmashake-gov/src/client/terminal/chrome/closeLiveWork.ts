import type { SessionState } from "../sessionState";
import type { GatePanes } from "./gateModel";

export interface LiveWorkInput {
  sessionStates: Readonly<Record<string, SessionState | undefined>>;
  gatePanes: GatePanes;
}

export interface LiveWorkTarget {
  label: string;
  sessionId: string;
}

export function liveWorkLines(targets: readonly LiveWorkTarget[], input: LiveWorkInput): string[] {
  return targets.flatMap(({ label, sessionId }) => {
    const lines: string[] = [];
    if (input.sessionStates[sessionId] === "working") lines.push(`${label}: the agent is working.`);
    for (const job of input.gatePanes[sessionId] ?? []) {
      if (job.state === "queued") lines.push(`${label}: a ${job.gate} gate job is queued.`);
      else if (job.state === "running") lines.push(`${label}: a ${job.gate} gate job is running.`);
    }
    return lines;
  });
}
