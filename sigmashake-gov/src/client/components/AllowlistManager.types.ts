import type {AllowlistEntry} from '../lib/allowlist-suggest';

export interface WireEntry {
  ruleId: string;
  kind: 'domain' | 'package';
  value: string;
  manager?: string;
  wildcard: boolean;
  override: boolean;
  display: string;
  message: string;
  enabled: boolean;
  priority?: number;
  owned?: boolean;
  rules?: string[];
}

export interface AllowlistPayload {
  entries: WireEntry[];
}

export interface BatchResult {
  entry: AllowlistEntry;
  ruleId: string;
  status: 'created' | 'updated' | 'error';
  error?: string;
  synced?: boolean;
  warning?: string;
  priority?: number;
  outranks?: string;
  rules?: string[];
}

export interface BatchResponse {
  results: BatchResult[];
  resolved?: boolean;
}

export type LiveTickHook = (eventNames: string[]) => number;

export type CommittedHandler = (
  results: BatchResult[],
  resolved: boolean,
) => void;
