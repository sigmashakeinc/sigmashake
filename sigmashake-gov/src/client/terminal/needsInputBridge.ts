export const NEEDS_INPUT_MAX_COUNT = 999;

export interface NeedsInputMessage {
  readonly source: "ssg-terminal";
  readonly type: "needs-input";
  readonly count: number;
}

export function needsInputMessage(count: number): NeedsInputMessage | null {
  if (!Number.isInteger(count) || count < 0) return null;
  return {
    source: "ssg-terminal",
    type: "needs-input",
    count: Math.min(count, NEEDS_INPUT_MAX_COUNT),
  };
}

export function parseNeedsInput(message: Record<string, unknown>): NeedsInputMessage | null {
  if (Object.keys(message).length !== 3) return null;
  if (message["source"] !== "ssg-terminal" || message["type"] !== "needs-input") return null;
  const count = message["count"];
  if (typeof count !== "number" || !Number.isInteger(count)) return null;
  if (count < 0 || count > NEEDS_INPUT_MAX_COUNT) return null;
  return {source: "ssg-terminal", type: "needs-input", count};
}
