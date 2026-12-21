export const PERSONA_VOICE_PROTOCOL = "ssg-persona-voice/1";

export const MAX_TRANSCRIPT_CHARS = 2000;

export const MAX_ERROR_CHARS = 200;

export type VoiceBridgeState = "off" | "connecting" | "listening" | "speaking" | "error";

const STATES: readonly string[] = ["off", "connecting", "listening", "speaking", "error"];

export interface HelloMessage {
  readonly type: "ssg-persona-voice/1:hello";
}
export interface StartMessage {
  readonly type: "ssg-persona-voice/1:start";
}
export interface StopMessage {
  readonly type: "ssg-persona-voice/1:stop";
}
export type ToHostMessage = HelloMessage | StartMessage | StopMessage;

export interface CapsMessage {
  readonly type: "ssg-persona-voice/1:caps";
  readonly available: boolean;
  readonly reason?: string;
}
export interface StateMessage {
  readonly type: "ssg-persona-voice/1:state";
  readonly state: VoiceBridgeState;
  readonly error?: string;
}
export interface LevelMessage {
  readonly type: "ssg-persona-voice/1:level";
  readonly level: number;
}
export interface TranscriptMessage {
  readonly type: "ssg-persona-voice/1:transcript";
  readonly text: string;
  readonly final: boolean;
}
export type ToIframeMessage = CapsMessage | StateMessage | LevelMessage | TranscriptMessage;

export function isTrustedSource(source: unknown, expected: unknown): boolean {
  return expected !== null && expected !== undefined && source === expected;
}

function isRecord(data: unknown): data is Record<string, unknown> {
  return data !== null && typeof data === "object" && !Array.isArray(data);
}

function hasKeys(data: Record<string, unknown>, keys: readonly string[]): boolean {
  const own = Object.keys(data);
  return own.length === keys.length && keys.every(key => Object.hasOwn(data, key));
}

function hasKeysWithOptional(
  data: Record<string, unknown>,
  required: readonly string[],
  optional: string,
): boolean {
  return Object.hasOwn(data, optional)
    ? hasKeys(data, [...required, optional])
    : hasKeys(data, required);
}

function isShortText(value: unknown): value is string {
  return typeof value === "string" && value.length <= MAX_ERROR_CHARS;
}

function clip(text: string, max: number): string {
  return text.length <= max ? text : text.slice(0, max);
}

function isState(value: unknown): value is VoiceBridgeState {
  return typeof value === "string" && STATES.includes(value);
}

function isLevel(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 && value <= 1;
}

export function helloMessage(): HelloMessage {
  return {type: "ssg-persona-voice/1:hello"};
}

export function startMessage(): StartMessage {
  return {type: "ssg-persona-voice/1:start"};
}

export function stopMessage(): StopMessage {
  return {type: "ssg-persona-voice/1:stop"};
}

export function capsMessage(available: boolean, reason?: string): CapsMessage {
  return available || reason === undefined
    ? {type: "ssg-persona-voice/1:caps", available}
    : {type: "ssg-persona-voice/1:caps", available, reason: clip(reason, MAX_ERROR_CHARS)};
}

export function stateMessage(state: VoiceBridgeState, error?: string): StateMessage {
  return error === undefined
    ? {type: "ssg-persona-voice/1:state", state}
    : {type: "ssg-persona-voice/1:state", state, error: clip(error, MAX_ERROR_CHARS)};
}

export function levelMessage(level: number): LevelMessage {
  const clean = Number.isFinite(level) ? Math.min(1, Math.max(0, level)) : 0;
  return {type: "ssg-persona-voice/1:level", level: clean};
}

export function transcriptMessage(text: string, final: boolean): TranscriptMessage {
  return {
    type: "ssg-persona-voice/1:transcript",
    text: clip(text, MAX_TRANSCRIPT_CHARS),
    final,
  };
}

export function parseToHost(data: unknown): ToHostMessage | null {
  if (!isRecord(data) || !hasKeys(data, ["type"])) return null;
  switch (data["type"]) {
    case "ssg-persona-voice/1:hello":
      return helloMessage();
    case "ssg-persona-voice/1:start":
      return startMessage();
    case "ssg-persona-voice/1:stop":
      return stopMessage();
    default:
      return null;
  }
}

function parseCaps(data: Record<string, unknown>): CapsMessage | null {
  if (!hasKeysWithOptional(data, ["type", "available"], "reason")) return null;
  const available = data["available"];
  if (typeof available !== "boolean") return null;
  if (!Object.hasOwn(data, "reason")) return capsMessage(available);
  const reason = data["reason"];
  return isShortText(reason) ? capsMessage(available, reason) : null;
}

function parseState(data: Record<string, unknown>): StateMessage | null {
  if (!hasKeysWithOptional(data, ["type", "state"], "error")) return null;
  const state = data["state"];
  if (!isState(state)) return null;
  if (!Object.hasOwn(data, "error")) return stateMessage(state);
  const error = data["error"];
  return isShortText(error) ? stateMessage(state, error) : null;
}

function parseLevel(data: Record<string, unknown>): LevelMessage | null {
  if (!hasKeys(data, ["type", "level"])) return null;
  const level = data["level"];
  return isLevel(level) ? levelMessage(level) : null;
}

function parseTranscript(data: Record<string, unknown>): TranscriptMessage | null {
  if (!hasKeys(data, ["type", "text", "final"])) return null;
  const text = data["text"];
  const final = data["final"];
  if (typeof text !== "string" || text === "" || text.length > MAX_TRANSCRIPT_CHARS) return null;
  if (typeof final !== "boolean") return null;
  return transcriptMessage(text, final);
}

export function parseToIframe(data: unknown): ToIframeMessage | null {
  if (!isRecord(data)) return null;
  switch (data["type"]) {
    case "ssg-persona-voice/1:caps":
      return parseCaps(data);
    case "ssg-persona-voice/1:state":
      return parseState(data);
    case "ssg-persona-voice/1:level":
      return parseLevel(data);
    case "ssg-persona-voice/1:transcript":
      return parseTranscript(data);
    default:
      return null;
  }
}
