import type {Decision} from './types';

export interface EvalBurstCounters {
  allow: number;
  block: number;
  ask: number;
  log: number;
  force: number;
  shadow: number;
  total: number;
}

export interface EvalBurst {
  ts_ms: number;
  decision: Decision;
  rule_id: string | null;
  tool: string;
  duration_ns: number;
  client: string;
  counters: EvalBurstCounters;
  input_preview?: string;
  audit_id?: string;
  agent_id?: string;
  trace_id?: string;
  input_tokens?: number;
  output_tokens?: number;
  tool_use_id?: string;
  complete_ts_ms?: number;
  complete_duration_ms?: number;
  message?: string;
  host?: string;
  os?: string;
  arch?: string;
  lines_added?: number;
  lines_removed?: number;
  model?: string;
}

export interface EvalBurstComplete {
  ts_ms: number;
  tool_use_id: string;
  output_tokens: number;
  duration_ms?: number;
}

export const TOKEN_CHARS_PER_TOKEN = 4;

export function estimateTokensFromChars(charLen: number): number {
  if (!Number.isFinite(charLen) || charLen <= 0) return 0;
  return Math.round(charLen / TOKEN_CHARS_PER_TOKEN);
}

export const GRAPH_AGENT_ID_LEN = 8;

export const GRAPH_INPUT_PREVIEW_MAX = 160;

export const GRAPH_MESSAGE_MAX = 120;

export const BURST_BUFFER_MAX = 500;

export const BURST_BATCH_MAX = 500;
