export type RuleId = string & {readonly __brand: 'RuleId'};
export type PendingId = string & {readonly __brand: 'PendingId'};

export function makeRuleId(raw: string): RuleId {
  return raw as RuleId;
}

export function makePendingId(raw: string): PendingId {
  if (
    !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(raw)
  ) {
    throw new Error(`Invalid UUID for PendingId: ${raw}`);
  }
  return raw as PendingId;
}

export const DECISIONS = [
  'allow',
  'block',
  'log',
  'shadow',
  'ask',
  'force',
] as const;
export type Decision = (typeof DECISIONS)[number];

export const SEVERITIES = ['error', 'warning', 'info'] as const;
export type Severity = (typeof SEVERITIES)[number];

export const TARGETS = [
  'execution',
  'read',
  'write',
  'edit',
  'search',
  'agent',
  'network',
  'any',
] as const;
export type Target = (typeof TARGETS)[number];

export const CAPABILITIES = [
  'execute',
  'read',
  'write',
  'search',
  'agent',
  'network',
] as const;
export type Capability = (typeof CAPABILITIES)[number];

export const OPERATORS = [
  'CONTAINS',
  'GLOB',
  'REGEX',
  'STARTS_WITH',
  'ENDS_WITH',
  'EQUALS',
  'WORD',
  'LINE_CONTAINS',
  'LINE_REGEX',
  'LENGTH_GT',
  'LENGTH_LT',
  'TOKENS_GT',
  'TOKENS_LT',
  'THREAT_MATCH',
  'THREAT_MATCH_ASK',
] as const;
export type Operator = (typeof OPERATORS)[number];

export const OPERATOR_TAGS = {
  CONTAINS: 0,
  GLOB: 1,
  REGEX: 2,
  STARTS_WITH: 3,
  ENDS_WITH: 4,
  EQUALS: 5,
  WORD: 6,
  LINE_CONTAINS: 7,
  LINE_REGEX: 8,
  LENGTH_GT: 9,
  LENGTH_LT: 10,
  TOKENS_GT: 11,
  TOKENS_LT: 12,
  THREAT_MATCH: 13,
  THREAT_MATCH_ASK: 14,
} as const satisfies Record<Operator, number>;

export const FIELDS = ['command', 'path', 'content', 'tool'] as const;
export type BuiltinField = (typeof FIELDS)[number];
export type Field = BuiltinField | `input.${string}`;

const DECISION_SET = new Set<string>(DECISIONS);
const SEVERITY_SET = new Set<string>(SEVERITIES);
const TARGET_SET = new Set<string>(TARGETS);
const CAPABILITY_SET = new Set<string>(CAPABILITIES);
const OPERATOR_SET = new Set<string>(OPERATORS);
const FIELD_SET = new Set<string>(FIELDS);

export function isDecision(v: unknown): v is Decision {
  return typeof v === 'string' && DECISION_SET.has(v);
}
export function isSeverity(v: unknown): v is Severity {
  return typeof v === 'string' && SEVERITY_SET.has(v);
}
export function isTarget(v: unknown): v is Target {
  return typeof v === 'string' && TARGET_SET.has(v);
}
export function isCapability(v: unknown): v is Capability {
  return typeof v === 'string' && CAPABILITY_SET.has(v);
}
export function isOperator(v: unknown): v is Operator {
  return typeof v === 'string' && OPERATOR_SET.has(v);
}
export function isField(v: unknown): v is Field {
  if (typeof v !== 'string') return false;
  if (FIELD_SET.has(v)) return true;
  return v.startsWith('input.') && v.length > 6;
}

export interface Condition {
  field: Field;
  operator: Operator;
  opTag?: number;
  value: string;
  negate: boolean;
}

export interface ConditionGroup {
  conditions: Condition[];
}

export type RuleSourceScope =
  | 'org'
  | 'user-global'
  | 'project'
  | 'session'
  | 'legacy-global';

export const EXCEPTION_REASONS = [
  'false_positive',
  'accepted_risk',
  'compensating_control',
  'mitigated',
  'not_applicable',
  'wont_fix',
  'temporary',
  'deprecated_path',
  'maintenance_window',
  'vendor_dependency',
] as const;
export type ExceptionReason = (typeof EXCEPTION_REASONS)[number];

const EXCEPTION_REASON_SET = new Set<string>(EXCEPTION_REASONS);
export function isExceptionReason(v: unknown): v is ExceptionReason {
  return typeof v === 'string' && EXCEPTION_REASON_SET.has(v);
}

export const EXCEPTION_REASONS_REQUIRING_EXPIRY: ReadonlySet<ExceptionReason> =
  new Set([
    'accepted_risk',
    'compensating_control',
    'mitigated',
    'temporary',
    'deprecated_path',
    'maintenance_window',
    'vendor_dependency',
  ]);

export type ExceptionId = string & {readonly __brand: 'ExceptionId'};
export function makeExceptionId(raw: string): ExceptionId {
  return raw as ExceptionId;
}

export interface RuleException {
  id: ExceptionId;
  reason: ExceptionReason;
  justification: string;
  groups: ConditionGroup[];
  created_at: number;
  created_by: string;
  expires_at?: number;
  approved_by?: string;
  last_reviewed_at?: number;
  source_id?: string;
  note?: string;
}

export interface ExceptionSource {
  id: string;
  url: string;
  auth?: string;
  interval_sec: number;
  last_fetched_at?: number;
  etag?: string;
  last_count?: number;
  last_error?: string;
}

export type ExceptionAuditAction =
  | 'created'
  | 'extended'
  | 'revoked'
  | 'expired'
  | 'reviewed'
  | 'imported';

export interface ExceptionAuditEntry {
  exception_id: ExceptionId;
  rule_id: RuleId;
  action: ExceptionAuditAction;
  actor: string;
  timestamp: number;
  detail?: string;
}

export interface Rule {
  id: RuleId;
  priority: number;
  severity: Severity;
  decision: Decision;
  target: Target;
  groups: ConditionGroup[];
  message: string;
  prompt?: string;
  substitute?: string;
  run?: string;
  webhook?: string;
  context?: string;
  ambient?: boolean;
  category?: string;
  tags?: string[];
  enabled: boolean;
  exceptions?: RuleException[];
  source_file?: string | null;
  source_scope?: RuleSourceScope;
  source_kind?: string;
  profile_name?: string;
  managed_by?: string;
}

export interface ToolCall {
  tool: string;
  input: Record<string, unknown>;
  pid?: number;
}

export interface SessionStatsInline {
  evals: number;
  blocked: number;
  forced: number;
  avg_ns: number;
}

export interface EvalResult {
  decision: Decision;
  degraded?: boolean;
  rule_id?: RuleId;
  reason?: string;
  matched_pattern?: string;
  suggestion?: string;
  substitute?: string;
  run?: string;
  webhook?: string;
  context?: string;
  duration_ns?: number;
  rules_evaluated?: number;
  session?: SessionStatsInline;
  update_available?: string;
  source_file?: string | null;
  exception_applied?: {
    rule_id: RuleId;
    exception_id: ExceptionId;
    reason: ExceptionReason;
    expires_at?: number;
  };
}

export interface PendingApproval {
  id: PendingId;
  toolCall: ToolCall;
  ruleId: RuleId;
  ruleMessage: string;
  prompt?: string;
  decision?: Decision;
  createdAt: number;
}
