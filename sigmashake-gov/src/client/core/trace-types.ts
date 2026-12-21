import type {Decision, ExceptionReason, Target} from './types';

export type TraceOutcome =
  | 'winner'
  | 'superseded'
  | 'suppressed'
  | 'no-match'
  | 'target-skip'
  | 'disabled'
  | 'ambient';

export interface TraceCondition {
  field: string;
  operator: string;
  value: string;
  negate: boolean;
  matched: boolean;
  haystack: string;
  truncated: boolean;
}

export interface TraceConditionGroup {
  matched: boolean;
  conditions: TraceCondition[];
}

export interface TraceException {
  exception_id: string;
  reason: ExceptionReason;
  expires_at?: number;
}

export interface TraceStep {
  rule_id: string;
  priority: number;
  decision: Decision;
  target: Target;
  message: string;
  enabled: boolean;
  ambient: boolean;
  source_file?: string | null;
  outcome: TraceOutcome;
  explain: string;
  groups: TraceConditionGroup[];
  exception?: TraceException;
}

export interface EvalTrace {
  decision: Decision;
  rawDecision: Decision;
  mode: string;
  matchedRuleId: string | null;
  reason: string | null;
  matchedPattern: string | null;
  callCapability: string;
  rulesEvaluated: number;
  rulesTotal: number;
  steps: TraceStep[];
  exceptionApplied?: TraceException & {rule_id: string};
  durationNs: number;
}

export const TRACE_HAYSTACK_MAX = 240;
